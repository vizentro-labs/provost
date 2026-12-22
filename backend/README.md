# Provost backend

Agent-first IT service management API: incidents, requests, problems, changes,
a CMDB with impact analysis, SLA timers, an append-only audit log and signed
webhooks. One Go binary, **PostgreSQL as the only required service**.

```
cmd/provost      serve | migrate | bootstrap
cmd/loadtest     dev load generator
internal/
  api/           HTTP layer, middleware, OpenAPI spec (internal/api/openapi.yaml)
  ticket/        workflows (pure) + ticket service
  sla/           business-hours calendars (pure) + timers
  cmdb/          configuration items + dependency graph
  events/        transactional outbox, relay, webhook delivery
  jobs/          durable job queue (SKIP LOCKED)
  auth/ audit/ db/ httpx/ config/
  db/migrations/ embedded SQL migrations
```

## Run it

```bash
docker compose up --build                       # app + Postgres (from the repo root, see ../README.md)

# or locally against any PostgreSQL 15+
export PROVOST_DATABASE_URL='postgres://user:pass@localhost:5432/provost?sslmode=disable'
go run ./cmd/provost serve                                # migrates; open :8080 to create the admin account
# or, without a browser (prints an API token):
go run ./cmd/provost bootstrap --email you@example.com

curl -H "Authorization: Bearer $TOKEN" localhost:8080/api/v1/me
curl -H "Authorization: Bearer $TOKEN" -XPOST localhost:8080/api/v1/tickets \
     -d '{"title":"Checkout is down","impact":1,"urgency":1}'
```

The full contract is `GET /api/v1/openapi.yaml`. Errors are RFC 7807
(`application/problem+json`) with a stable `code`.

Configuration (environment): `PROVOST_DATABASE_URL` (required), `PROVOST_ADDR`,
`PROVOST_ROLE` (`all`|`api`|`worker`), `PROVOST_DB_MAX_CONNS`,
`PROVOST_RATE_LIMIT_RPS` / `_BURST` (per token, 0 disables), `PROVOST_REQUEST_TIMEOUT`,
`PROVOST_WORKER_CONCURRENCY`, `PROVOST_AUTO_MIGRATE`, `PROVOST_ALLOW_PRIVATE_WEBHOOKS`.
Single sign-on: `PROVOST_PUBLIC_URL` (external base URL), `PROVOST_SECRET_KEY` (>= 24 chars, encrypts
client secrets), `PROVOST_SSO_RETURN_URLS` (front-end URLs allowed as `return_to`), `PROVOST_SESSION_TTL`
(default 8h), `PROVOST_TRUST_PROXY` (true only behind exactly one trusted proxy: makes `X-Forwarded-For`'s last entry the client address, which token IP allowlists and audit use),
`PROVOST_CLIENT_IP_HEADER` (a header your platform's proxy always overwrites with the client address, such as `Fly-Client-IP` on Fly.io; takes priority over `PROVOST_TRUST_PROXY`; set it only when every request passes that proxy),
`PROVOST_DEFAULT_TOKEN_DAYS` (90) / `PROVOST_MAX_TOKEN_DAYS` (365) token lifetime policy, `PROVOST_ASSERTION_TOKEN_TTL` (15m, key-pair sessions). MCP: `PROVOST_MCP_ENABLED` (default true), `PROVOST_MCP_ALLOWED_ORIGINS`.

## Who sees what: dashboards, saved views and team visibility

The console has three experiences, chosen by role: requesters get the portal, support staff get dashboards, search and the work queue, admins also manage forms, teams, people and roles.

- **Visibility.** Staff whose scopes include `tickets:all` (the built-in Support role has it) see every ticket. A custom role without it sees only tickets of the teams they belong to, tickets assigned to them and tickets they raised. This applies to the ticket list, single tickets, stats and every report.
- **Reports are structured, never SQL.** `POST /api/v1/reports/run` takes whitelisted fields, operators and groupings; values are bind parameters. Saved views and dashboards store these queries, not results, so a dashboard shared with a team shows each viewer only the tickets that viewer may see.
- **Sharing.** Views and dashboards are private, shared with a team you belong to, or (admins) the whole workspace. Scopes `reports:read` / `reports:write` control using and building them.

## Request forms and the service desk

A ticket template with a `slug` is a **form** with its own link, `/portal/f/<slug>`: send it to the organisation and
people sign in (SSO or token), fill it in, and the ticket is created as them. A form lists the custom fields it asks for
(`form_fields`, in order) and which of them it insists on (`form_required`, enforced for that form only), and routes
to its `team_id`. Anything no template, CI owner or `routes_team` field places lands with the workspace's
`default_team_id`, the **Service Desk** team that bootstrap and migration 0018 create. Requesters are sent to the
portal (`/portal`); staff get the console. Manage forms under Admin, Forms and routing. API: `GET /api/v1/forms/{slug}`,
`/templates`, `PATCH /workspace {default_team_id}`.

## Design decisions

**Postgres is the whole platform.** The queue is `FOR UPDATE SKIP LOCKED`
(multiple workers/replicas, no double execution, crashed workers' jobs are
reclaimed). Events use a transactional outbox, so a change and its event commit
atomically. Search is `tsvector` + GIN. The CMDB graph is a recursive CTE with
cycle cutting and a depth bound. The audit log is a monthly-partitioned,
trigger-protected append-only table.

**Scale-out.** The API is stateless; run N replicas, and optionally split
`PROVOST_ROLE=api` / `worker`. A worker serves only `/healthz` and `/readyz`
on `PROVOST_ADDR`. Per-token auth lookups are cached for 15 s.
Ids are UUIDv7 (app-generated) so inserts are append-mostly and "newest first"
is `ORDER BY id DESC` with keyset cursors: no OFFSET, no separate created_at index.

**Tenant isolation is enforced by the database.** Every cross-table reference is
a composite FK `(workspace_id, x_id)`, so a row can never point into another
workspace even if application code is wrong (tested).

**Correctness under concurrency.** Optimistic concurrency via `ETag`/`If-Match`
(exactly one of N concurrent writers wins, tested). `Idempotency-Key` makes POSTs
retry-safe (replays the stored response; 422 if the key is reused for a different
request). Ticket numbers are allocated in their own micro-transaction so the
counter row is never a bottleneck (failed creates leave gaps, by design).

**Security.** Tokens are 256-bit, stored as SHA-256; scopes can only narrow, and a
token can never mint a more powerful one. Requesters see only their own tickets
and never internal notes. Internal notes never reach the outbox/webhooks.
Webhooks are HMAC-signed (`X-Provost-Signature: t=…,v1=…`) and the dialer refuses
non-public addresses after DNS resolution (SSRF). Unknown JSON fields, oversized
bodies, NUL bytes, wildcard injection in search are rejected or neutralised.

**Query-plan discipline** (found and fixed with a 300k-ticket benchmark):
text search is two bounded stages (newest-500 window, then GIN) because the
planner otherwise walks the whole table for rare terms; list queries re-plan per
execution (`db.PlanEachTime`) to avoid generic-plan cliffs; the tsquery builder is
IMMUTABLE so it is evaluated once, not per row; dashboard counters are cached 5 s.

## Custom fields

Admins define typed fields (`POST /api/v1/custom-fields`): text, number, boolean,
date, select, multiselect, `user` and `ci` (a reference to a CMDB item,
optionally restricted to a class). Values live in `tickets.custom` (jsonb, GIN
`jsonb_path_ops`) and are validated on every write: unknown keys, wrong types,
options, dangling or wrong-class references are rejected with per-field 422
errors (`errors["custom.<key>"]`).

* **Linked application / environment** are just fields: `application` = type `ci`
  with `ci_class: application`; `environment` = a `select`. `team_id` already exists on tickets.
* Per-field flags: `required` (at creation), `required_to_resolve` (gates the
  `resolved` transition; values may be supplied in the same call), `agent_only`
  (hidden from and unwritable by requesters), `kinds` (scope to incident/request/…).
* `PATCH` is a merge patch; `null` clears an optional field. Timeline and audit
  record real before/after values.
* Filter lists with `?cf.environment=production&cf.seats=5` (AND; containment for multiselect).
* `key` and `type` are immutable. Retire with `active:false`: data is kept but no longer writable.
* Behaviour note: unknown keys are rejected even when no fields are defined.

### Custom fields on CIs, templates and team routing

* **CI fields:** create a field with `"entity": "ci"` (optionally `classes: ["application"]`); values live in
  `cis.custom`, are validated like ticket fields, and filter with `GET /cis?cf.<key>=`. Ticket and CI keys are separate namespaces.
* **Templates** (`/api/v1/templates`, admin-managed): pre-fill kind, title, body, impact/urgency, team, assignee,
  CI, category, labels and custom values. `POST /tickets {"template_id": ...}`; anything the caller sends wins, custom
  values merge per key. Templates are validated against the field definitions when saved *and* again at use time.
  `requester_visible` templates form a self-service catalogue (requesters never see their routing).
* **Team routing:** if no team is given, the ticket goes to the `owner_team_id` of its `ci_id`, else of the first
  `ci`-type field flagged `routes_team` (e.g. `application`). Applies to requesters too (they can't pick a team).
  An unrouted ticket is routed when its application is set later; a ticket that already has a team is never re-routed.
  The timeline records `routed_team_by`.

## MCP server (AI agents)

`POST /mcp` speaks the Model Context Protocol (Streamable HTTP, JSON responses; protocol 2025-06-18 and older).
Authenticate with the same `Authorization: Bearer pvt_...` token. Tools (search/get/create/update/transition tickets,
comments, links, timeline, SLA, custom fields, templates, teams, users, CMDB search/impact graph/create/update/relate)
are listed per token: only those its scopes allow. Each tool is a mapping onto a REST route executed in-process through the
normal handler chain, so authentication, scopes, requester row-level rules, agent-only fields, validation, rate
limits, optimistic concurrency (`if_match`) and audit attribution are identical to the REST API: there is no second
code path. Deletes are deliberately not exposed. Browser `Origin`s other than the server's own must be allow-listed.
Mint a dedicated, narrowly scoped token per agent. Not implemented: stdio transport, server-initiated streams, resources/prompts.

```json
{ "mcpServers": { "provost": { "type": "http", "url": "https://provost.example.com/mcp",
    "headers": { "Authorization": "Bearer pvt_..." } } } }
```

## Single sign-on (OIDC)

Microsoft Entra ID (Azure AD), Okta, Google Workspace and any OIDC provider. Admins configure providers at
`/api/v1/sso/providers`; register `<PROVOST_PUBLIC_URL>/api/v1/auth/sso/callback` as the redirect URI at the IdP.

```bash
# Entra ID (single tenant only; common/organizations/consumers are refused)
POST /api/v1/sso/providers {"name":"Microsoft","type":"azure","tenant_id":"<tenant guid>","client_id":"...","client_secret":"...",
  "allowed_domains":["example.com"],"group_claim":"groups","role_mappings":{"<group object id>":"admin"}}
# Okta (org server; or pass "issuer" for a custom authorization server)
POST /api/v1/sso/providers {"name":"Okta","type":"okta","domain":"acme.okta.com","client_id":"...","client_secret":"...",
  "role_mappings":{"IT-Admins":"admin","Helpdesk":"agent"}}
# Google (allowed_domains is mandatory, otherwise any Google account could sign in)
POST /api/v1/sso/providers {"name":"Google","type":"google","client_id":"...","client_secret":"...","allowed_domains":["example.com"]}
```

Flow: `GET /auth/sso/providers?workspace=<slug>` lists sign-in buttons -> `GET /auth/sso/{id}/login?return_to=<url>`
(redirects to the IdP) -> callback -> redirect to `return_to?code=...` -> `POST /auth/sso/token {code}` returns a session
token (an ordinary API token expiring after `PROVOST_SESSION_TTL`). With no `return_to` the callback returns the token as JSON (CLI/dev).

Security: authorization code + PKCE + nonce + single-use state bound to a browser cookie; ID token signature, issuer,
audience and expiry verified; identities keyed by the IdP's immutable `sub`, never email; first-login linking to an existing
user needs a verified email (Entra's UPN counts because the issuer is pinned to your tenant); admin only via explicit
`role_mappings` (`default_role` can't be admin; unmatched groups get the default role); `sync_role` re-applies the mapping at each login;
deactivated users are refused; `return_to` is origin-and-path allow-listed; client secrets are AES-256-GCM encrypted
(bound to the provider id); OIDC discovery/token/JWKS calls use the SSRF-safe client; sign-in endpoints are rate limited per IP; logins and
provisioning are audited. Not included yet: SCIM-less deprovisioning is a gap (a user removed at the IdP keeps access until their session expires unless SCIM is set up); SCIM
deprovisioning is covered by SCIM (see below),
enforcing SSO-only (API tokens still work), and Entra's >200-groups overage (use app roles with `"group_claim":"roles"`).

## Identities: people, service accounts, agents

| Who | How they authenticate |
|---|---|
| People | **Email and password**, or SSO (OIDC or SAML), giving a short-lived session; **personal access tokens** (PAT) for scripts |
| Automation (`kind: service`) and AI agents (`kind: agent`) | **Service accounts** with scoped, expiring tokens or **key-pair** login |
| IdP provisioning | A token holding only the `scim` scope |

**First run.** On an empty database the console offers setup (`POST /api/v1/setup`): organisation, name, email and password
create the first admin. It stops working as soon as anything exists. Until then anyone who can reach the server can claim it,
so finish setup before exposing it, or create the admin from the server first with `provost bootstrap`.

**Passwords** are at least 12 characters, stored as Argon2id hashes. Sign-in allows 10 quick tries per address and account,
then one every 10 seconds (per replica). Admins set or reset them under People; people change their own from the account
menu; `provost set-password --email you@example.com` works from the server when no admin can get in. SSO enforcement
(below) applies to passwords exactly as it does to personal access tokens. There is no multi-factor sign-in yet: use SSO for that.

**Service accounts / agents** (`/api/v1/service-accounts`, admin): a non-human user with a role, a description and an
accountable human `owner_id` (defaults to the creator). They never sign in through SSO or SCIM, and appear in the audit log
like anyone else. Deactivate with `PATCH {"active": false}`.

**Personal access tokens** (`POST /api/v1/tokens`): `pvt_...`, stored only as a SHA-256 hash and shown once. Policy: default
lifetime 90 days, hard cap 365 (configurable), scopes can only narrow the owner's role, never exceed the creator's,
optional `allowed_cidrs` source-address allowlist, `POST /tokens/{id}/rotate {"grace_minutes": 10}` issues a replacement
with the same settings and lets the old token overlap briefly. `kind` is `pat` (human) or `service`. IP allowlists use the real peer
address; `X-Forwarded-For` is ignored unless `PROVOST_TRUST_PROXY=true`, and both give way to `PROVOST_CLIENT_IP_HEADER` when set.
When `PROVOST_PUBLIC_URL` starts with `https://`, every response carries `Strict-Transport-Security: max-age=31536000`.

**Key-pair authentication** (RFC 7523 JWT bearer): no shared secret on the wire.
Register a public key (`POST /service-accounts/{id}/keys` with a PEM `public_key`, or `{"generate": true}` to have the server
create a pair and return the private key once). Ed25519, ECDSA P-256/P-384 and RSA >= 2048 (RS256/PS256) are accepted;
the algorithm is pinned per key. The client signs an assertion and exchanges it:

```
header: {"alg":"EdDSA","kid":"<key id>"}
claims: iss=<key id>  sub=<service account id>  aud=<PUBLIC_URL>/api/v1/auth/token  iat  exp(<=5 min)  jti
POST /api/v1/auth/token   grant_type=urn:ietf:params:oauth:grant-type:jwt-bearer&assertion=<jwt>[&scope=tickets:read ...]
-> {"access_token":"pvt_...","token_type":"Bearer","expires_in":900,"scope":"..."}
```
Each `jti` is accepted once (replay-proof), assertions older than 5 minutes are refused, a requested `scope` can only narrow
the account's role, and revoking a key or deactivating the account stops new logins at once (sessions already issued live
at most `PROVOST_ASSERTION_TOKEN_TTL`). Keys can carry an expiry.

Operations (backups and the restore drill, `provost migrate down`, OpenTelemetry tracing, scaling): see [docs/OPERATIONS.md](docs/OPERATIONS.md).
Endpoints that return a one-time secret (token creation/rotation, generated key pairs) reject `Idempotency-Key`, so secrets are never stored for replay.

## Notifications

Built on the transactional outbox, so they are retried with backoff and only sent for changes that committed. Internal notes are never notified.

- **Channels** (`/api/v1/notification-channels`, admin): `type` `slack` (an incoming-webhook URL on `hooks.slack.com`), `teams` (a Workflows webhook
  URL), `discord` (a webhook URL on `discord.com`; mentions are blocked so ticket text cannot ping `@everyone`) or `email` (up to 20 addresses, one message to all,
  needs `PROVOST_SMTP_HOST`). Anything else can use a signed generic webhook (`/api/v1/webhooks`). Only the webhook address is needed, never an account. `events` patterns such as `["ticket.created","ticket.commented"]` (default `ticket.*`), `POST .../{id}/test` to confirm. The webhook URL is a bearer
  secret (as is an address list): it is stored AES-256-GCM encrypted (needs `PROVOST_SECRET_KEY`) and never returned by the API.
- **Email** to the requester and the assignee (never to the person who made the change). Configure an SMTP relay: `PROVOST_SMTP_HOST`, `PROVOST_SMTP_PORT`
  (587), `PROVOST_SMTP_USERNAME`/`PASSWORD`, `PROVOST_SMTP_FROM`, `PROVOST_SMTP_SECURITY` (`starttls` default: refuses a server that cannot encrypt; `tls`; `none`
  for a trusted local relay). `PROVOST_INBOUND_ADDRESS` becomes the Reply-To; `PROVOST_TICKET_URL_TEMPLATE` (e.g. `https://app.example.com/tickets/{ref}`) adds a link.
  Messages are threaded per ticket (`Message-ID` / `References`), carry `Auto-Submitted: auto-generated` so vacation responders stay quiet, and ticket titles can
  never inject headers.
- **Preferences**: `GET/PUT /api/v1/me/notifications` `{"email_enabled": true, "events": [...]}`. Default events: created, assigned, transitioned, commented, SLA breached.

## Email to ticket

`POST /api/v1/inbound/email` (token with the `inbound` scope; use an admin-role service account, like SCIM) turns a message into a new ticket, or a comment when
it is a reply (our own thread headers first, else a `[INC-000123]` tag in the subject). Send the raw message as `message/rfc822`, or JSON
`{from, subject, text, message_id, in_reply_to, references, auth_results}`. Wire it to your MTA, or to Postmark / SES / Mailgun / SendGrid forwarding.

Enable per workspace: `PATCH /workspace {"inbound_email": {"enabled": true, "auto_create_users": false, "require_sender_auth": true, "default_kind": "request"}}`.

- The action is performed **as the sender**, through the normal rules, so a requester can only reply to their own tickets.
- `From` is forgeable, so by default the message must carry an `Authentication-Results` header showing `dmarc=pass` (or aligned `dkim=pass`). That header must be
  added by your own mail server; strip any copy a sender supplied. Without it the request is refused (422).
- Unknown senders are refused unless `auto_create_users` is on (then they become requesters). Auto-replies, bounces, mailing-list mail and our own address are ignored;
  a repeated `Message-ID` is a no-op; quoted history and signatures are trimmed.
- Plain text only: attachments in the email are not imported, and HTML-only mail is reduced to text.

## Attachments

`POST /tickets/{ref}/attachments` (multipart: `file`, optional `internal=true` for agent-only), `GET /tickets/{ref}/attachments`, `GET /attachments/{id}`,
`DELETE /attachments/{id}`. Files live in Postgres (`PROVOST_MAX_ATTACHMENT_BYTES`, default 10 MB; at most 50 files / 100 MB per ticket). The server sniffs the type
itself, strips path and bidi-override characters from names, and serves every download as `attachment` with `nosniff` and a sandbox CSP, so an uploaded HTML or SVG file
cannot execute. Requesters see only their own tickets' non-internal files. There is **no virus scanning**: put a scanner in front if your users upload from the internet.

## Enterprise controls

- **SSO enforcement** (`PATCH /api/v1/workspace {"sso_enforcement": "off|members|all"}`, admin). `members`: humans who are not admins can no longer
  use personal access tokens or passwords and must sign in through SSO; admins keep PATs as break-glass access if the IdP is down. `all`: every human, admins
  included. Service accounts, agents and SCIM tokens are never affected. Safeguards: an active SSO provider must exist, and `all` cannot be set from a
  human's own PAT (it would revoke the token making the call). Enforcement applies on the next request.
- **Sessions**: `GET /sessions` lists your sign-in sessions, `POST /auth/logout` ends the current one, `DELETE /sessions` logs out everywhere.
  Admins offboard someone instantly with `POST /users/{id}/revoke-tokens` (all token kinds, or `{"kinds":["session"]}`).
- **Audit**: `GET /audit/export` streams NDJSON oldest-first (`since`, `until`, `action`, `entity_type`, `limit`, and `after=<last id>` to resume), for
  a SIEM collector. Failed key-pair logins are recorded as `auth.key_pair_failed`. `PROVOST_AUDIT_RETENTION_DAYS` (default 0 = keep forever) drops whole
  monthly partitions older than the limit across **all** workspaces; export first if you need the history.
- **Secret key rotation**: set `PROVOST_SECRET_KEY=<new>` and `PROVOST_SECRET_KEY_PREVIOUS=<old>` (comma-separated for several), restart, run
  `provost rekey`, then remove the previous key once it reports zero failures.

## AI agents: pause, policies, approvals, activity, traces

"Agents" here are service accounts of kind `agent` and apps (AI clients) that people connected over OAuth. People's own sessions and
tokens are not covered; `mcp_agents_only` keeps people's own tokens off `/mcp`.

* **Pause (free).** `PATCH /agents/settings {"paused": true}` refuses every agent request with `403 agents_paused`, on every replica
  within 15 seconds.
* **Policies.** A policy has an effect for changes (`allow`, `approve`, `deny`), rules per action (`GET /agents/actions`), limits per
  minute and changes per day. It only narrows what the token's scopes allow. One policy can be the default for agents without their own.
  REST and MCP go through the same check.
* **Rules on the ticket.** `conditions` give an action a different effect on some tickets: closing a P4 password reset and closing a
  P1 outage are the same action. Each names an action on one existing ticket (`ticket.update`, `ticket.transition`, `ticket.comment`,
  `ticket.merge`, `ticket.link`), an effect, and what to match: `priority` (1-4), `labels` (any of them), `kinds`, and for
  `ticket.transition` the status it moves `to`. They are checked in order before the per-action rules; the first that matches decides.
  They match the ticket as stored, never values the agent sends, and are checked again against the ticket when an approved request
  runs. To stop an agent lowering a priority to get past a rule, give `ticket.update` the same condition. Creating tickets and
  changing many at once cannot have conditions.
* **Approvals.** With `approve`, the request is stored and answered `202 pending_approval` with an `action_request_id` the agent can poll.
  The approvers the policy names decide, else the agent's owner, else any admin. They see its fields with names for ids, and the raw request (method, path and body as sent). Approving runs the stored request once, as the agent;
  it is refused as `stale` if the record changed after the agent asked, and the result names the fields that changed (for example "priority changed from P3 to P1"), from a copy of the record kept when the agent asked and cleared with the body. Scopes and policy are checked before it is
  stored, the body only when it runs: a request with a mistake in it can be approved and then end as `failed`, with nothing changed. Requests expire after 24 hours. Agents and apps can never decide.
* **Activity.** Each request is recorded for 90 days with its action, target, outcome and duration, not its content.
* **Traces.** `PUT /agents/traces` sends one span per agent request over OTLP/HTTP, joined to the caller's `traceparent`. No ticket text.

## Audit streaming, branding, data export, asset sync

* **Audit streaming** posts entries as NDJSON (`http`), to a Splunk HTTP Event Collector, or to Datadog logs, in order and at least once.
* **Branding** is shown before sign-in only when the server holds one workspace.
* **Full export (free).** `GET /export` streams a ZIP of NDJSON files and attachments from one snapshot. Secrets and the audit log are left out.
* **Scheduled export** writes `<prefix>/<table>/dt=<date>/part-00000.parquet` and a manifest once a day, to S3-compatible storage
  (AWS, GCS with HMAC keys, MinIO) or Azure Blob and ADLS with a SAS token. Every run is a full copy.
* **Asset sync** reads managed devices from Microsoft Intune with an app registration that has `DeviceManagementManagedDevices.Read.All`.

Keys and secrets are stored encrypted, so these need `PROVOST_SECRET_KEY`. Addresses on private networks are refused unless
`PROVOST_ALLOW_PRIVATE_WEBHOOKS=true`.

## SAML 2.0

Type `saml` in the same `/api/v1/sso/providers` API, alongside OIDC. Provider needs `metadata_url` (or `metadata_xml`)
from the IdP; the entity id and signing certificate come from it. Give the IdP admin the SP metadata at
`GET /api/v1/auth/saml/{id}/metadata` (entity id and ACS `/api/v1/auth/saml/{id}/acs`, HTTP-POST binding). The login
entry point is the same `/auth/sso/{id}/login` as OIDC, and everything after assertion validation (domain allowlist,
group -> role mapping, JIT provisioning, subject-keyed identities, `sync_role`, audit, session / one-time-code hand-off) is shared.

```bash
POST /api/v1/sso/providers {"name":"Okta SAML","type":"saml","metadata_url":"https://acme.okta.com/app/<id>/sso/saml/metadata",
  "allowed_domains":["example.com"],"group_claim":"groups","role_mappings":{"IT-Admins":"admin"}}
# Entra ID: metadata_url = the app's "App Federation Metadata Url"; group attribute is
#   "http://schemas.microsoft.com/ws/2008/06/identity/claims/groups"; set "attribute_mappings":{"subject":
#   "http://schemas.microsoft.com/identity/claims/objectidentifier"} for an immutable subject.
```
Security: SP-initiated only (unsolicited IdP-initiated responses are refused); the response or assertion must be XML-signed by
the certificate in the metadata; audience, destination, validity window and `InResponseTo` are checked; the request id is
single-use and the login is bound to the starting browser by the state cookie (`SameSite=None; Secure` behind HTTPS because the
response is a cross-site POST). Not done: signing AuthnRequests / encrypted assertions (no SP key pair), Single Logout,
automatic metadata refresh (re-`PATCH` the provider when the IdP rotates its certificate).

## SCIM 2.0 provisioning

Base `/scim/v2` (Users, Groups, ServiceProviderConfig, ResourceTypes, Schemas), for Okta, Entra ID and others.
Create a token for an admin service account with scopes `["scim"]` (it can call nothing else) and paste it into the IdP.
`userName` is the email; `externalId`, `name`, `displayName`, `emails`, `active` and `roles` are mapped; filters are
`attr eq "value"` (userName, externalId, emails.value, id, displayName); `PATCH` handles both Okta (path-less object) and Entra
(path + string booleans). Groups map to **teams** (members add/remove/replace). `DELETE` or `active:false` **deactivates** the
user (tickets and audit history stay) and **revokes all of their tokens and sessions immediately**; provisioning the same
`userName` again reactivates the account. Users created by hand are never silently adopted (409). Service accounts are not visible
through SCIM. Roles come from `roles` if the IdP sends them, else `requester`; the IdP is treated as authoritative, so only give the SCIM
token to a trusted IdP integration. Not implemented: bulk, sort, ETags, enterprise-extension attributes.

## Custom roles, approvals, knowledge base, import, impact

* **Custom roles** (`/roles`): a named scope set layered on base role `agent` or `requester`; never `admin`, `scim` or `inbound`. Assign with `PATCH /users/{id} {"custom_role_id": ...}`; edits apply immediately, including to existing tokens.
* **Change approvals**: a change cannot move `open -> scheduled` without an approved approval (`approval_required` / `approval_pending` / `approval_rejected` / `approval_stale`, all 409). Only the named approver decides; the person who raised the change cannot approve it, and an app connected over OAuth cannot decide for the approver. An approval covers the plan as it stood when it was decided: editing the title, description, impact, urgency, CI, category or custom fields afterwards puts it back to pending and asks the approver again (labels, assignee and team do not), and custom fields sent with the `scheduled` transition must not change the approved plan. Toggle with workspace `change_approval_required`.
* **Knowledge base** (`/kb/articles`): versioned articles, draft/published/archived, `audience` all|staff, relevance-ranked search (`?q=`), link to tickets and get suggestions from the ticket title. Requesters see only published `audience=all` articles.
* **Bulk import** (`POST /cis/import`, `/tickets/import`): JSON or CSV, max 500 rows, per-row results, `?dry_run=true`. CIs upsert by class+name. Ticket import is not idempotent.
* **Impact analysis** (`GET /cis/{id}/impact`, `/tickets/{ref}/impact`): affected CIs, open tickets on them, owning teams.

## MCP OAuth, console, licensing, Kubernetes

* **OAuth 2.1 for MCP clients.** `/mcp` answers 401 with `resource_metadata`; clients discover
  `/.well-known/oauth-protected-resource` and `/.well-known/oauth-authorization-server`, register at
  `POST /oauth/register` (public clients, https or loopback redirects), and run authorization code + PKCE (S256 only).
  `/oauth/authorize` sends the browser to the consent screen (`PROVOST_OAUTH_CONSENT_URL`, default the bundled
  `/oauth/consent`); the signed-in person approves via `POST /api/v1/oauth/authorize`. Access tokens live 1 h,
  refresh tokens 30 d and rotate; reusing a rotated refresh token revokes the whole grant. Apps never receive `admin`,
  `scim` or `inbound`, and can hold only scopes their user holds. The `resource` parameter is accepted but not audience-bound.
* **MCP resources and prompts.** Templates `provost://ticket/{ref}`, `provost://ci/{id}`, `provost://kb/{slug}` (read through the
  caller's own permissions) and prompts `triage_ticket`, `draft_resolution`, `change_risk_review`, `summarize_queue`.
* **Console** at `/`: dependency-free static app (strict CSP, no inline script, values rendered as text). Tickets, approvals,
  knowledge base, admin tables, OAuth consent. SSO return target `<PROVOST_PUBLIC_URL>/login` is allowed automatically.
  The token is kept in `sessionStorage`, so it dies with the tab.
* **Licensing.** Enterprise features (`custom_roles`, `multi_sso`, `scim`, `audit_export`, `agent_governance`,
  `branding`, `data_export`, `asset_sync`) answer `402 licence_required` unless a signed
  licence covers them. An admin installs or removes it in the console (`PUT` / `DELETE /api/v1/licence`, audited); it is stored
  in the database and every server sharing it reloads within a minute. `PROVOST_LICENCE` / `PROVOST_LICENCE_FILE`, when set,
  take precedence and the console cannot change them: set one on a server that hosts several workspaces, since any workspace
  admin can otherwise change the instance's licence. Official builds embed the vendor key with
  `-ldflags "-X .../internal/licence.VendorKey=..."`; a plain source build has no key and nothing is gated. Expired licences keep working 14 days.
  This is licence compliance, not DRM. See `../ee/README.md`; `ee/LICENSE.md` is a placeholder.
* **Kubernetes (Helm).** `charts/provost` at the repository root; every `PROVOST_*` setting is a value (`config:` for plain, `secrets:` or
  `existingSecret:` for secret). Quick start with a throwaway bundled database:

      helm install provost charts/provost -n provost --create-namespace \
        --set postgresql.enabled=true --set postgresql.password=change-me \
        --set secrets.SECRET_KEY=$(openssl rand -base64 32) --set config.PUBLIC_URL=https://provost.example.com
      kubectl -n provost exec deploy/provost -- /provost bootstrap --email you@example.com

  First admin: set `bootstrap.enabled=true` and `bootstrap.email`, ideally with `bootstrap.tokenSecret` (a Secret holding the admin
  token); a post-install Job runs `provost bootstrap --if-empty`, which does nothing once an admin exists. `--token-env VAR` installs
  an operator-supplied token instead of printing a generated one. Tagging `v*` publishes `ghcr.io/vizentro-labs/provost` (workflow `image.yml`). See `charts/provost/README.md` and `values-evaluation.example.yaml` for a quick install.

  Production: external PostgreSQL via `database.existingSecret`, `topology: split`, ingress, autoscaling; see
  `values-production.example.yaml`. Migrations run at pod start under a Postgres lock (`migrations.mode: auto`) or as a Helm hook
  (`hook`, needs a pre-existing database Secret). Pods run non-root with a read-only filesystem. CI installs and upgrades
  the chart on a kind cluster, with both example values files.

## Measured (4 shared vCPU box, Postgres untuned: 128 MB shared_buffers, fsync on)

300k tickets, 64 concurrent clients, load generator + server + Postgres on the same
4 cores, 25 % durable writes: **~1.5k req/s, zero errors**; read-only mix ~3k req/s.
Uncontended: ticket by id 0.6 ms, list 1.3 ms, create 3.5 ms. Worst-case text search
(rare or multi-word terms) 15 to 75 ms. Reproduce with `make loadtest`. Real
hardware with a tuned Postgres will do considerably better; treat these as a floor.

## Tests

```bash
make test-unit                      # workflows, business-hours/DST maths
make test DB=postgres://…           # + integration (needs an EMPTY-ish dedicated database)
```
Integration tests cover lifecycle/SLA, concurrency (unique numbers, one winner),
tenant isolation, role/scope permissions, idempotency, pagination, CMDB cycles,
audit immutability, rate limiting, input hardening, webhook delivery + signature,
SSRF, and the job queue (exactly-once across competing workers, retry/dead-letter,
orphan reclaim). Do not run a server against the test database concurrently:
its workers would compete for the tests' jobs.

## Known gaps / next steps

Not built yet: SAML SLO / encrypted assertions, SCIM bulk, audit hash-chain (the planned paid `ee/` tier),
IMAP polling, virus scanning, S3 attachment storage, pgvector retrieval, and the
`ee/` directory/licensing. Knowledge-base search is lexical (no stemming). Limitations to be aware of:


* Custom fields: `ci`/`user` references are validated on write but not FK-protected, so they can dangle after deletion; no custom fields on CIs yet; no ticket templates or auto-routing of team from application owner.

* Rate limiting is per process (N replicas ⇒ N× the limit); use a gateway for a strict global cap.
* Token revocation/deactivation takes effect instantly on the replica that handled it, within 15 s on others.
* Outbox ordering is best-effort across concurrent transactions; consumers should be idempotent (deliveries are at-least-once; `X-Provost-Delivery` is the dedupe key).
* Webhook signing secrets are stored in plaintext (HMAC needs them): encrypt at rest or use a KMS before production. SSO client secrets are encrypted with `PROVOST_SECRET_KEY` (no key rotation yet).
* CI search (`/cis?q=`) still uses substring `ILIKE`; fine for thousands of CIs, revisit beyond that.
* `Dockerfile` and the root `docker-compose.yml` have not been built end to end in CI; the compose file and its first-run setup step were checked without a Docker daemon (`docker compose config`, and `provost bootstrap --if-empty --token-env` against a fresh database).
* Requires PostgreSQL 15+ (composite-FK `ON DELETE SET NULL (col)`); tested on 16.

## Portal assistant (bring your own key)

Without a key the portal assistant is a guided, rule-based intake, and the chat refuses every message (`503 not_configured`).
With one it is a chat that proposes a ticket, which the person reviews and sends with their own access. The model sees the
conversation, published forms and public help articles.

An admin connects the key in the console (Admin, AI assistant) or with `PUT /api/v1/settings/ai`. It is stored encrypted
(needs `PROVOST_SECRET_KEY`), never returned, and used only for that workspace; the model address goes through the same
public-address-only client as webhooks. The variables below are the operator's fallback for self-hosting and apply only to
a workspace with no key of its own. A hosted service should leave them unset so every customer brings their own key.

| Variable | Meaning |
|---|---|
| `PROVOST_AI_PROVIDER` | `anthropic` (default) or `openai` for any OpenAI-compatible chat completions endpoint with tool calling |
| `PROVOST_AI_API_KEY` | Your key. Stays on the server |
| `PROVOST_AI_MODEL` | Required for `openai`; `anthropic` defaults to `claude-opus-5-5` |
| `PROVOST_AI_BASE_URL` | Override the endpoint, e.g. `http://host.docker.internal:11434/v1` |

Each person gets 10 messages in a burst, then one every 5 seconds (per server process). A reply must arrive within 25 seconds.

## Automation rules

Admin → Automation (`/api/v1/automation/rules`). A rule has a **trigger** (ticket created, edited, status
changed, publicly commented, SLA warning, SLA breached), **conditions** that must all match, and **actions**:
assign to the least busy team member, set team, assignee, impact or urgency, add a label or internal note,
notify a person. Rules run in order in background jobs a few seconds after the event. A rule applies
completely or not at all, and each run is listed under Recent activity. Changes are attributed to an inactive
"Automation" account, whose own events never start rules, so rules cannot loop. An SLA warning fires once,
when three quarters of a target has passed (wall-clock between start and due time).

## Form builder

Admin → Forms and routing. A form's `layout` orders its blocks: summary, requester, details, file upload,
questions, headings, instructions, dividing lines and page breaks. Each can be reworded for that form, made half
width or shown only when another question has a given answer (a hidden required question or file is not demanded,
in the browser and on the server). A form with an empty layout uses the standard order.

Questions are shared across the workspace and managed under Admin → Questions, or from the builder. Editing one
changes every form that uses it. A form can offer only some of a question's choices (`choices` on the block); if
the question is later edited so that none of those remain, the form offers all of them. Types: short and long
text, pick one (list or buttons), pick several, yes/no, number, date, time, email, phone, web address and a person.
Staff see the answers on the ticket.

Files picked on a form are uploaded at once (`POST /api/v1/uploads`) and move onto the ticket when it is sent
with their ids in `file_ids` (at most 10), so a form can require one. Saved drafts keep them; uploads that no
draft mentions are removed after a day. The portal assistant sends people to the form itself when it requires a
file. MCP clients cannot upload, so they cannot raise tickets from such a form.

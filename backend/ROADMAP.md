# Provost backend roadmap

Status of the gaps identified after the identity work (SSO, SAML, SCIM, service accounts, key-pair auth).
Update this file as items land.

## Stage 1: security and hygiene  (done)
- [x] SSO enforcement per workspace (`off` / `members` / `all`), with admin break-glass and lock-out guards
- [x] Session lifecycle: `POST /auth/logout`, `GET/DELETE /sessions`, admin `POST /users/{id}/revoke-tokens`
- [x] Failed key-pair logins written to the audit log (`auth.key_pair_failed`); `/auth/token` was already per-IP rate limited
- [x] Secret-key rotation: `PROVOST_SECRET_KEY_PREVIOUS` + `provost rekey`
- [x] Audit export (NDJSON, resumable) and retention (`PROVOST_AUDIT_RETENTION_DAYS`, partition drop)
- [x] CI pipeline (gofmt, vet, race tests on Postgres 16, govulncheck, docker build)

## Stage 2: security review and performance  (done)
- [x] Security review pass over auth, SAML, SCIM, key-pair, MCP (2 real bugs found and fixed: secrets persisted by the idempotency store; token rotation could copy a broader sibling token)
- [x] Re-run the load test: ~1.55k req/s mixed, ~3.4k read-only, unchanged from before the identity work
- [x] OpenTelemetry tracing (OTLP), backup + restore drill scripts, docs/OPERATIONS.md, down migrations (`provost migrate down`)

## Stage 3: notifications and collaboration  (done, see limitations in the README)
- [x] Notification channels: email (SMTP), Slack, Teams; per-user preferences (builds on outbox + webhooks)
- [x] Inbound email-to-ticket (HTTP endpoint for an MTA or provider; no built-in IMAP poller or SMTP listener)
- [x] Attachments (Postgres storage; S3-compatible object storage not implemented; no virus scanning)

## Stage 4: ITSM depth
- [x] Custom roles (RBAC beyond admin/agent/requester)
- [x] Change approvals (gate on open -> scheduled, segregation of duties); problems use the existing known-error workflow
- [x] Knowledge base (versions, draft/published/archived, search, ticket links, suggestions)
- [x] Bulk import for CIs and tickets (JSON/CSV, dry run); CMDB impact analysis (CI and ticket level)

## Stage 5: ecosystem
- [x] MCP OAuth 2.1: RFC 9728/8414 discovery, dynamic client registration, auth code + PKCE (S256), rotating refresh tokens with reuse detection; MCP resources (`provost://ticket|ci|kb/...`) and prompts
- [~] Generated SDKs: `make sdk` target + validated OpenAPI contract; generators not run here, response schemas still thin (see `sdk/README.md`)
- [x] Helm chart (`deploy/helm/provost`): values-driven config, secrets, split API/worker, ingress, HPA, PDB; lint/render in CI, not installed on a cluster. Terraform provider was built then removed (YAGNI)
- [x] `ee/` licence gating (signed licences, grace period, `provost-licence` vendor tool); gated: custom_roles, saml, scim, audit_export. `ee/LICENSE.md` is a placeholder needing counsel
- [x] Admin / agent console at `/` (tickets, approvals, knowledge base, admin tables, OAuth consent); read-mostly, no admin editing yet

## Pre-release verification (done)
- [x] Docker image built from the real Dockerfile and run read-only, non-root, all capabilities dropped: migrates, serves, console loads, unattended bootstrap works (compose itself not run: no bridge networking in the build sandbox)
- [x] Load-test errors on an empty database diagnosed: a load-test bug (hard-coded ref), not a server fault; fixed, 0 errors
- [ ] Not yet: real cluster install of the chart, real MCP client over OAuth, real IdP (Okta/Azure), external security review

## ServiceNow gap programme

Built one tested piece at a time, in this order. `[x]` means built with tests.

- [x] Automation rules: routing, least-busy assignment, notify, SLA warning at 75% and escalation
- [ ] Request approvals and fulfilment tasks
- [ ] Satisfaction survey on resolution
- [ ] Watchers, time tracking
- [ ] Scheduled report emails, recurring tickets
- [ ] On-call rotas and paging
- [ ] Major incident management
- [ ] Change calendar: blackout windows, clash detection, risk score
- [ ] Asset lifecycle: warranties, licences, contracts
- [ ] Monitoring connectors (alerts open incidents)
- [ ] Asset discovery
- [ ] Raising tickets from Slack and Teams
- [ ] AI for staff: summaries, suggested fixes, article drafts, change risk
- [ ] Other service desks (HR, facilities)
- [ ] Analytics: trends and process mining
- [ ] Other languages
- [ ] Mobile app

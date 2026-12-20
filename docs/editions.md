# Editions: what is free and what is paid

Decided 2026-12. Rule: **what staff use every day is free;
what a company's managers and security reviewers ask for is paid.** Making a paid feature free later is
easy; taking a free one away upsets people, so when in doubt start paid-for-hosting only and open it up later.
**Decide free or paid for every new feature when it is planned, and record it here.**

| Free (AGPL, self-host or hosted) | Paid |
|---|---|
| Tickets (including CSV import and linked help articles), portal, knowledge base, assets (register, relationships, CSV import, impact) | Custom roles (`custom_roles`) |
| Forms and automation rules; teams (create, rename, members, leads) | SCIM user provisioning (`scim`) |
| API, MCP server, assistant with your own key | Audit export (`audit_export`) |
| First-run setup and email and password sign-in | |
| One sign-in provider (OIDC, Azure, Okta, Google or SAML) | Several sign-in providers (`multi_sso`) |
| SLAs and SLA settings screens, reports, dashboards, approvals (change approval and approvals requested on any ticket) | Support, hosting, high availability (services, not code) |
| Notification channels (Slack, Teams, Discord, email) and signed webhooks | |
| AI assistant with your own key, set by an admin, with its response time limit | |
| Admin sections: workspace settings, audit log (viewing), performance monitoring, metrics endpoints page, licence status and key installation, connections, plugins page | |
| API access: service accounts and AI agents with tokens and key pairs, personal API tokens, sign-in sessions, signing a person out everywhere | |

## Planned

Decided 2026-12-20, not built yet. Features move to the table above when they ship.

| Planned feature | Free | Paid |
|---|---|---|
| Agent governance | Scopes, IP allowlists, switching off a single agent, the audit log (all available today); pausing all agents | Policies per agent, human approval before chosen actions, limits per agent, activity report (`agent_governance`) |
| Agent traces | Server tracing over OTLP, set by environment variable (available today) | An OTLP endpoint per workspace, set in the console, with a span per agent tool call (part of `agent_governance`) |
| Audit streaming | Viewing the audit log (available today) | Continuous delivery to a SIEM (part of `audit_export`) |
| Branding | | Logo, accent colour, portal and email branding; custom domain on the hosted service (`branding`) |
| Data export | A full export of your own data | Scheduled Parquet files to S3, ADLS or GCS; Iceberg tables later, if customers ask (`data_export`) |
| Asset sync | CSV import and the API (available today) | Scheduled sync from Microsoft Intune first (`asset_sync`) |

Not planned for now: separate exporters for Snowflake, Databricks or DuckDB, since all three can read Parquet and Iceberg.

## How it is enforced

- **Hosted service** ([provostdesk.com](https://provostdesk.com/#pricing)): the plan decides who gets the paid features (Business and Enterprise); no key needed.
- **Self-install:** a signed licence key, checked offline. An admin installs it in Admin › Settings › Licence, or the server
  reads it from `PROVOST_LICENCE`, which takes precedence. Official builds embed the vendor
  key; a plain source build has no key and runs everything unrestricted (the licence terms, not the code,
  forbid production use of the `ee_*` files without a key).
- The one-provider limit is the lightest lock (its call site is AGPL). Treat it as a commercial signal, not DRM.

Open questions to settle with real customers: whether audit export should stay paid for small teams, and
whether `multi_sso` should be per-seat or flat.

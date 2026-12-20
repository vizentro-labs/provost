<div align="center">

<img src="frontend/public/favicon.svg" alt="Provost" width="72" height="72">

# Provost

An open-core IT service desk: tickets, a self-service portal, SLAs, knowledge, assets and an API with an MCP server.

[![Backend CI](https://github.com/vizentro-labs/provost/actions/workflows/backend-ci.yml/badge.svg)](https://github.com/vizentro-labs/provost/actions/workflows/backend-ci.yml)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue.svg)](LICENSE)

</div>

Run it yourself (see [Installation](#installation)), or let us run it for you: hosted plans start at $149 a month, at [provostdesk.com](https://provostdesk.com/#pricing).

<img src="docs/images/queue.png" alt="The queue with a ticket open beside it" width="100%">

## What it is

Provost is a Go service backed by PostgreSQL. The React console and portal are built into the same binary, so a deployment is one process and one database.

It is early software (version 0.3). The core is AGPL-3.0. A few features aimed at larger organisations are under a separate licence in `ee/`; see [Free and paid](#free-and-paid).

## Installation

Provost runs as one container next to PostgreSQL. Use Docker Compose on a single machine or the Helm chart on Kubernetes. To look around first, start the demo, which comes with sample data.

### Docker Compose

You need Docker with Compose.

```bash
docker compose up --build
```

Open <http://localhost:8080/>. The first visit asks you to create the admin account (organisation name, your name, email and password). After that the same address is the sign-in page.

> [!WARNING]
> Until the admin account exists, whoever opens the app first can create it. This setup only listens on this machine. Finish setup and change the database password before exposing the port in `docker-compose.yml`.

- Reset the admin password: `docker compose exec provost /provost set-password --email you@example.com`
- Data lives in the `pgdata` volume. `docker compose down` keeps it; `docker compose down -v` deletes it.
- Email, single sign-on, retention, AI and the other settings are environment variables or admin screens: see [`backend/README.md`](backend/README.md).

### Kubernetes (Helm)

A Helm chart is in [`charts/provost`](charts/provost). It uses the published image, `ghcr.io/vizentro-labs/provost`. To try it with a bundled database:

```bash
helm install provost charts/provost -n provost --create-namespace \
  -f charts/provost/values-evaluation.example.yaml \
  --set postgresql.password="$(openssl rand -hex 16)" \
  --set secrets.SECRET_KEY="$(openssl rand -base64 32)"
kubectl -n provost port-forward svc/provost 8080:80
```

For production, start from [`values-production.example.yaml`](charts/provost/values-production.example.yaml). The [chart README](charts/provost/README.md) covers both and the main values.

### See it with demo data

A second stack loads a made-up company, Harborline Logistics: about 165 people in six teams, around 900 tickets with conversations and SLA results, changes waiting for approval, forms, articles, assets, dashboards and rules.

```bash
docker compose -f docker-compose.demo.yml up --build -d    # about a minute the first time
docker compose -f docker-compose.demo.yml down -v          # remove it
```

Open <http://localhost:8081/> and sign in with the password `provost-demo-password` as one of:

| Person | Role | Email |
| --- | --- | --- |
| Priya Raman | Admin | `priya.raman@harborline.example` |
| Marcus Bell | Service desk lead | `marcus.bell@harborline.example` |
| Jo Park | Service desk agent | `jo.park@harborline.example` |
| Sam Okafor | End user | `sam.okafor@harborline.example` |

<details>
<summary>Notes</summary>

- It has its own database and only listens on this machine, because the password is public. API tokens for the same people are in `docker-compose.demo.yml`.
- Dates are relative to when the data was loaded, so tickets drift past their targets as days pass. Reload to reset.
- `provost seed-demo` loads the same data into any empty workspace. Run it before the server starts so automation rules do not react to the history as it is written.

</details>

## Free and paid

Day-to-day service desk features are free. Features mainly needed by larger organisations need a licence. Details in [`docs/editions.md`](docs/editions.md).

| Free (AGPL-3.0) | Paid (Provost Enterprise Licence) |
|---|---|
| Tickets, portal, knowledge base, assets, approvals | Custom roles |
| Forms, routing, automation, SLAs, dashboards | SCIM user provisioning |
| REST API, MCP server, assistant with your own AI key | Audit log export, and streaming to a SIEM |
| One single sign-on provider | More than one single sign-on provider |
| Email, Slack, Teams, Discord and webhooks | Agent policies, approvals, limits, activity and traces |
| Pausing all AI agents | Your own name, colour and logo |
| Downloading all your data | Scheduled Parquet export; asset sync from Microsoft Intune |

Self-hosted installs unlock paid features with a signed licence key, checked offline. An admin pastes it in Admin › Settings › Licence, or the server reads it from `PROVOST_LICENCE`. Questions: <support@vizentro.com>.

## What it does

- **Tickets.** Incidents, requests, changes and problems, with conversation, internal notes, attachments, links, bulk actions and a full history.
- **Queue.** Saved views, teams, assignment and a split view for working through tickets with the keyboard.
- **Portal.** Where end users raise incidents and requests, follow them and read help articles. An optional assistant drafts the ticket from a description; the person still reviews and sends it.
- **SLAs.** Response and resolution targets per priority, business calendars, pausing while waiting on the requester, and warnings and breaches recorded in the history.
- **Approvals.** Changes can require approval; agents can also ask a named person to approve any ticket.
- **Knowledge base.** Articles, suggested on tickets and in the portal as people type.
- **Assets.** A register of configuration items with attributes, relationships, CSV import and an impact view.
- **Dashboards.** Per-role dashboards built from a query builder. Every chart can be shown as a table.
- **Automation.** Rules triggered by ticket events, with each action recorded.
- **Notifications.** Email, Slack, Microsoft Teams, Discord and signed webhooks.
- **API and MCP.** A REST API with an OpenAPI spec and scoped tokens, and an MCP server so AI agents can work tickets under their own identity. Agent actions are labelled in the history.
- **Sign-in.** Email and password, or single sign-on with Google, Microsoft Entra ID, Okta, OIDC or SAML.
- **Operations.** An admin overview of the running server, response-time graphs, an audit log and Prometheus metrics.

<table>
<tr>
<td width="50%"><img src="docs/images/portal.png" alt="The portal home page"></td>
<td width="50%"><img src="docs/images/form.png" alt="Raising an incident in the portal"></td>
</tr>
<tr>
<td align="center"><sub>Portal</sub></td>
<td align="center"><sub>Raising an incident</sub></td>
</tr>
<tr>
<td width="50%"><img src="docs/images/dashboard.png" alt="A service desk dashboard"></td>
<td width="50%"><img src="docs/images/assets.png" alt="An asset with its relationships and impact"></td>
</tr>
<tr>
<td align="center"><sub>Dashboard</sub></td>
<td align="center"><sub>Asset and its impact</sub></td>
</tr>
<tr>
<td width="50%"><img src="docs/images/admin.png" alt="Admin overview"></td>
<td width="50%"><img src="docs/images/settings.png" alt="Settings: people"></td>
</tr>
<tr>
<td align="center"><sub>Admin overview</sub></td>
<td align="center"><sub>Settings</sub></td>
</tr>
</table>

## Develop

```bash
# Backend: Go 1.26 and PostgreSQL 15+
cd backend
export PROVOST_DATABASE_URL='postgres://user:pass@localhost:5432/provost?sslmode=disable'
go run ./cmd/provost serve                                 # http://localhost:8080
PROVOST_TEST_DATABASE_URL='postgres://user:pass@localhost:5432/provost_test?sslmode=disable' go test ./...

# Frontend: Node 20+. The build writes into backend/internal/ui/static, which the binary embeds
cd frontend
npm install
npm run dev       # :5173, proxies /api to :8080
npm run build     # then rebuild the Go binary
```

```
backend/    Go service: REST API, jobs, notifications, SLA engine, MCP, SSO, migrations
frontend/   React, Vite, TanStack Query, React Aria and Tailwind: console and portal
ee/         Source-available paid features (Provost Enterprise Licence)
charts/     Helm chart for Kubernetes
docs/       Editions and screenshots
```

UI conventions are in [`frontend/DESIGN.md`](frontend/DESIGN.md). Files for paid features are named `ee_*` and carry the licence header; CI checks this with `ee/check-headers.sh`.

## Documentation

| | |
|---|---|
| [`backend/README.md`](backend/README.md) | Configuration, API, SSO, SCIM, notifications, assistant, operations |
| [`docs/editions.md`](docs/editions.md) | What is free, what is paid, and how it is enforced |
| [`CONTRIBUTING.md`](CONTRIBUTING.md) | How to contribute (a CLA applies) |
| [`SECURITY.md`](SECURITY.md) | Reporting a vulnerability. Please do not open a public issue. |

## Licence

Everything except `ee/` is under the [GNU AGPL-3.0](LICENSE). `ee/` and files named `ee_*` are under the [Provost Enterprise Licence](ee/LICENSE.md). The name and logo are covered by [`TRADEMARK.md`](TRADEMARK.md). See [`NOTICE`](NOTICE).

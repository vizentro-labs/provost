<div align="center">

<img src="frontend/public/favicon.svg" alt="Provost" width="84" height="84">

# Provost

**Open-core IT service management for teams that want fast tickets, honest SLAs and an API that AI agents can use.**

[![Backend CI](https://github.com/vizentro-labs/provost/actions/workflows/backend-ci.yml/badge.svg)](https://github.com/vizentro-labs/provost/actions/workflows/backend-ci.yml)
[![License: AGPL-3.0](https://img.shields.io/badge/license-AGPL--3.0-blue.svg)](LICENSE)
[![Enterprise features](https://img.shields.io/badge/ee%2F-Provost%20Enterprise%20Licence-0e2a5c.svg)](ee/LICENSE.md)
![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![PostgreSQL](https://img.shields.io/badge/PostgreSQL-15%2B-4169E1?logo=postgresql&logoColor=white)
![React](https://img.shields.io/badge/React-19-61DAFB?logo=react&logoColor=black)
![MCP](https://img.shields.io/badge/MCP-server-8A2BE2)
[![PRs welcome](https://img.shields.io/badge/PRs-welcome-brightgreen.svg)](CONTRIBUTING.md)

[Quick start](#quick-start) ·
[Live demo data](#try-it-full-of-data) ·
[Features](#features) ·
[Free vs paid](#free-and-paid) ·
[Develop](#develop) ·
[Docs](#documentation)

<img src="docs/images/dashboard.png" alt="The Provost service desk dashboard" width="900">

</div>

---

## Why Provost

- **One small binary.** Go and PostgreSQL behind a REST API. The React console is built in and served by the same process: no queue server, no search cluster.
- **Built for the people who work tickets.** Dense, keyboard friendly, and every status carries an icon and a word, never colour alone.
- **AI that stays in its lane.** An MCP server lets agents work tickets with their own scoped tokens, and every action is labelled as an agent in the history. The portal assistant runs on **your** AI key and only drafts a ticket: people always review and send.
- **Self-host today.** The core is open source (AGPL-3.0). A hosted version is coming soon.

## Features

| | |
|---|---|
| **Tickets** | Incidents, requests and changes with a full history, links, attachments, bulk actions and live presence. |
| **Queue and routing** | Forms, rules and teams decide where a ticket lands. Take it, assign it, escalate it. |
| **End-user portal** | A calm place to raise a request, follow it and find answers. Guided intake with an optional AI assistant. |
| **Approvals** | Change approval, approver reminders and a decision trail. |
| **SLAs** | Response and resolution targets, business calendars, pause and resume with credit, warnings and breaches in the history. |
| **Knowledge base** | Articles suggested on the ticket and in the portal. |
| **Assets** | A configuration register with relationships and impact. |
| **Dashboards and search** | Ready-made dashboards per role, shareable, with a query builder. Every chart has a table view. |
| **Automation** | Rules that react to events, with a visible audit trail. |
| **Notifications** | Slack, Microsoft Teams, Discord, email and signed webhooks. No accounts or apps needed, only a webhook address. |
| **MCP and API** | REST with an OpenAPI spec, scoped tokens, and an MCP server for agents. |
| **Security** | Sign-in with Google, Microsoft Entra ID, Okta, OIDC or SAML; encrypted stored secrets; SSRF-safe outbound calls; an audit log. |
| **Operations** | Admin overview, p50/p95/p99 performance graphs, Prometheus metrics, a licence page and a clean admin menu. |

<table>
<tr>
<td width="50%"><img src="docs/images/ticket.png" alt="A ticket with its SLA clocks and history"></td>
<td width="50%"><img src="docs/images/portal.png" alt="The end-user portal"></td>
</tr>
<tr>
<td align="center"><sub>A ticket: SLA clocks, actions and a readable history</sub></td>
<td align="center"><sub>The portal, as an end user sees it</sub></td>
</tr>
</table>

## Quick start

You need Docker with Compose.

```bash
docker compose up --build
```

Open <http://localhost:8080/>. The first visit asks you to **create your admin account**: organisation name, your name, email and password. After that the same address is the sign-in page, with a button for each single sign-on provider you add under Admin.

You get the support console (queue, dashboards, knowledge, admin) and **Get help** in the menu shows what an end user sees.

> [!WARNING]
> Until the admin account exists, whoever opens the app first can create it. The quick start only listens on this machine. Finish setup and change the database password before changing the port mapping in `docker-compose.yml`.

- Forgot the admin password? `docker compose exec provost /provost set-password --email you@example.com`
- Upgrading from a version that signed in with a token: run the same command once to give your admin a password.
- Data lives in the `pgdata` volume. `docker compose down` keeps it; `docker compose down -v` wipes it.
- Email, single sign-on, retention, AI and the rest are environment variables: see [`backend/README.md`](backend/README.md).

## Try it full of data

A second stack ships a made-up company, Harborline Logistics, four months into using Provost: about 165 people in six teams, roughly 900 tickets with conversations and SLA results, a live major incident, changes waiting for approval, forms, articles, assets, dashboards and rules.

```bash
docker compose -f docker-compose.demo.yml up --build -d    # about a minute the first time
docker compose -f docker-compose.demo.yml down -v          # throw it away
```

Open <http://localhost:8081/> and sign in with the password `provost-demo-password`, picking whose eyes to look through:

| Person | Role | Email |
| --- | --- | --- |
| Priya Raman | Admin | `priya.raman@harborline.example` |
| Marcus Bell | Service desk lead | `marcus.bell@harborline.example` |
| Jo Park | Service desk agent | `jo.park@harborline.example` |
| Sam Okafor | End user | `sam.okafor@harborline.example` |

<details>
<summary>Good to know</summary>

- It has its own database and only listens on this machine, because that password is public. API tokens for the same people are in `docker-compose.demo.yml`.
- Dates count back from the moment of seeding, so more tickets become overdue as days pass. Reseed to freshen it. The audit log shows the seed time.
- `provost seed-demo` fills any empty, bootstrapped workspace with the same data. Run it **before** the server starts, so automation rules and notifications do not react to the history as it is written.

</details>

## Free and paid

What staff use every day is free. What a company's managers and security reviewers ask for is paid. Full details and the reasoning are in [`docs/editions.md`](docs/editions.md).

| Free (AGPL-3.0) | Paid (Provost Enterprise Licence) |
|---|---|
| Tickets, portal, knowledge base, assets | Custom roles |
| Forms, routing and automation | SCIM user provisioning |
| REST API, MCP server, assistant with your own key | Audit log export |
| One sign-in provider (OIDC, Entra ID, Okta, Google or SAML) | More than one sign-in provider |
| SLAs, reports, dashboards, approvals | Support, hosting and high availability |
| Slack, Teams, Discord, email and webhooks | |

Self-installs unlock paid features with a signed licence key (`PROVOST_LICENCE`), checked offline. The hosted service, coming soon, will use plans instead. Questions: <support@vizentro.com>.

## Develop

```bash
# Backend: Go 1.26 and PostgreSQL 15+
cd backend
export PROVOST_DATABASE_URL='postgres://user:pass@localhost:5432/provost?sslmode=disable'
go run ./cmd/provost serve                                 # http://localhost:8080, then create your admin account
PROVOST_TEST_DATABASE_URL='postgres://user:pass@localhost:5432/provost_test?sslmode=disable' go test ./...

# Frontend: Node 20+. The build writes into backend/internal/ui/static, which the binary embeds
cd frontend
npm install
npm run dev       # hot reload on :5173, proxies /api to :8080
npm run build     # then rebuild the Go binary
```

### Layout

```
backend/    Go service: REST API, jobs, notifications, SLA engine, MCP, SSO, migrations
frontend/   React + Vite + TanStack Query + Tailwind console and portal
ee/         Source-available paid features (Provost Enterprise Licence)
docs/       Editions and screenshots
```

Design rules for the console live in [`frontend/DESIGN.md`](frontend/DESIGN.md). New files for paid features must be named `ee_*` and carry the licence header; CI checks it with `ee/check-headers.sh`.

## Documentation

| | |
|---|---|
| [`backend/README.md`](backend/README.md) | Configuration, API, SSO, SCIM, notifications, assistant, operations |
| [`docs/editions.md`](docs/editions.md) | What is free, what is paid, and how it is enforced |
| [`SECURITY.md`](SECURITY.md) | Reporting a vulnerability |
| [`CONTRIBUTING.md`](CONTRIBUTING.md) | How to contribute (a CLA applies) |

## Contributing and security

Pull requests are welcome. Please read [`CONTRIBUTING.md`](CONTRIBUTING.md) first: contributions are accepted under the [CLA](CLA.md). Found a vulnerability? Please do **not** open a public issue; follow [`SECURITY.md`](SECURITY.md).

## Licence

Everything except `ee/` is under the [GNU AGPL-3.0](LICENSE). `ee/` and files named `ee_*` are under the [Provost Enterprise Licence](ee/LICENSE.md). The name and logo are covered by [`TRADEMARK.md`](TRADEMARK.md). See [`NOTICE`](NOTICE).

<div align="center"><sub>Made by <a href="https://www.vizentro.com">Vizentro</a> in Guadalajara, Jalisco.</sub></div>

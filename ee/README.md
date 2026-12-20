# ee/ — enterprise edition

Provost's core (everything outside this directory) is AGPL-3.0. The enterprise tier is delivered
as **licence-gated features**, not a separate fork: the code stays in this repository and is
switched on by a signed licence (see `backend/internal/licence`).

Gated features today: `custom_roles`, `multi_sso` (a second sign-in provider; one provider of any type, SAML included, is free), `scim`, `audit_export` (the file export and
streaming to a SIEM), `agent_governance`, `branding`, `data_export` (scheduled Parquet files), `asset_sync`. Pausing all agents and
downloading the whole workspace are free.

## Which files are enterprise

Licensing is **per file**, not per directory (Go needs the code in the same package as the server). A file is
enterprise if it is named `ee_*.go` and starts with the header `Provost Enterprise Licence: this file is NOT
covered by the AGPL`. `./ee/check-headers.sh` enforces both rules. Today:

| Feature | Files (under `backend/internal/`) |
|---|---|
| Custom roles | `api/ee_roles.go`, `api/ee_roles_test.go` |
| SCIM | `api/ee_scim.go`, `api/ee_scim_test.go` |
| More than one sign-in provider | `api/ee_ssolimit.go` |
| Audit export and streaming | `api/ee_auditexport.go`, `api/ee_auditstream.go` |
| Agent governance | `api/ee_agentpolicy.go`, `api/ee_agentactions.go`, `api/ee_agentactivity.go`, `api/ee_agenttraces.go`, `api/ee_agents_test.go` |
| Branding | `api/ee_branding.go` |
| Scheduled export | `api/ee_dataexport.go` |
| Asset sync | `api/ee_assetsync.go` |
| Shared by the last four and by streaming | `api/ee_workers.go`, `api/ee_workers_internal_test.go`, `api/ee_data_test.go` |

Everything else, including the licence check itself (`internal/licence`), is AGPL. SAML itself is free
(AGPL); only the limit on the number of providers is enterprise. The limit's call site in `api/sso.go` is AGPL, so
that lock is the easiest to remove; it relies on the licence terms and the hosted plan more than on code. Still to
split: the roles screen inside `frontend/src/pages/AdminAccess.tsx` (shared with free screens).

Issuing a licence (vendor side):

    go run ./backend/cmd/provost-licence keygen
    go run ./backend/cmd/provost-licence issue -key <private> -customer "Acme" -features multi_sso,scim -days 365

Official builds embed the public key:

    go build -ldflags "-X github.com/vizentro-labs/provost/internal/licence.VendorKey=<public>" ./backend/cmd/provost

Operators install the licence string in the console (Admin › Settings › Licence), or with `PROVOST_LICENCE` or
`PROVOST_LICENCE_FILE`, which take precedence.
A plain source build has no vendor key and runs every feature unrestricted.

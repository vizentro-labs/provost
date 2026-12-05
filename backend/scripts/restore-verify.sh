#!/usr/bin/env bash
# Restore drill: restores a dump into a throwaway database, checks that it is
# consistent, and drops it. Run it on a schedule: a backup you have never
# restored is a hope, not a backup.
#   ADMIN_DATABASE_URL=postgres://.../postgres scripts/restore-verify.sh backups/provost-....dump
set -euo pipefail
dump="${1:?usage: restore-verify.sh <dump file>}"
: "${ADMIN_DATABASE_URL:?set ADMIN_DATABASE_URL to a superuser/createdb connection (database postgres)}"
[ -f "$dump.sha256" ] && (cd "$(dirname "$dump")" && sha256sum -c "$(basename "$dump").sha256")
name="provost_restore_check_$$"
admin() { psql "$ADMIN_DATABASE_URL" -v ON_ERROR_STOP=1 -qAt "$@"; }
trap 'admin -c "DROP DATABASE IF EXISTS $name WITH (FORCE)" >/dev/null' EXIT
admin -c "CREATE DATABASE $name"
target="$(echo "$ADMIN_DATABASE_URL" | sed -E "s#/[^/?]+(\?|$)#/$name\1#")"
pg_restore --no-owner --exit-on-error --dbname="$target" "$dump"
q() { psql "$target" -v ON_ERROR_STOP=1 -qAt -c "$1"; }
migrations=$(q "SELECT count(*) FROM schema_migrations")
workspaces=$(q "SELECT count(*) FROM workspaces")
tickets=$(q "SELECT count(*) FROM tickets")
audit=$(q "SELECT count(*) FROM audit_log")
orphans=$(q "SELECT count(*) FROM tickets t WHERE NOT EXISTS (SELECT 1 FROM users u WHERE u.workspace_id=t.workspace_id AND u.id=t.requester_id)")
echo "restored OK: migrations=$migrations workspaces=$workspaces tickets=$tickets audit_rows=$audit"
if [ "$orphans" != "0" ]; then echo "FAIL: $orphans tickets without a requester" >&2; exit 1; fi
if [ "$migrations" = "0" ]; then echo "FAIL: no migrations recorded" >&2; exit 1; fi

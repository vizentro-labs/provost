#!/usr/bin/env bash
# Logical backup of the Provost database in pg_dump custom format.
#   PROVOST_DATABASE_URL=postgres://... scripts/backup.sh [output-dir]
# Keeps a sha256 next to the dump. Pair with WAL archiving for point-in-time
# recovery (docs/OPERATIONS.md); this script alone gives you "as of the dump".
set -euo pipefail
: "${PROVOST_DATABASE_URL:?set PROVOST_DATABASE_URL}"
dir="${1:-./backups}"
mkdir -p "$dir"
out="$dir/provost-$(date -u +%Y%m%dT%H%M%SZ).dump"
pg_dump --format=custom --no-owner --dbname="$PROVOST_DATABASE_URL" --file="$out"
sha256sum "$out" > "$out.sha256"
echo "$out"

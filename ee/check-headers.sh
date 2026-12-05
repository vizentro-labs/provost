#!/usr/bin/env bash
# Fails if any enterprise file (name starting "ee_" under backend/) lacks the licence header,
# or if a file carries the header but is not named ee_*. Run from the repo root (and in CI).
set -u
bad=0
while IFS= read -r f; do
  head -3 "$f" | grep -q "Provost Enterprise Licence" || { echo "missing header: $f"; bad=1; }
done < <(find backend -name 'ee_*.go' -type f)
while IFS= read -r f; do
  case "$(basename "$f")" in ee_*) ;; *) echo "header but not named ee_*: $f"; bad=1;; esac
done < <(grep -rl --include='*.go' "Provost Enterprise Licence: this file" backend)
exit $bad

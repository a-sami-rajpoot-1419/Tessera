#!/usr/bin/env bash
# Checks the live site and, through it, the relayers: the pages answer, both chains are
# indexed up to date, a relayer is online and the light client is not frozen.
#   scripts/deploy/check-live.sh https://<host>
# .github/workflows/live.yml runs it every hour; GitHub emails when it fails.
set -euo pipefail
cd "$(dirname "$0")/../.."
URL=${1:?usage: check-live.sh <url>}
MAX_AGE=${MAX_AGE:-1800} # seconds since the index last moved; Sepolia's moves every 7 minutes or so
FAILED=0
scripts/deploy/check-site.sh "$URL" || FAILED=1
OVERVIEW=$(curl -sS -m 30 --retry 3 --retry-all-errors --fail "$URL/api/v1/network/overview") || { echo "FAIL  no network overview" >&2; exit 1; }
expect() { # what jq-condition
  if jq -e --argjson max "$MAX_AGE" "$2" >/dev/null <<<"$OVERVIEW"; then echo "ok    $1"; else echo "FAIL  $1" >&2; FAILED=1; fi
}
fresh() { echo ".index.$1.updatedAt != null and (now - (.index.$1.updatedAt | sub(\"\\\\.[0-9]+\"; \"\") | fromdate)) < \$max"; }
expect "Sepolia is indexed" "$(fresh sepolia)"
expect "the Cosmos chain is indexed" "$(fresh neutron)"
expect "a relayer is online" '.relayers.online >= 1'
expect "the light client is not frozen" '.params.lightClient.frozen == false'
exit "$FAILED"

#!/usr/bin/env bash
# Checks a running website: its dependencies answer and its main pages render.
#   scripts/deploy/check-site.sh https://<host>
# VERCEL_AUTOMATION_BYPASS_SECRET opens a deployment that Vercel keeps private.
set -euo pipefail
URL=${1:?usage: check-site.sh <url>}
HEADERS=$(mktemp) BODY=$(mktemp)
trap 'rm -f "$HEADERS" "$BODY"' EXIT
# In a file, so the secret is not in the process list.
if [ -n "${VERCEL_AUTOMATION_BYPASS_SECRET:-}" ]; then
  echo "x-vercel-protection-bypass: $VERCEL_AUTOMATION_BYPASS_SECRET" >"$HEADERS"
fi

check() { # path text-it-must-contain
  local code=
  for try in 1 2 3 4 5 6; do
    code=$(curl -sS -m 30 -H "@$HEADERS" -o "$BODY" -w '%{http_code}' "$URL$1" || true)
    if [ "$code" = 200 ] && grep -qF -- "$2" "$BODY"; then
      echo "ok    $1"
      return 0
    fi
    [ "$try" = 6 ] || sleep "${RETRY_DELAY:-5}"
  done
  echo "FAIL  $1: HTTP $code, expected 200 with: $2" >&2
  # The health answer names the dependency that is down, and nothing else.
  if [ "$1" = /api/v1/health ]; then head -c 300 "$BODY" >&2; echo >&2; fi
  return 1
}
FAILED=0
check /api/v1/health '"ok":true' || FAILED=1
check / 'Tessera' || FAILED=1
check /network 'Tessera network' || FAILED=1
check /tusdc 'tUSDC' || FAILED=1
check /docs/architecture 'Architecture' || FAILED=1
check /api/v1/network/overview '"' || FAILED=1
check /api/v1/tusdc/overview '"' || FAILED=1
check /robots.txt 'Sitemap: ' || FAILED=1
exit "$FAILED"

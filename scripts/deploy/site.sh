#!/usr/bin/env bash
# Builds the website, deploys it to Vercel without giving it the public address, tests that
# deployment, and only then makes it live. A failure at any step leaves the live site as it is.
#
#   VERCEL_TOKEN VERCEL_ORG_ID VERCEL_PROJECT_ID VERCEL_AUTOMATION_BYPASS_SECRET SITE_URL
set -euo pipefail
cd "$(dirname "$0")/../.."
: "${VERCEL_TOKEN:?}" "${VERCEL_ORG_ID:?}" "${VERCEL_PROJECT_ID:?}" "${VERCEL_AUTOMATION_BYPASS_SECRET:?}" "${SITE_URL:?}"
VERCEL=${VERCEL:-$PWD/scripts/deploy/vercel/node_modules/.bin/vercel} # npm ci --prefix scripts/deploy/vercel

"$VERCEL" pull --yes --environment=production >/dev/null
"$VERCEL" build --prod
URL=$("$VERCEL" deploy --prebuilt --prod --skip-domain --archive=tgz)
echo "staged: $URL"
scripts/deploy/check-site.sh "$URL"
"$VERCEL" promote "$URL" --yes
scripts/deploy/check-site.sh "$SITE_URL"
echo "live: $SITE_URL"

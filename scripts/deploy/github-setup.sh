#!/usr/bin/env bash
# Gives GitHub what the deployment jobs need, from the files site-setup.py and
# server-setup.sh wrote to .secrets/deploy/. Values go in on standard input, never as
# arguments. Safe to repeat.
#
#   scripts/deploy/github-setup.sh site|relayers     store the settings, deployment stays off
#   scripts/deploy/github-setup.sh on|off site|relayers     the switch
set -euo pipefail
cd "$(dirname "$0")/../.."
D=.secrets/deploy
REPO=$(gh repo view --json nameWithOwner --jq .nameWithOwner)
usage() { sed -n '6,7s/^# *//p' "$0" >&2; exit 2; }

environment() { # deployable from main alone
  gh api -X PUT "repos/$REPO/environments/$1" --silent --input - \
    <<<'{"deployment_branch_policy":{"protected_branches":false,"custom_branch_policies":true}}'
  gh api "repos/$REPO/environments/$1/deployment-branch-policies" --jq '.branch_policies[].name' | grep -qx main ||
    gh api -X POST "repos/$REPO/environments/$1/deployment-branch-policies" -f name=main --silent
}
secret() { [ -s "$3" ] || { echo "$3 is missing" >&2; exit 1; }; gh secret set "$2" --repo "$REPO" --env "$1" <"$3"; }
variable() { [ -s "$3" ] || { echo "$3 is missing" >&2; exit 1; }; gh variable set "$2" --repo "$REPO" --env "$1" <"$3"; }

case ${1:-} in
  site)
    environment site
    secret site VERCEL_TOKEN "$D/vercel-token"
    secret site VERCEL_AUTOMATION_BYPASS_SECRET "$D/vercel-bypass"
    variable site VERCEL_ORG_ID "$D/vercel-org"
    variable site VERCEL_PROJECT_ID "$D/vercel-project"
    variable site SITE_URL "$D/site-url"
    ;;
  relayers)
    environment relayers
    secret relayers DEPLOY_KEY "$D/relayers_ed25519"
    secret relayers DEPLOY_HOST "$D/host"
    secret relayers DEPLOY_KNOWN_HOSTS "$D/known_hosts"
    ;;
  on | off)
    case ${2:-} in site) V=DEPLOY_SITE ;; relayers) V=DEPLOY_RELAYERS ;; *) usage ;; esac
    # The hourly check of the live site (.github/workflows/live.yml) follows the website's switch.
    if [ "$2" = site ]; then
      if [ "$1" = on ]; then
        [ -s "$D/site-url" ] || { echo "$D/site-url is missing" >&2; exit 1; }
        gh variable set LIVE_URL --repo "$REPO" <"$D/site-url"
      else
        gh variable delete LIVE_URL --repo "$REPO" 2>/dev/null || true
      fi
    fi
    if [ "$1" = on ]; then gh variable set "$V" --repo "$REPO" --body true; else gh variable set "$V" --repo "$REPO" --body false; fi
    ;;
  *) usage ;;
esac

#!/usr/bin/env bash
# Uploads the relayers' committed source to Railway, which builds and runs it, one service at
# a time. A version that cannot start leaves the old one running and stops the roll-out. The
# new version waits for the old one to release its accounts (relayer/internal/store/claim.go),
# so no key is ever used by two processes.
#
#   RAILWAY_TOKEN=<project token> scripts/deploy/relayers.sh
#   scripts/deploy/relayers.sh context <service> <empty dir>    only write what is uploaded
set -euo pipefail
cd "$(dirname "$0")/../.."
SHA=$(git rev-parse HEAD)
CLI_VERSION=5.91.2
CLI_SHA256=eac856867cad046f08f02bf6e5ae009cd483fd0fd36a68033d0ec05de97403d9 # x86_64 Linux
WAIT=${WAIT:-900} POLL=${POLL:-10} # seconds
# The operator that only watches goes first, so one of the two always watches.
SERVICES=(operator-b operator-a adversary)

# The source of one service: relayer/ at the commit, the deployment's addresses, and what the
# service runs. git archive takes committed files only, so no settings file can be uploaded.
context() { # service dir
  local from cmd
  case $1 in
    operator-a) from=relayer cmd='"run", "--roles", "indexer,header-relay,watcher,executor,eth-updater"' ;;
    operator-b) from=relayer cmd='"run", "--roles", "watcher,executor"' ;;
    adversary) from=adversary cmd='"-serve"' ;;
    *) echo "no such service: $1" >&2; return 2 ;;
  esac
  git archive "$SHA:relayer" | tar -x -C "$2"
  git archive "$SHA" deployments/testnet.json | tar -x -C "$2"
  sed -i "s/^ARG VERSION=.*/ARG VERSION=2.0.0-${SHA:0:12}/" "$2/Dockerfile"
  printf '\nFROM %s\nCOPY deployments/testnet.json /etc/tessera/deployments/testnet.json\nENV TESSERA_OPERATOR=%s\nCMD [%s]\n' \
    "$from" "$1" "$cmd" >>"$2/Dockerfile"
}
if [ "${1:-}" = context ]; then context "${2:?service}" "${3:?dir}"; exit; fi

: "${RAILWAY_TOKEN:?}"
export RAILWAY_NO_TELEMETRY=1
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
if [ -z "${RAILWAY_CLI:-}" ]; then
  curl -fsSL --retry 3 -o "$WORK/cli.tgz" \
    "https://github.com/railwayapp/cli/releases/download/v$CLI_VERSION/railway-v$CLI_VERSION-x86_64-unknown-linux-musl.tar.gz"
  echo "$CLI_SHA256  $WORK/cli.tgz" | sha256sum --check --quiet
  tar -xzf "$WORK/cli.tgz" -C "$WORK" railway
  RAILWAY_CLI=$WORK/railway
fi

status() { # service deployment
  "$RAILWAY_CLI" deployment list --service "$1" --limit 10 --json | jq -r --arg id "$2" '.[] | select(.id == $id) | .status'
}
fail() { # service deployment reason
  echo "::error::$1: $3" >&2
  "$RAILWAY_CLI" logs --service "$1" --build --lines 30 "$2" >&2 || true
  "$RAILWAY_CLI" logs --service "$1" --deployment --lines 30 "$2" >&2 || true
  exit 1
}
roll() { # service
  local id state=none end=$((SECONDS + WAIT)) started
  # What the program logs once it holds its accounts and works.
  if [ "$1" = adversary ]; then started='waiting for attack requests'; else started='relayer started'; fi
  mkdir "$WORK/$1"
  context "$1" "$WORK/$1"
  id=$(cd "$WORK/$1" && "$RAILWAY_CLI" up --service "$1" --detach --json --message "${SHA:0:12}" | jq -rs '[.[].deploymentId // empty][0] // empty')
  [ -n "$id" ] || { echo "::error::$1: the upload returned no deployment" >&2; exit 1; }
  echo "$1: deployment $id"
  while [ "$state" != SUCCESS ]; do
    [ "$SECONDS" -lt "$end" ] || fail "$1" "$id" "still $state after $WAIT s"
    sleep "$POLL"
    state=$(status "$1" "$id") || state=unknown # one failed question is not a failed deployment
    case $state in FAILED | CRASHED | REMOVED | SKIPPED) fail "$1" "$id" "$state" ;; esac
  done
  until "$RAILWAY_CLI" logs --service "$1" --deployment --lines 200 "$id" 2>/dev/null | grep -qF "$started"; do
    [ "$SECONDS" -lt "$end" ] || fail "$1" "$id" "runs, but did not start working within $WAIT s"
    sleep "$POLL"
  done
  echo "$1: working"
}
for s in "${SERVICES[@]}"; do roll "$s"; done
echo "deployed ${SHA:0:12}"

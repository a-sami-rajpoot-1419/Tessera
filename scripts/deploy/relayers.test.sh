#!/usr/bin/env bash
# Tests relayers.sh with a stand-in for Railway's command-line tool. Contacts nobody.
set -euo pipefail
cd "$(dirname "$0")/../.."
D=$(mktemp -d)
trap 'rm -rf "$D"' EXIT
export D RAILWAY_TOKEN=test RAILWAY_CLI=$D/railway POLL=0 WAIT=3
cat >"$D/railway" <<'CLI'
#!/usr/bin/env bash
s=$(sed -E 's/.*--service ([a-z-]+).*/\1/' <<<"$*")
case $1 in
  up) echo "$s" >>"$D/order"; tail -4 Dockerfile >"$D/$s.tail"; find . -type f | sort >"$D/$s.files"; echo "{\"deploymentId\":\"id-$s\"}" ;;
  deployment) st=SUCCESS; if [ "$s" = "${BREAK:-}" ]; then st=$HOW; fi; echo "[{\"id\":\"other\",\"status\":\"SUCCESS\"},{\"id\":\"id-$s\",\"status\":\"$st\"}]" ;;
  logs) if [ "$s" != "${SILENT:-}" ]; then echo 'relayer started; waiting for attack requests'; fi ;;
esac
CLI
chmod +x "$D/railway"
check() { if [ "$2" != "$3" ]; then echo "FAIL $1: got '$2', want '$3'" >&2; exit 1; fi; echo "ok $1"; }
run() { rm -f "$D/order"; if env "$@" scripts/deploy/relayers.sh >"$D/out" 2>&1; then echo passed; else echo failed; fi; }
order() { paste -sd' ' "$D/order"; }

check "a good version rolls out" "$(run A=1)" passed
check "the watcher goes first" "$(order)" "operator-b operator-a adversary"
check "the attack code goes to its own service" "$(grep -h '^FROM' "$D"/{operator-a,operator-b,adversary}.tail | paste -sd' ')" "FROM relayer FROM relayer FROM adversary"
check "the addresses are uploaded" "$(grep -c '^./deployments/' "$D/operator-a.files")" 1
check "no settings file is uploaded" "$(grep -cE '\.env$|\.secrets' "$D/operator-a.files" || true)" 0
check "a failed version fails the run" "$(run BREAK=operator-b HOW=FAILED)" failed
check "and leaves the other operator alone" "$(order)" operator-b
check "a deployment that never ends fails" "$(run BREAK=operator-b HOW=BUILDING)" failed
check "a relayer that never starts working fails" "$(run SILENT=operator-b)" failed
check "and stops there" "$(order)" operator-b

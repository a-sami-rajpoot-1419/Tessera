#!/usr/bin/env bash
# Tests deploy/server/deploy with the real Compose file and Docker, a registry on this
# machine and stand-in images: one that becomes ready, one that never does. Needs no keys and
# touches no other Compose project.
set -euo pipefail
cd "$(dirname "$0")/../.."
D=$(mktemp -d)
export TESSERA_ROOT=$D/server READY_WAIT=10 COMPOSE_PROJECT_NAME=tessera-deploy-test-$$
REGISTRY=$COMPOSE_PROJECT_NAME-registry
cleanup() {
  (cd "$TESSERA_ROOT/deploy/relayers" && docker compose down -t 1 >/dev/null 2>&1) || true
  docker rm -f "$REGISTRY" >/dev/null 2>&1 || true
  docker images -q --filter "label=tessera.test=$$" | sort -u | xargs -r docker rmi -f >/dev/null 2>&1 || true
  rm -rf "$D"
}
trap cleanup EXIT
fail() { echo "FAIL $*" >&2; exit 1; }

docker run -d --name "$REGISTRY" -p 127.0.0.1::5000 registry:3 >/dev/null
REPO=$(docker port "$REGISTRY" 5000 | head -1)/tessera-relayer
for _ in $(seq 30); do curl -sf "http://${REPO%/*}/v2/" >/dev/null && break; sleep 0.5; done

mkdir -p "$TESSERA_ROOT/deploy/relayers" "$TESSERA_ROOT/deployments"
cp deployments/testnet.json "$TESSERA_ROOT/deployments/"
# The same file with free ports, so it can run beside real operators.
sed -E 's/"127\.0\.0\.1:93[0-9]+:9090"/"127.0.0.1::9090"/' deploy/relayers/compose.yml >"$TESSERA_ROOT/deploy/relayers/compose.yml"
touch "$TESSERA_ROOT"/deploy/relayers/{network,testnet-operator-a,testnet-operator-b}.env
echo "$REPO" >"$TESSERA_ROOT/image-repo"
SETTINGS=$(cat "$TESSERA_ROOT/deploy/relayers/compose.yml" "$TESSERA_ROOT/deployments/testnet.json" | sha256sum | cut -d' ' -f1)

image() { # name files... -> digest
  local tag=$REPO:$1; shift
  { echo 'FROM busybox:1.37'; echo "RUN mkdir /www && cd /www && touch $*"; echo 'STOPSIGNAL SIGKILL'
    echo 'ENTRYPOINT ["sh","-c","exec httpd -f -p 9090 -h /www"]'; } |
    docker build -q --label "tessera.test=$$" -t "$tag" - >/dev/null
  docker push -q "$tag" >/dev/null
  docker inspect --format '{{index .RepoDigests 0}}' "$tag" | cut -d@ -f2
}
V1=$(image v1 healthz readyz) V2=$(image v2 healthz readyz two) BAD=$(image bad healthz)

deploy() { SSH_ORIGINAL_COMMAND="$1" deploy/server/deploy </dev/null >"$D/log" 2>&1; }
running() { # digest: both operators run it
  local s
  for s in operator-a operator-b; do
    [ "$(cd "$TESSERA_ROOT/deploy/relayers" && docker inspect --format '{{.Config.Image}} {{.State.Running}}' "$(docker compose ps -q "$s")")" = "$REPO@$1 true" ] ||
      { cat "$D/log" >&2; fail "$s does not run $1"; }
  done
}

deploy "deploy $V1 $SETTINGS" || { cat "$D/log" >&2; fail "first deployment"; }
running "$V1"; echo "ok first deployment"
deploy "deploy $V2 $SETTINGS" || { cat "$D/log" >&2; fail "update"; }
running "$V2"; echo "ok update"
[ "$(grep -n 'ready$' "$D/log" | cut -d: -f2 | paste -sd,)" = "operator-b ready,operator-a ready" ] || fail "order of the operators"
echo "ok one operator at a time, watcher first"
if deploy "deploy $BAD $SETTINGS"; then fail "a version that never becomes ready was accepted"; fi
grep -q 'previous version is running again' "$D/log" || fail "no rollback message"
running "$V2"; echo "ok failed update returns to the previous version and reports failure"

for bad in "" "sh" "deploy $V1" "deploy $V1 $SETTINGS; id" "deploy latest $SETTINGS" "deploy ../../x@$V1 $SETTINGS" "deploy $V1 \$(id)"; do
  if deploy "$bad"; then fail "accepted: $bad"; fi
done
echo "ok anything but a digest and a hash is refused"
if deploy "deploy $V1 $(printf '%064d' 0)"; then fail "accepted other settings"; fi
grep -q 'server-setup.sh' "$D/log" || fail "no hint about changed settings"
running "$V2"; echo "ok changed settings are refused"

#!/usr/bin/env bash
# Tests changes.sh against a scratch repository.
set -euo pipefail
SCRIPT=$(cd "$(dirname "$0")" && pwd)/changes.sh
D=$(mktemp -d)
trap 'rm -rf "$D"' EXIT
cd "$D"
git init -q
git config core.hooksPath /dev/null # this scratch repository only
git config user.name test && git config user.email test@example.invalid
git commit -q --allow-empty -m base

expect() { # description wanted-true-keys env... -- files...
  local what=$1 want=$2 env=() base got; shift 2
  while [ "$1" != -- ]; do env+=("$1"); shift; done; shift
  base=$(git rev-parse HEAD)
  for f in "$@"; do mkdir -p "$(dirname "$f")"; echo "$RANDOM$RANDOM" >>"$f"; done
  git add -A && git commit -q --allow-empty -m change
  got=$(env BASE="$base" HEAD=HEAD "${env[@]}" "$SCRIPT" | sed -n 's/=true$//p' | paste -sd' ')
  [ "$got" = "$want" ] || { echo "FAIL $what: got '$got', want '$want'" >&2; exit 1; }
  echo "ok $what"
}
expect "website change ships only the website" "frontend ship_site" PUSH=true -- frontend/app/page.tsx
expect "relayer change ships only the relayers" "go ship_relayers" PUSH=true -- relayer/internal/roles/watcher.go
expect "tests alone ship nothing" "go frontend" PUSH=true -- relayer/a_test.go frontend/lib/a.test.ts
expect "a pull request ships nothing" "go frontend" PUSH=false -- relayer/a.go frontend/a.ts
expect "a contract ships nothing" "evm go frontend" PUSH=true -- contracts-evm/src/Vault.sol
expect "a contract test needs no website" "evm go" PUSH=true -- contracts-evm/test/Vault.t.sol
expect "relayer settings are compared with the website" "go frontend ship_relayers" PUSH=true -- relayer/internal/config/config.go
expect "documents run no component" "" PUSH=true -- docs/overview.md README.md
expect "a new deployment ships the relayers" "go frontend ship_relayers" PUSH=true -- deployments/testnet.json
expect "a pipeline change tests everything, ships nothing" "evm cosmwasm go frontend deploy_files" PUSH=true -- .github/workflows/ci.yml
expect "weekly run tests everything, ships nothing" "evm cosmwasm go frontend deploy_files" ALL=true --
expect "by hand, website" "evm cosmwasm go frontend deploy_files ship_site" ALL=true DEPLOY=site --
expect "by hand, both" "evm cosmwasm go frontend deploy_files ship_site ship_relayers" ALL=true DEPLOY=both --
expect "unknown base tests everything, ships nothing" "evm cosmwasm go frontend deploy_files" BASE=0000000000000000000000000000000000000000 PUSH=true -- frontend/b.ts

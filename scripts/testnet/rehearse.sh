#!/usr/bin/env bash
# Rehearses the testnet deployment without spending anything: the same command
# (relayer/cmd/tessera-deploy), against a local fork of the real Sepolia, the real Sepolia
# beacon chain, and the local Neutron devnet (make devnet-up). It runs the deployment,
# checks that a second run changes nothing, and prints the gas each chain used.
#
# Needs: anvil, cast, jq, go; contracts-cosmwasm/artifacts/*.wasm (make wasm). The contract
# sources must be committed, as for a real deployment.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
FORK_URL=${SEPOLIA_RPC_URL:-https://ethereum-sepolia-rpc.publicnode.com}
export SEPOLIA_BEACON_URL=${SEPOLIA_BEACON_URL:-https://ethereum-sepolia-beacon-api.publicnode.com}
PORT=${REHEARSAL_PORT:-18545}
RECORD="$ROOT/deployments/records/rehearsal.json"
rm -f "$RECORD" "$ROOT/deployments/rehearsal.json"

LOG=$(mktemp)
anvil --fork-url "$FORK_URL" --port "$PORT" --hardfork osaka --silent >"$LOG" 2>&1 &
ANVIL=$!
trap 'kill $ANVIL 2>/dev/null || true; rm -f "$LOG"' EXIT
export SEPOLIA_RPC_URL=http://127.0.0.1:$PORT
for _ in $(seq 30); do cast chain-id --rpc-url "$SEPOLIA_RPC_URL" >/dev/null 2>&1 && break; sleep 1; done

# A throwaway Sepolia key, and the devnet's own deployer account.
SEPOLIA_DEPLOYER_PRIVATE_KEY=0x$(openssl rand -hex 32)
NEUTRON_DEPLOYER_MNEMONIC=$(jq -r .mnemonic "$ROOT/devnet/neutron/.data/node0/deployer.key.json")
export SEPOLIA_DEPLOYER_PRIVATE_KEY NEUTRON_DEPLOYER_MNEMONIC
export NEUTRON_RPC_URL=${NEUTRON_RPC_URL:-http://127.0.0.1:26657}
cast rpc anvil_setBalance "$(cast wallet address "$SEPOLIA_DEPLOYER_PRIVATE_KEY")" 0xde0b6b3a7640000 \
  --rpc-url "$SEPOLIA_RPC_URL" >/dev/null

cd "$ROOT/relayer"
BIN=$(mktemp -d)/tessera-deploy
go build -o "$BIN" ./cmd/tessera-deploy
"$BIN" -root "$ROOT" rehearsal
before=$(sha256sum "$RECORD")
"$BIN" -root "$ROOT" rehearsal
"$BIN" -root "$ROOT" -check rehearsal
[ "$before" = "$(sha256sum "$RECORD")" ] || { echo "a second run changed the record" >&2; exit 1; }
rm -r "$(dirname "$BIN")"

jq -r '.transactions[] | "\(.chain)\t\(.gas_used)\t\(.name)"' "$RECORD"
jq -r '.transactions | group_by(.chain)[] | "total \(.[0].chain)\t\(map(.gas_used) | add)"' "$RECORD"

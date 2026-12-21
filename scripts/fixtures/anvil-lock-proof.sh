#!/usr/bin/env bash
# Records a real Sepolia -> Neutron proof fixture on a local anvil chain:
# deploys TUSDC, TesseraOutbox and BridgeVault, locks tUSDC, and saves
# eth_getProof for the commitment slot together with the message.
#
# The destination app is the bridge-mint address produced by the CosmWasm
# multi-test setup (contracts/bridge-mint/tests/common.rs); the test
# print_bridge_mint_address prints it. Uses anvil's unlocked dev accounts, so
# no private key appears anywhere.
#
# Usage: scripts/fixtures/anvil-lock-proof.sh OUT_FILE
set -euo pipefail

OUT=$(realpath -m "${1:?usage: $0 OUT_FILE}")
PORT=${ANVIL_PORT:-8547}
RPC="http://127.0.0.1:${PORT}"
BRIDGE_MINT=0x1399a4e782b935d2bb36b97586d3df8747b07dc66902d807eed0ae99e00ed256
RECIPIENT=0x$(printf 'neutron-user' | sha256sum | cut -c1-40)   # 20-byte Neutron account
ROOT=$(cd "$(dirname "$0")/../.." && pwd)

anvil --port "$PORT" --silent &
ANVIL_PID=$!
trap 'kill "$ANVIL_PID" 2>/dev/null || true' EXIT
for _ in $(seq 50); do cast chain-id --rpc-url "$RPC" >/dev/null 2>&1 && break; sleep 0.2; done

FROM=$(cast rpc --rpc-url "$RPC" eth_accounts | jq -r '.[0]')
SEPOLIA_DOMAIN=$(cast keccak "eip155:31337")
NEUTRON_DOMAIN=$(cast keccak "cosmos:tessera-local-1")
tx() { cast send --rpc-url "$RPC" --unlocked --from "$FROM" --json "$@" >/dev/null; }
create() {
  (cd "$ROOT/contracts-evm" && forge create --rpc-url "$RPC" --unlocked --from "$FROM" --broadcast --json "$@") \
    | jq -r .deployedTo
}

TUSDC=$(create src/TUSDC.sol:TUSDC)
OUTBOX=$(create src/TesseraOutbox.sol:TesseraOutbox --constructor-args "$SEPOLIA_DOMAIN" "$FROM")
# The vault's inbox is irrelevant for locking; the deployer stands in for it.
VAULT=$(create src/BridgeVault.sol:BridgeVault --constructor-args "$TUSDC" "$OUTBOX" "$FROM" \
  "$NEUTRON_DOMAIN" "$FROM" "$FROM" 100000000000000000000000)
tx "$OUTBOX" "setApp(address,bool)" "$VAULT" true
tx "$VAULT" "setRemoteApp(bytes32)" "$BRIDGE_MINT"
tx "$TUSDC" "claim()"
tx "$TUSDC" "approve(address,uint256)" "$VAULT" 1000000000000000000000
AMOUNT=250000000000000000000
FEE=2500000000000000000
RCPT32=0x${RECIPIENT#0x}000000000000000000000000
tx "$VAULT" "lock(uint256,uint256,uint8,bytes32)" "$AMOUNT" "$FEE" 20 "$RCPT32"

PAYLOAD=$(cast abi-encode "f(uint8,bytes32,uint256,uint256)" 20 "$RCPT32" "$AMOUNT" "$FEE")
VAULT32=0x000000000000000000000000${VAULT#0x}
ID=$(cast keccak "$(cast abi-encode "f(uint8,bytes32,bytes32,uint64,bytes32,bytes32,bytes32)" \
  1 "$SEPOLIA_DOMAIN" "$VAULT32" 0 "$NEUTRON_DOMAIN" "$BRIDGE_MINT" "$(cast keccak "$PAYLOAD")")")
[ "$(cast call --rpc-url "$RPC" "$OUTBOX" "commitments(bytes32)(uint256)" "$ID")" = 1 ] \
  || { echo "commitment not found for $ID" >&2; exit 1; }
SLOT=$(cast keccak "$(cast abi-encode "f(bytes32,bytes32)" "$ID" \
  0x4b64ee5fb91616de713c69291232571dc49e68e781e8e6926d50f69c030d5300)")

EXTRA=$(jq -nc --arg id "$ID" --arg sd "$SEPOLIA_DOMAIN" --arg sa "$VAULT32" --arg dd "$NEUTRON_DOMAIN" \
  --arg da "$BRIDGE_MINT" --arg p "$PAYLOAD" --arg r "$RECIPIENT" \
  '{id:$id, recipient:$r, message:{version:1, src_domain:$sd, src_app:$sa, nonce:"0", dst_domain:$dd, dst_app:$da, payload:$p}}')
(cd "$ROOT/tools" && go run ./fixturegen ethproof -rpc "$RPC" -address "$OUTBOX" -slot "$SLOT" -extra "$EXTRA" -out "$OUT")

#!/usr/bin/env bash
# Neutron devnet end-to-end check and Neutron -> Sepolia proof fixture.
#
# On the local devnet (make devnet-up) this:
#   1. stores and instantiates the optimized outbox and bridge-mint;
#   2. mints the real Token Factory denom through bridge-mint's OnMessage,
#      with the devnet `user1` key standing in for the inbox (devnet only:
#      the inbox's own proof path is covered by the multi-test suite);
#   3. burns it through bridge-mint, which sends a message via the outbox;
#   4. checks balances, wrapped supply and the outbox commitment;
#   5. records the ICS23 proof of the commitment with fixturegen;
#   6. records light-client submissions of the header that commits to it.
#
# The destination app is the BridgeVault address the Solidity e2e test deploys
# (contracts-evm/test/e2e/NeutronToSepolia.t.sol); the test checks it matches.
#
# Usage: scripts/fixtures/neutron-burn-proof.sh OUT_FILE
# Needs: contracts-cosmwasm/artifacts/*.wasm built by the pinned optimizer.
set -euo pipefail

OUT=$(realpath -m "${1:?usage: $0 OUT_FILE}")
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
NODE=${NEUTRON_CONTAINER:-neutron-node0-1}
RPC=${NEUTRON_RPC:-http://127.0.0.1:26657}
CHAIN_ID=tessera-local-1
SEPOLIA_DOMAIN=$(cast keccak "eip155:31337")
NEUTRON_DOMAIN=$(cast keccak "cosmos:${CHAIN_ID}")
VAULT=0xc7183455a4C133Ae270771860664b6B7ec320bB1 # see NeutronToSepolia.t.sol
VAULT32=0x000000000000000000000000$(echo "${VAULT#0x}" | tr 'A-F' 'a-f')
EVM_RECIPIENT=0x$(printf 'sepolia-user' | sha256sum | cut -c1-40)

nd() { docker exec "$NODE" neutrond "$@"; }
KR=(--home /devnet/node0 --keyring-backend test)
TXF=(--chain-id "$CHAIN_ID" --gas auto --gas-adjustment 1.4 --gas-prices 0.0055untrn -y -o json)
addr() { nd keys show "$1" -a "${KR[@]}"; }

# Broadcast, wait for inclusion, fail on a non-zero code, print the tx JSON.
tx() {
  local hash res=
  hash=$(nd tx "$@" "${KR[@]}" "${TXF[@]}" 2>/dev/null | jq -r .txhash)
  if [ -z "$hash" ] || [ "$hash" = null ]; then echo "tx $* was not accepted" >&2; exit 1; fi
  for _ in $(seq 30); do
    res=$(nd q tx "$hash" -o json 2>/dev/null) && break
    sleep 1
  done
  [ -n "${res:-}" ] || { echo "tx $hash not included within 30s" >&2; exit 1; }
  if [ "$(jq -r .code <<<"$res")" != 0 ]; then
    echo "tx $* failed: $(jq -r .raw_log <<<"$res")" >&2
    exit 1
  fi
  echo "$res"
}
event_attr() { jq -r --arg t "$2" --arg k "$3" \
  '[.events[] | select(.type == $t) | .attributes[] | select(.key == $k) | .value][0]' <<<"$1"; }
store() {
  docker cp "$ROOT/contracts-cosmwasm/artifacts/$1.wasm" "$NODE:/tmp/$1.wasm"
  event_attr "$(tx wasm store "/tmp/$1.wasm" --from deployer)" store_code code_id
}
instantiate() {
  event_attr "$(tx wasm instantiate "$1" "$2" --label "$3" --no-admin --from deployer)" instantiate _contract_address
}
query() { nd q wasm contract-state smart "$1" "$2" -o json | jq -c .data; }

DEPLOYER=$(addr deployer)
USER=$(addr user1)

OUTBOX_CODE=$(store outbox)
MINT_CODE=$(store bridge_mint)
OUTBOX=$(instantiate "$OUTBOX_CODE" \
  "$(jq -nc --arg d "${NEUTRON_DOMAIN#0x}" --arg o "$DEPLOYER" '{local_domain:$d, owner:$o}')" tessera-outbox)
MINT=$(instantiate "$MINT_CODE" "$(jq -nc --arg ob "$OUTBOX" --arg ib "$USER" --arg rd "${SEPOLIA_DOMAIN#0x}" \
  --arg ra "${VAULT32#0x}" --arg o "$DEPLOYER" \
  '{outbox:$ob, inbox:$ib, remote_domain:$rd, remote_app:$ra, subdenom:"tusdc", owner:$o, guardian:$o, rate_limit:"100000000000000000000000"}')" \
  tessera-bridge-mint)
tx wasm execute "$OUTBOX" "$(jq -nc --arg a "$MINT" '{set_app:{app:$a, enabled:true}}')" --from deployer >/dev/null
DENOM="factory/$MINT/tusdc"
echo "outbox=$OUTBOX bridge-mint=$MINT denom=$DENOM" >&2

# 2. Mint 500 tUSDC (fee 5 to the executor, also user1) as if proven from the vault.
USER_HEX=$(nd keys parse "$USER" --output json | jq -r .bytes | tr 'A-F' 'a-f')
MINT_PAYLOAD=$(cast abi-encode "f(uint8,bytes32,uint256,uint256)" 20 "0x${USER_HEX}000000000000000000000000" \
  500000000000000000000 5000000000000000000)
tx wasm execute "$MINT" "$(jq -nc --arg sd "${SEPOLIA_DOMAIN#0x}" --arg sa "${VAULT32#0x}" --arg p "${MINT_PAYLOAD#0x}" \
  --arg e "$USER" '{on_message:{src_domain:$sd, src_app:$sa, payload:$p, executor:$e}}')" --from user1 >/dev/null
BAL=$(nd q bank balance "$USER" "$DENOM" -o json | jq -r .balance.amount)
[ "$BAL" = 500000000000000000000 ] || { echo "minted balance $BAL, want 500e18" >&2; exit 1; }

# 3. Burn 200 tUSDC to an EVM recipient with a 2 tUSDC fee.
BURN=$(tx wasm execute "$MINT" "$(jq -nc --arg r "${EVM_RECIPIENT#0x}" '{burn:{recipient:$r, fee:"2000000000000000000"}}')" \
  --amount "200000000000000000000$DENOM" --from user1)
ID=$(event_attr "$BURN" wasm-tessera_message_sent id)
PAYLOAD=$(event_attr "$BURN" wasm-tessera_message_sent payload)
SRC_APP=$(event_attr "$BURN" wasm-tessera_message_sent src_app)
NONCE=$(event_attr "$BURN" wasm-tessera_message_sent nonce)

# 4. On-chain state after the burn.
BAL=$(nd q bank balance "$USER" "$DENOM" -o json | jq -r .balance.amount)
SUPPLY=$(nd q bank total-supply-of "$DENOM" -o json | jq -r .amount.amount)
TRACKED=$(query "$MINT" '{"supply":{}}' | jq -r .)
COMMITTED=$(query "$OUTBOX" "$(jq -nc --arg id "$ID" '{commitment:{id:$id}}')")
[ "$BAL" = 300000000000000000000 ] || { echo "balance after burn $BAL" >&2; exit 1; }
[ "$SUPPLY" = 300000000000000000000 ] || { echo "bank supply $SUPPLY" >&2; exit 1; }
[ "$TRACKED" = 300000000000000000000 ] || { echo "tracked supply $TRACKED" >&2; exit 1; }
[ "$COMMITTED" = true ] || { echo "commitment missing for $ID" >&2; exit 1; }
echo "verified: mint 500, burn 200, bank supply = tracked supply = 300 (1e18 units), commitment $ID" >&2

# 5. Proof of 0x01 || id -> 0x01. Wait one block so header H+1 exists.
sleep 3
EXTRA=$(jq -nc --arg id "0x$ID" --arg sd "$NEUTRON_DOMAIN" --arg sa "0x$SRC_APP" --arg n "$NONCE" \
  --arg dd "$SEPOLIA_DOMAIN" --arg da "$VAULT32" --arg p "0x$PAYLOAD" --arg r "$EVM_RECIPIENT" \
  --arg ob "$OUTBOX" --arg bm "$MINT" --arg dn "$DENOM" \
  '{id:$id, recipient:$r, outbox:$ob, bridge_mint:$bm, denom:$dn,
    message:{version:1, src_domain:$sd, src_app:$sa, nonce:$n, dst_domain:$dd, dst_app:$da, payload:$p}}')
(cd "$ROOT/tools" && go run ./fixturegen wasmproof -rpc "$RPC" -contract "$OUTBOX" -key "01$ID" -extra "$EXTRA" -out "$OUT")

# 6. Light-client submissions of the header that commits to the proof (H+1): adjacent to H,
# and skipping from H-14, for the end-to-end test through the real TendermintLightClient.
H1=$(jq -r .app_hash_height "$OUT")
COMET_DIR="$(dirname "$(dirname "$OUT")")/comet"
(cd "$ROOT/tools" && go run ./fixturegen lc -rpc "$RPC" -trusted "$((H1 - 1))" -height "$H1" -out "$COMET_DIR/devnet-adjacent.json")
(cd "$ROOT/tools" && go run ./fixturegen lc -rpc "$RPC" -trusted "$((H1 - 15))" -height "$H1" -out "$COMET_DIR/devnet-skipping.json")

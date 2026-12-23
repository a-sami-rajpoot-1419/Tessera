#!/usr/bin/env bash
# Deploys a complete Tessera devnet and writes its manifest: the Neutron devnet
# (make devnet-up) and an EVM chain standing in for Sepolia (anvil, or any RPC).
#
#   1. Neutron outbox;
#   2. Sepolia side (contracts-evm/script/Deploy.s.sol): tUSDC, TendermintLightClient
#      seeded with the Neutron consensus state read from the devnet, outbox, inbox, vault;
#   3. Neutron inbox (wired to the eth-light-client) and bridge-mint; vault remote app;
#   4. deployments/<network>.json.
#
# Devnet only: bridge-mint's inbox is the `user1` key, so tests can mint wrapped tUSDC
# without a Sepolia -> Neutron proof, which needs a real beacon chain (spike S5). The
# Neutron inbox is still deployed and listed. The eth-light-client is $ETH_LIGHT_CLIENT
# when set (one bootstrapped from real Sepolia), else a new one from the recorded fixture.
#
# Usage: EVM_RPC=... EVM_DEPLOYER_KEY=... scripts/devnet/deploy.sh [network]
# Needs: forge, cast, jq, docker; contracts-cosmwasm/artifacts/*.wasm (make wasm).
set -euo pipefail

NETWORK=${1:-devnet}
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
OUT="$ROOT/deployments/$NETWORK.json"
EVM_RPC=${EVM_RPC:?set EVM_RPC to the EVM JSON-RPC URL}
: "${EVM_DEPLOYER_KEY:?set EVM_DEPLOYER_KEY to the deployer private key}"
NODE=${NEUTRON_CONTAINER:-neutron-node0-1}
NEUTRON_RPC=${NEUTRON_RPC:-http://127.0.0.1:26657}
CHAIN_ID=tessera-local-1

# Light-client parameters, the values of SPEC §6.1 (scripts/docs.py checks they agree).
# The trusting period is 2/3 of the devnet's 30-minute unbonding period (genesis.sh).
TM_TRUSTING_PERIOD=${TM_TRUSTING_PERIOD:-1200}
TM_MAX_CLOCK_DRIFT=${TM_MAX_CLOCK_DRIFT:-10}
TM_CHALLENGE_WINDOW=${TM_CHALLENGE_WINDOW:-60}
TM_MIN_BOND=${TM_MIN_BOND:-10000000000000000}
VAULT_RATE_LIMIT=${VAULT_RATE_LIMIT:-100000000000000000000000}

nd() { docker exec "$NODE" neutrond "$@"; }
KR=(--home /devnet/node0 --keyring-backend test)
TXF=(--chain-id "$CHAIN_ID" --gas auto --gas-adjustment 1.4 --gas-prices 0.0055untrn -y -o json)
addr() { nd keys show "$1" -a "${KR[@]}"; }
put() { docker exec -i "$NODE" sh -c "cat > /tmp/$1"; }
strip() { jq -c 'walk(if type == "string" and startswith("0x") then .[2:] else . end)'; }
attr() { jq -r --arg t "$2" --arg k "$3" \
  '[.events[] | select(.type == $t) | .attributes[] | select(.key == $k) | .value][0]' <<<"$1"; }

# Broadcast, wait for inclusion, fail on a non-zero code, print the tx JSON.
tx() {
  local hash res=
  hash=$(nd tx "$@" "${KR[@]}" "${TXF[@]}" 2>/dev/null | jq -r .txhash)
  if [ -z "$hash" ] || [ "$hash" = null ]; then echo "tx $1 $2 was not accepted" >&2; exit 1; fi
  for _ in $(seq 30); do
    res=$(nd q tx "$hash" -o json 2>/dev/null) && break
    sleep 1
  done
  [ -n "${res:-}" ] || { echo "tx $hash not included within 30s" >&2; exit 1; }
  if [ "$(jq -r .code <<<"$res")" != 0 ]; then
    echo "tx $1 $2 failed: $(jq -r .raw_log <<<"$res")" >&2
    exit 1
  fi
  echo "$res"
}
store() {
  docker cp "$ROOT/contracts-cosmwasm/artifacts/$1.wasm" "$NODE:/tmp/$1.wasm"
  attr "$(tx wasm store "/tmp/$1.wasm" --from deployer)" store_code code_id
}
instantiate() { # code msg label
  attr "$(tx wasm instantiate "$1" "$2" --label "$3" --no-admin --from deployer)" instantiate _contract_address
}
hex32() { nd keys parse "$1" --output json | jq -r .bytes | tr 'A-F' 'a-f'; }

DEPLOYER=$(addr deployer)
USER1=$(addr user1)
EVM_CHAIN_ID=$(cast chain-id --rpc-url "$EVM_RPC")
SEPOLIA_DOMAIN=$(cast keccak "eip155:$EVM_CHAIN_ID")
NEUTRON_DOMAIN=$(cast keccak "cosmos:$CHAIN_ID")

# 1. Neutron outbox.
OUTBOX_CODE=$(store outbox)
N_OUTBOX=$(instantiate "$OUTBOX_CODE" \
  "$(jq -nc --arg d "${NEUTRON_DOMAIN#0x}" --arg o "$DEPLOYER" '{local_domain:$d, owner:$o}')" tessera-outbox)
N_OUTBOX32=0x$(hex32 "$N_OUTBOX")
START_HEIGHT=$(curl -sf "$NEUTRON_RPC/status" | jq -r .result.sync_info.latest_block_height)

# 2. Sepolia side, trusting the newest committed Neutron header.
TRUSTED=$((START_HEIGHT - 1))
H=$(curl -sf "$NEUTRON_RPC/commit?height=$TRUSTED" | jq .result.signed_header.header)
TIME_NS=$(date -d "$(jq -r .time <<<"$H")" +%s%N)
BROADCAST="$ROOT/contracts-evm/broadcast/Deploy.s.sol/$EVM_CHAIN_ID/run-latest.json"
(
  cd "$ROOT/contracts-evm"
  NEUTRON_CHAIN_ID=$CHAIN_ID NEUTRON_OUTBOX=$N_OUTBOX32 \
    TM_TRUSTING_PERIOD=$TM_TRUSTING_PERIOD TM_MAX_CLOCK_DRIFT=$TM_MAX_CLOCK_DRIFT \
    TM_CHALLENGE_WINDOW=$TM_CHALLENGE_WINDOW TM_MIN_BOND=$TM_MIN_BOND VAULT_RATE_LIMIT=$VAULT_RATE_LIMIT \
    TM_TRUSTED_HEIGHT=$TRUSTED TM_TRUSTED_APP_HASH=0x$(jq -r .app_hash <<<"$H") \
    TM_TRUSTED_VALIDATORS_HASH=0x$(jq -r .validators_hash <<<"$H") \
    TM_TRUSTED_NEXT_VALIDATORS_HASH=0x$(jq -r .next_validators_hash <<<"$H") TM_TRUSTED_TIMESTAMP_NS=$TIME_NS \
    env -u SEPOLIA_DEPLOYER_PRIVATE_KEY forge script script/Deploy.s.sol --rpc-url "$EVM_RPC" --private-key "$EVM_DEPLOYER_KEY" --broadcast --slow >&2
)
created() { jq -r --arg n "$1" '[.transactions[] | select(.transactionType == "CREATE" and .contractName == $n) | .contractAddress][0]' "$BROADCAST"; }
TUSDC=$(created TUSDC)
LC=$(created TendermintLightClient)
OUTBOX=$(created TesseraOutbox)
INBOX=$(created TesseraInbox)
VAULT=$(created BridgeVault)
BONDS=$(cast call "$LC" "bonds()(address)" --rpc-url "$EVM_RPC")
START_BLOCK=$(cast receipt "$(jq -r '.transactions[0].hash' "$BROADCAST")" blockNumber --rpc-url "$EVM_RPC")
VAULT32=0x000000000000000000000000$(echo "${VAULT#0x}" | tr 'A-F' 'a-f')

# 3. Neutron inbox, eth-light-client and bridge-mint; vault remote app.
if [ -z "${ETH_LIGHT_CLIENT:-}" ]; then
  FX="$ROOT/contracts-cosmwasm/contracts/eth-light-client/tests/fixtures/sepolia.json"
  jq --arg owner "$DEPLOYER" '{
      owner: $owner,
      genesis_validators_root: .genesis.data.genesis_validators_root,
      genesis_time: .genesis.data.genesis_time,
      fork_schedule: [.fork_schedule.data[] | {epoch, version: .current_version}],
      trusted_block_root: .bootstrap_root,
      bootstrap: .bootstrap.data
    }' "$FX" | strip | put init.json
  ETH_LIGHT_CLIENT=$(instantiate "$(store eth_light_client)" "$(docker exec "$NODE" cat /tmp/init.json)" eth-light-client)
fi
N_INBOX=$(instantiate "$(store inbox)" "$(jq -nc --arg l "${NEUTRON_DOMAIN#0x}" --arg r "${SEPOLIA_DOMAIN#0x}" \
  --arg o "$(echo "${OUTBOX#0x}" | tr 'A-F' 'a-f')" --arg lc "$ETH_LIGHT_CLIENT" \
  '{local_domain:$l, remote_domain:$r, remote_outbox:$o, light_client:$lc}')" tessera-inbox)
N_MINT=$(instantiate "$(store bridge_mint)" "$(jq -nc --arg ob "$N_OUTBOX" --arg ib "$USER1" \
  --arg rd "${SEPOLIA_DOMAIN#0x}" --arg ra "${VAULT32#0x}" --arg o "$DEPLOYER" --arg rl "$VAULT_RATE_LIMIT" \
  '{outbox:$ob, inbox:$ib, remote_domain:$rd, remote_app:$ra, subdenom:"tusdc", owner:$o, guardian:$o, rate_limit:$rl}')" \
  tessera-bridge-mint)
tx wasm execute "$N_OUTBOX" "$(jq -nc --arg a "$N_MINT" '{set_app:{app:$a, enabled:true}}')" --from deployer >/dev/null
cast send "$VAULT" "setRemoteApp(bytes32)" "0x$(hex32 "$N_MINT")" --rpc-url "$EVM_RPC" --private-key "$EVM_DEPLOYER_KEY" >/dev/null

# 4. Manifest.
mkdir -p "$(dirname "$OUT")"
jq -n --arg net "$NETWORK" --argjson cid "$EVM_CHAIN_ID" --arg sd "$SEPOLIA_DOMAIN" --argjson sb "$START_BLOCK" \
  --arg ob "$OUTBOX" --arg ib "$INBOX" --arg lc "$LC" --arg bm "$BONDS" --arg v "$VAULT" --arg t "$TUSDC" \
  --arg ncid "$CHAIN_ID" --arg nd "$NEUTRON_DOMAIN" --argjson sh "$START_HEIGHT" \
  --arg nob "$N_OUTBOX" --arg nib "$N_INBOX" --arg elc "$ETH_LIGHT_CLIENT" --arg nbm "$N_MINT" '{
    network: $net, version: 2,
    sepolia: {chain_id: $cid, domain: $sd, start_block: $sb, contracts: {
      outbox: $ob, inbox: $ib, tendermint_light_client: $lc, bond_manager: $bm, bridge_vault: $v, tusdc: $t}},
    neutron: {chain_id: $ncid, domain: $nd, start_height: $sh,
      chain: {name: "Neutron", bech32_prefix: "neutron", fee_denom: "untrn", fee_symbol: "NTRN",
        fee_decimals: 6, gas_price: "0.01"}, contracts: {
      outbox: $nob, inbox: $nib, eth_light_client: $elc, bridge_mint: $nbm}}
  }' >"$OUT"
echo "wrote $OUT" >&2

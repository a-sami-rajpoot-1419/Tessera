#!/usr/bin/env bash
# Runs the eth-light-client on the local Neutron devnet with the recorded real
# Sepolia data (contracts-cosmwasm/contracts/eth-light-client/tests/fixtures/sepolia.json)
# and writes the gas each transaction used:
#   1. store and instantiate (bootstrap: header, committee and its branch checked);
#   2. the period-P update (learns the next committee);
#   3. the period-P+1 update (rotates committees);
#   4. the latest finality update;
#   5. ProveExecutionHeader for both finalized execution headers;
#   6. a StateRoot query, compared with the fixture.
# Needs: make devnet-up, make wasm, jq. Usage: eth-light-client-gas.sh OUT_FILE
set -euo pipefail

OUT=$(realpath -m "${1:?usage: $0 OUT_FILE}")
mkdir -p "$(dirname "$OUT")"
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
NODE=${NEUTRON_CONTAINER:-neutron-node0-1}
CHAIN_ID=tessera-local-1
FX="$ROOT/contracts-cosmwasm/contracts/eth-light-client/tests/fixtures/sepolia.json"
WASM="$ROOT/contracts-cosmwasm/artifacts/eth_light_client.wasm"

nd() { docker exec "$NODE" neutrond "$@"; }
KR=(--home /devnet/node0 --keyring-backend test)
TXF=(--chain-id "$CHAIN_ID" --gas auto --gas-adjustment 1.4 --gas-prices 0.0055untrn -y -o json)

# Beacon API JSON with the 0x prefixes removed, as the contract expects.
strip() { jq -c 'walk(if type == "string" and startswith("0x") then .[2:] else . end)'; }

# Broadcast from a file inside the container (messages are tens of KB), wait for
# inclusion, fail on a non-zero code, print the tx JSON.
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
    echo "tx failed: $(jq -r .raw_log <<<"$res")" >&2
    exit 1
  fi
  echo "$res"
}
put() { docker exec -i "$NODE" sh -c "cat > /tmp/$1"; }
attr() { jq -r --arg t "$2" --arg k "$3" \
  '[.events[] | select(.type == $t) | .attributes[] | select(.key == $k) | .value][0]' <<<"$1"; }

DEPLOYER=$(nd keys show deployer -a "${KR[@]}")
docker cp "$WASM" "$NODE:/tmp/eth_light_client.wasm"
STORE=$(tx wasm store /tmp/eth_light_client.wasm --from deployer)
CODE=$(attr "$STORE" store_code code_id)

jq --arg owner "$DEPLOYER" '{
    owner: $owner,
    genesis_validators_root: .genesis.data.genesis_validators_root,
    genesis_time: .genesis.data.genesis_time,
    fork_schedule: [.fork_schedule.data[] | {epoch, version: .current_version}],
    trusted_block_root: .bootstrap_root,
    bootstrap: .bootstrap.data
  }' "$FX" | strip | put init.json
INIT=$(tx wasm instantiate "$CODE" "$(docker exec "$NODE" cat /tmp/init.json)" --label eth-light-client --no-admin --from deployer)
LC=$(attr "$INIT" instantiate _contract_address)

declare -A GAS
GAS[store]=$(jq -r .gas_used <<<"$STORE")
GAS[instantiate]=$(jq -r .gas_used <<<"$INIT")
update() {
  jq "$1" "$FX" | strip | jq -c '{update: {update: .}}' | put update.json
  local res
  res=$(tx wasm execute "$LC" "$(docker exec "$NODE" cat /tmp/update.json)" --from deployer)
  GAS[$2]=$(jq -r .gas_used <<<"$res")
}
update '.updates[0].data' update_learns_next_committee
update '.updates[1].data' update_rotates_committee
update '.finality_update.data' update_finality_only

for i in 0 1; do
  slot=$(jq -r ".execution[$i].slot" "$FX")
  rlp=$(jq -r ".execution[$i].rlp_header" "$FX" | sed 's/^0x//')
  res=$(tx wasm execute "$LC" "{\"prove_execution_header\":{\"slot\":\"$slot\",\"rlp_header\":\"$rlp\"}}" --from deployer)
  GAS[prove_execution_header_$i]=$(jq -r .gas_used <<<"$res")
done

N=$(jq -r '.storage_proof.block_number' "$FX")
GOT=$(nd q wasm contract-state smart "$LC" "{\"state_root\":{\"block_number\":$N}}" -o json | jq -r .data.state_root)
WANT=$(jq -r --argjson n "$N" '.execution[] | select(.block_number == $n) | .state_root' "$FX" | sed 's/^0x//')
[ "$GOT" = "$WANT" ] || { echo "state root $GOT, want $WANT" >&2; exit 1; }
echo "verified: real Sepolia updates applied on Neutron; block $N state root $GOT" >&2

gas_json=$(for k in "${!GAS[@]}"; do printf '%s\t%s\n' "$k" "${GAS[$k]}"; done | sort |
  jq -R -s 'split("\n") | map(select(length > 0) | split("\t") | {(.[0]): (.[1] | tonumber)}) | add')
jq -n --argjson gas "$gas_json" \
  --arg commit "$(git -C "$ROOT" rev-parse HEAD)" \
  --arg dirty "$(git -C "$ROOT" status --porcelain -- contracts-cosmwasm | wc -l)" \
  --arg wasm "$(sha256sum "$WASM" | cut -d' ' -f1)" \
  --arg size "$(stat -c %s "$WASM")" \
  --arg neutrond "$(nd version 2>&1)" \
  --arg date "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --argjson fx "$(jq '{provenance, period}' "$FX")" \
  '{provenance: {method: "scripts/devnet/eth-light-client-gas.sh", chain_id: "tessera-local-1",
     neutrond: $neutrond, commit: $commit, uncommitted_contract_files: ($dirty | tonumber),
     wasm_sha256: $wasm, wasm_bytes: ($size | tonumber), measured_at: $date,
     unit: "Cosmos SDK gas_used per transaction", fixture: $fx},
    gas_used: $gas}' >"$OUT"
echo "wrote $OUT" >&2

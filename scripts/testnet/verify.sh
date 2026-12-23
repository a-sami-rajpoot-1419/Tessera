#!/usr/bin/env bash
# Publishes the source of a deployment's Sepolia contracts on Etherscan. Safe to repeat: an
# already verified contract is reported as such.
#
#   ETHERSCAN_API_KEY=... SEPOLIA_RPC_URL=... scripts/testnet/verify.sh [network]
#
# Constructor arguments are what follows the compiled creation code in each deployment
# transaction, so a build that differs from what was deployed stops here.
set -euo pipefail
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
RECORD=$ROOT/deployments/records/${1:-testnet}.json
: "${ETHERSCAN_API_KEY:?}" "${SEPOLIA_RPC_URL:?}"
export ETHERSCAN_API_KEY
cd "$ROOT/contracts-evm"
forge build --quiet

verify() { # contract address constructor-args(hex, no 0x)
  echo "── $1 $2"
  forge verify-contract --chain sepolia --watch --retries 20 --delay 5 ${3:+--constructor-args "$3"} "$2" "src/$1.sol:$1"
}

created() { # contract record-key
  local code input address
  address=$(jq -er --arg k "$2" '.contracts[$k]' "$RECORD")
  code=$(forge inspect "$1" bytecode)
  input=$(cast tx "$(jq -er --arg n "create $1" '.transactions[] | select(.name == $n) | .tx' "$RECORD")" input --rpc-url sepolia)
  [ "${input:0:${#code}}" = "$code" ] || { echo "$1: this build is not what was deployed" >&2; exit 1; }
  verify "$1" "$address" "${input:${#code}}"
}

created TUSDC tusdc
created TendermintLightClient tendermint_light_client
created TesseraOutbox sepolia_outbox
created TesseraInbox sepolia_inbox
created BridgeVault bridge_vault

# The light client creates its bond manager itself, so its arguments are read back from it.
bonds=$(jq -er .contracts.bond_manager "$RECORD")
read -r min_bond _ < <(cast call "$bonds" 'minBond()(uint256)' --rpc-url sepolia)
read -r delay _ < <(cast call "$bonds" 'withdrawalDelay()(uint64)' --rpc-url sepolia)
verify BondManager "$bonds" "$(cast abi-encode 'f(uint256,uint64)' "$min_bond" "$delay" | cut -c3-)"

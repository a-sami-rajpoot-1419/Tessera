#!/usr/bin/env bash
# Checks the method behind contracts-evm/snapshots/*.json against a real node: a fresh anvil
# running the same gas rules as the tests (Osaka, foundry.toml evm_version).
#   1. Foundry's snapshotGasLastCall figure is the gas the node charges for the transaction
#      (base, calldata and execution): the claim and approve of test/bench/Operations.t.sol,
#      from a user whose own storage is empty while the token's shared slots are written,
#      and the full-commit check of 31 signatures (22 KB of calldata).
#   2. Checking every signature of a 31-validator commit completes within a 2^24 gas limit
#      (the EIP-7825 per-transaction cap); a 32-validator commit's does not. anvil 1.8.1 does
#      not itself refuse gas limits above the cap, so the cap is applied here as the limit.
# Needs: forge, anvil, cast, jq. Uses anvil's well-known development accounts only.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
SNAP="$ROOT/contracts-evm/snapshots/operations.json"
FIXTURE="$ROOT/contracts-evm/test/fixtures/e2e/neutron-burn.json"
PORT=${GAS_METHOD_PORT:-18999}
RPC="http://127.0.0.1:$PORT"
# anvil's default mnemonic, accounts 0 and 1 (public test keys, never funded anywhere real).
MNEMONIC="test test test test test test test test test test test junk"

anvil --port "$PORT" --hardfork osaka --silent &
ANVIL=$!
trap 'kill $ANVIL 2>/dev/null' EXIT
for _ in $(seq 50); do cast chain-id --rpc-url "$RPC" >/dev/null 2>&1 && break; sleep 0.1; done

key() { cast wallet private-key --mnemonic "$MNEMONIC" --mnemonic-index "$1"; }
K0=$(key 0)
K1=$(key 1)
DEPLOYER=$(cast wallet address "$K0")
TOKEN=$(cast compute-address "$DEPLOYER" --nonce "$(cast nonce "$DEPLOYER" --rpc-url "$RPC")" | awk '{print $NF}')
(cd "$ROOT/contracts-evm" && forge create src/TUSDC.sol:TUSDC --rpc-url "$RPC" --private-key "$K0" --broadcast >/dev/null)

gas() { cast send "$TOKEN" "$@" --rpc-url "$RPC" --json | jq -r .gasUsed | cast to-dec; }
cast send "$TOKEN" "claim()" --rpc-url "$RPC" --private-key "$K0" >/dev/null # shared slots written
# The spender is the vault address the benchmark approves (same calldata bytes, same cost).
VAULT=0x$(jq -r .extra.message.dst_app "$FIXTURE" | tail -c 41)
declare -A node=(
  [claim]=$(gas "claim()" --private-key "$K1")
  [approve]=$(gas "approve(address,uint256)" "$VAULT" 200000000000000000000 --private-key "$K1")
)

fail=0
check() { # name node-gas snapshot-gas
  if [ "$2" = "$3" ]; then
    echo "ok   $1: anvil receipt $2 = snapshot $3"
  else
    echo "FAIL $1: anvil receipt $2 != snapshot $3" >&2
    fail=1
  fi
}
for op in claim approve; do check "$op" "${node[$op]}" "$(jq -r --arg op "$op" '.[$op]' "$SNAP")"; done

CAP=16777216
HARNESS=$(cast compute-address "$DEPLOYER" --nonce "$(cast nonce "$DEPLOYER" --rpc-url "$RPC")" | awk '{print $NF}')
(cd "$ROOT/contracts-evm" && forge create test/bench/FullVerify.t.sol:FullVerifyHarness --rpc-url "$RPC" --private-key "$K0" --broadcast >/dev/null)
calldata() {
  (cd "$ROOT/contracts-evm" && forge script test/bench/FullVerify.t.sol:FullVerifyCalldata --sig "run(string)" "$1") |
    grep -oE '0x[0-9a-f]{64,}' | head -1
}
FULL="$ROOT/contracts-evm/snapshots/full-verification.json"
R31=$(cast send "$HARNESS" "$(calldata synthetic-adjacent-31)" --gas-limit "$CAP" --rpc-url "$RPC" --private-key "$K0" --json)
if [ "$(jq -r .status <<<"$R31")" = 0x1 ]; then G31=$(jq -r .gasUsed <<<"$R31" | cast to-dec); else G31=reverted; fi
check "verifyAll(31 signatures), gas limit 2^24" "$G31" "$(jq -r '."verifyAll_synthetic-adjacent-31"' "$FULL")"
if cast send "$HARNESS" "$(calldata synthetic-adjacent-32)" --gas-limit "$CAP" --rpc-url "$RPC" --private-key "$K0" --json 2>/dev/null |
  jq -e '.status == "0x1"' >/dev/null; then
  echo "FAIL verifyAll(32 signatures) succeeded within 2^24 gas" >&2
  fail=1
else
  echo "ok   verifyAll(32 signatures) does not complete within 2^24 gas"
fi
exit $fail

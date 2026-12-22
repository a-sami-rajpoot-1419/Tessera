#!/usr/bin/env bash
# Sepolia-side gas: runs the Foundry suite with snapshot checking (every vm.snapshotGas*
# figure must equal contracts-evm/snapshots/*.json), checks the method against anvil
# receipts (gas-method.sh), then writes OUT_DIR/gas-evm.json: the snapshots with provenance.
# Gas is deterministic, so each configuration is one sample.
#   gas-evm.sh OUT_DIR
set -euo pipefail

OUT=$(realpath -m "${1:?usage: $0 OUT_DIR}")
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
cd "$ROOT"
scripts/bench/require-clean.sh
mkdir -p "$OUT"

(cd contracts-evm && FORGE_SNAPSHOT_CHECK=true forge test >/dev/null) || {
  echo "forge test failed or a gas snapshot differs; run it to see which" >&2
  exit 1
}
scripts/bench/gas-method.sh

cfg() { (cd contracts-evm && forge config --json) | jq -r "$1"; }
jq -n --arg commit "$(git rev-parse HEAD)" --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --arg forge "$(forge --version | head -1)" --arg solc "$(cfg .solc)" --arg evm "$(cfg .evm_version)" \
  --argjson optimizer "$(cfg .optimizer)" --argjson runs "$(cfg .optimizer_runs)" \
  --slurpfile tlc contracts-evm/snapshots/tendermint-light-client.json \
  --slurpfile full contracts-evm/snapshots/full-verification.json \
  --slurpfile ops contracts-evm/snapshots/operations.json \
  --slurpfile ed contracts-evm/snapshots/ed25519.json \
  '{
    provenance: {
      method: "scripts/bench/gas-evm.sh (forge test, vm.snapshotGasLastCall)",
      kind: "gas", network: "foundry (in-process EVM)", commit: $commit, measured_at: $at,
      tools: {forge: $forge, solc: $solc, evm_version: $evm, optimizer: $optimizer, optimizer_runs: $runs},
      unit: "gas used by the transaction: base, calldata and execution",
      method_check: "scripts/bench/gas-method.sh: claim and approve equal anvil receipt gasUsed",
      samples: 1,
      fixtures: "test/fixtures/comet: devnet-adjacent (real 4-validator header), synthetic-adjacent-N (fixturegen, cometbft types)"
    },
    snapshots: {
      "tendermint-light-client": $tlc[0] | map_values(tonumber),
      "full-verification": $full[0] | map_values(tonumber),
      operations: $ops[0] | map_values(tonumber),
      ed25519: $ed[0] | map_values(tonumber)
    }
  }' >"$OUT/gas-evm.json"
echo "wrote $OUT/gas-evm.json" >&2

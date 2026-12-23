#!/usr/bin/env bash
# Sepolia's gas price over its latest 1024 blocks (eth_feeHistory, read-only), for the cost
# per transfer: OUT_DIR/sepolia-gas-price.json with every block's base fee and the 50th
# percentile priority fee paid in it.
#   sepolia-gas-price.sh OUT_DIR [RPC_URL]
set -euo pipefail

OUT=$(realpath -m "${1:?usage: $0 OUT_DIR [RPC_URL]}")
RPC=${2:-https://ethereum-sepolia-rpc.publicnode.com}
mkdir -p "$OUT"

HIST=$(curl -sSf -X POST "$RPC" -H 'content-type: application/json' \
  -d '{"jsonrpc":"2.0","id":1,"method":"eth_feeHistory","params":["0x400","latest",[50]]}')
jq -e '.result.baseFeePerGas | length > 0' <<<"$HIST" >/dev/null || { echo "no fee history: $HIST" >&2; exit 1; }

jq --arg rpc "$RPC" --arg at "$(date -u +%Y-%m-%dT%H:%M:%SZ)" '
  def num: ltrimstr("0x") | explode
    | reduce .[] as $c (0; . * 16 + (if $c >= 97 then $c - 87 else $c - 48 end));
  .result as $r
  | ($r.oldestBlock | num) as $first
  | {
      provenance: {
        method: "scripts/bench/sepolia-gas-price.sh (eth_feeHistory, 1024 blocks, reward percentile 50)",
        kind: "gas-price", network: "sepolia", rpc: $rpc, measured_at: $at,
        first_block: $first, last_block: ($first + ($r.reward | length) - 1),
        unit: "wei per gas"
      },
      blocks: [range(0; $r.reward | length) as $i
        | {block: ($first + $i), base_fee: ($r.baseFeePerGas[$i] | num), priority_fee_p50: ($r.reward[$i][0] | num),
           gas_used_ratio: $r.gasUsedRatio[$i]}]
    }' <<<"$HIST" >"$OUT/sepolia-gas-price.json"
echo "wrote $OUT/sepolia-gas-price.json" >&2

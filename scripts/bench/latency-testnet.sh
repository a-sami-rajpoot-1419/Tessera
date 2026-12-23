#!/usr/bin/env bash
# The latency campaign on the live testnets: N transfers per direction through the running
# relayers (frontend/scripts/bench-testnet.ts says how they are spaced).
#   latency-testnet.sh WEB_URL TRANSFERS OUT_DIR
# Writes OUT_DIR/testnet-latency-{n2s,s2n}.jsonl and OUT_DIR/testnet-latency.provenance.json.
# Needs a website serving the testnet deployment at WEB_URL, relayers running every role, and
# SEPOLIA_RPC_URL, SEPOLIA_DEPLOYER_PRIVATE_KEY and NEUTRON_DEPLOYER_MNEMONIC in the
# environment. It spends testnet tokens and gas from that account. A stopped run continues
# where it was when started again with the same OUT_DIR.
set -euo pipefail

main() {
  local web=${1:?usage: $0 WEB_URL TRANSFERS OUT_DIR}
  local n=${2:?usage: $0 WEB_URL TRANSFERS OUT_DIR}
  local out start dep window
  out=$(realpath -m "${3:?usage: $0 WEB_URL TRANSFERS OUT_DIR}")
  cd "$(dirname "$0")/../.."
  scripts/bench/require-clean.sh
  mkdir -p "$out"
  # Kept from the first start: HEAD may move during the run, or before it is continued.
  start=$out/testnet-latency.start.json.part
  if [ -f "$start" ]; then
    jq --arg c "$(git rev-parse HEAD)" --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
      '.continued += [{commit: $c, at: $t}]' "$start" >"$start.new"
    mv "$start.new" "$start"
  else
    jq -n --arg c "$(git rev-parse HEAD)" --arg t "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
      '{commit: $c, started_at: $t, continued: []}' >"$start"
  fi
  dep=$(curl -sSf "$web/api/v1/protocol/deployment")
  window=$(curl -sSf "$web/api/v1/network/overview" | jq -c '.params.lightClient.challengeWindowSeconds')

  (cd frontend && node scripts/bench-testnet.ts "$web" "$n" "$out")

  jq -n --slurpfile start "$start" --arg finished "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
    --argjson n "$n" --argjson w "$window" --argjson dep "$dep" --arg node "$(node --version)" \
    --arg rpc "$(sed -E 's#^(https?://[^/]+).*#\1#' <<<"$SEPOLIA_RPC_URL")" \
    '{
      method: "scripts/bench/latency-testnet.sh (frontend/scripts/bench-testnet.ts)",
      kind: "latency", network: $dep.network,
      networks: {sepolia_side: "Ethereum Sepolia", neutron_side: ($dep.neutron.chain.name + " " + $dep.neutron.chain_id)},
      rpc: ($rpc + " and " + $dep.neutron.chain.rpc),
      commit: $start[0].commit, started_at: $start[0].started_at, continued: $start[0].continued, finished_at: $finished,
      params: {challenge_window_s: $w, transfers_per_direction: $n, amount_tusdc: 1, fee_tusdc: 0.01,
               operators: "A: indexer, header-relay, eth-updater, executor, watcher; B: watcher, executor"},
      samples: $n,
      warmup: "none: the relayers were already running",
      outliers: "none dropped",
      sequencing: "both directions at once; Neutron side to Sepolia one at a time, Sepolia to the Neutron side one lock every 137 s, so neighbouring locks can share a finality update",
      wall_clock: "broadcast = before the transfer is signed; executed = first 2 s poll of TesseraInbox.executed on Sepolia that is true",
      tools: {node: $node}
    }' >"$out/testnet-latency.provenance.json"
  rm -f "$out"/testnet-latency-*.jsonl.part "$start"
  echo "wrote $out/testnet-latency-{n2s,s2n}.jsonl and provenance" >&2
}
main "$@"

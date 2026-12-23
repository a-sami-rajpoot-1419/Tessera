#!/usr/bin/env bash
# One devnet latency campaign: the full e2e run (which also warms every component), then
# N Neutron -> Sepolia transfers one at a time with the given challenge window.
#   latency-devnet.sh WINDOW_SECONDS TRANSFERS OUT_DIR
# Writes OUT_DIR/latency-n2s-w<W>.jsonl (one line per transfer) and
# OUT_DIR/latency-n2s-w<W>.provenance.json. Refuses to run from a tree with uncommitted
# changes, so the recorded commit is the code that ran.
# Needs what make e2e needs (make devnet-up, make test-db, make wasm).
set -euo pipefail

W=${1:?usage: $0 WINDOW_SECONDS TRANSFERS OUT_DIR}
N=${2:?usage: $0 WINDOW_SECONDS TRANSFERS OUT_DIR}
OUT=$(realpath -m "${3:?usage: $0 WINDOW_SECONDS TRANSFERS OUT_DIR}")
ROOT=$(cd "$(dirname "$0")/../.." && pwd)
NODE=${NEUTRON_CONTAINER:-neutron-node0-1}
cd "$ROOT"

scripts/bench/require-clean.sh
mkdir -p "$OUT"
BASE="$OUT/latency-n2s-w$W"
STARTED=$(date -u +%Y-%m-%dT%H:%M:%SZ)
COMMIT=$(git rev-parse HEAD) # read now: HEAD may move during a run of an hour or more
# Other work on the host slows every stage; the load averages put that on record.
LOAD_START=$(cut -d' ' -f1-3 /proc/loadavg)

TM_CHALLENGE_WINDOW=$W E2E_BENCH_TRANSFERS=$N E2E_BENCH_OUT="$BASE.jsonl" scripts/devnet/e2e.sh

jq -n --arg commit "$COMMIT" --arg started "$STARTED" --arg finished "$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
  --argjson w "$W" --argjson n "$N" \
  --arg anvil "$(anvil --version | head -1)" --arg neutrond "$(docker exec "$NODE" neutrond version 2>&1 | head -1)" \
  --arg go "$(go version)" --arg node "$(cd frontend && node --version)" --arg postgres "$(docker exec "${TESSERA_TEST_DB_CONTAINER:-tessera-test-db}" postgres --version)" \
  --arg cpu "$(lscpu | sed -n 's/^Model name: *//p')" --argjson cores "$(nproc)" \
  --argjson mem_gb "$(free -g | awk '/^Mem:/{print $2}')" --arg kernel "$(uname -sr)" \
  --arg load_start "$LOAD_START" --arg load_end "$(cut -d' ' -f1-3 /proc/loadavg)" \
  '{
    method: "scripts/bench/latency-devnet.sh (scripts/devnet/e2e.sh, E2E_BENCH_TRANSFERS)",
    kind: "latency", direction: "neutron-to-sepolia", network: "devnet",
    networks: {
      sepolia_side: "anvil --block-time 1 (local, chain id 31337)",
      neutron_side: "4-validator Neutron v11.1.0 localnet tessera-local-1 (docker, one host)"
    },
    rpc: "local nodes on the same host",
    commit: $commit, started_at: $started, finished_at: $finished,
    params: {challenge_window_s: $w, transfers: $n, amount_tusdc: 1, fee_tusdc: 0.01,
             relayer_poll_interval: "2s", operators: "A: indexer, header-relay, watcher, executor; B: watcher"},
    samples: $n,
    warmup: "the e2e checks (E2, E3, E8, E7) run first on the same stack; every bench transfer is kept",
    outliers: "none dropped",
    sequencing: "one transfer at a time; the next is sent after the recipient is paid",
    wall_clock: "broadcast = before the neutrond CLI call; paid = first 0.25 s poll of the recipient balance on anvil that shows the payment",
    tools: {anvil: $anvil, neutrond: $neutrond, go: $go, node: $node, postgres: $postgres},
    hardware: {cpu: $cpu, cores: $cores, memory_gb: $mem_gb, kernel: $kernel,
      load_average_1_5_15m: {start: $load_start, end: $load_end}}
  }' >"$BASE.provenance.json"
echo "wrote $BASE.jsonl and $BASE.provenance.json" >&2

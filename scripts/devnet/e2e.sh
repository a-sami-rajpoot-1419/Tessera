#!/usr/bin/env bash
# End-to-end run of the relayer against real chains: the Neutron devnet and anvil, with
# the real contracts, real headers, real proofs and two independent operators.
#
#   E2  Neutron -> Sepolia transfer: header relayed and finalized after the window,
#       burn proven and executed, recipient paid, executor paid the fee.
#   E3  A forged header (one corrupted signature, the adversary's own bond) is
#       challenged by a watcher inside the window: rejected, bond slashed 50/50.
#   E8  The relayer is killed after relaying a header and restarted: the message is
#       executed exactly once.
#   E7  A visitor delivers their own transfer with no executor running: a burn through the
#       website's API (signed as Keplr signs), then the website's execute call from the
#       visitor's own Sepolia wallet.
#   Demo The website's forged-header demonstration: refused while the attacker's service is
#       off, then one request through a real Turnstile check (Cloudflare's test keys, so this
#       needs the internet) is forged, caught and shown, and a second one has to wait.
#   E12 With every watcher down, a forged header claiming a false state root outlives its
#       window and is finalized. A restarted watcher reports it, the guardian freezes the
#       client, the owner recovers it from a real Neutron header, the forged state is gone and
#       a new transfer is delivered. Skipped in benchmark runs.
#   eth-updater (when SEPOLIA_BEACON_URL is set): real Sepolia light-client updates are
#       applied to the Neutron eth-light-client.
#   API  The website's server (frontend, production build) on the same chains and index:
#       every figure checked against a direct chain or index read, signed relayer reports
#       accepted from a bonded operator and refused from an unbonded one, typed errors,
#       security headers and the rate limit; the landing and console pages render.
#
# E2E_HOLD_SECONDS=N keeps everything running for N seconds after the checks.
# E2E_RELAYER_IMAGE=<tag> also runs that relayer image as a third watcher and checks it.
#
# Sepolia -> Neutron delivery needs a real beacon chain and runs on the testnet (S5).
#
# Needs: make devnet-up, make test-db, make wasm; anvil, forge, cast, jq, go, docker, pnpm.
set -euo pipefail

ROOT=$(cd "$(dirname "$0")/../.." && pwd)
WORK=$(mktemp -d)
NODE=${NEUTRON_CONTAINER:-neutron-node0-1}
ANVIL_PORT=${ANVIL_PORT:-18545}
RPC=http://127.0.0.1:$ANVIL_PORT
DB_CONTAINER=${TESSERA_TEST_DB_CONTAINER:-tessera-test-db}
DB_HOST=${TESSERA_TEST_DB_HOST:-127.0.0.1:55432}
DB_NAME=tessera_e2e_$$
NETWORK=devnet-e2e
PIDS=()

cleanup() {
  [ -n "${C_NAME:-}" ] && docker rm -f "$C_NAME" >/dev/null 2>&1
  for p in "${PIDS[@]}"; do kill "$p" 2>/dev/null || true; done
  wait 2>/dev/null || true
  sql postgres "drop database if exists $DB_NAME" >/dev/null 2>&1 || true
  sql postgres "alter role tessera_relayer nologin password null; alter role tessera_web nologin password null" >/dev/null 2>&1 || true
  rm -f "$ROOT/deployments/$NETWORK.json"
  echo "logs kept in $WORK" >&2
}
trap cleanup EXIT
fail() { echo "FAIL: $*" >&2; exit 1; }
sql() { docker exec "$DB_CONTAINER" psql -U postgres -d "$1" -qAtc "$2"; }
pass() { echo "PASS: $*" >&2; }
# The indexer reads Sepolia up to its finalized block, and anvil's "finalized" runs 63
# blocks (about 64 s at --block-time 1) behind its head: a Sepolia transaction reaches the
# index about a minute after it is mined, so waits on the index allow twice that.
INDEX_WAIT=120
wait_for() { # seconds description command...
  local t=$1 what=$2; shift 2
  for _ in $(seq "$t"); do "$@" && return 0; sleep 1; done
  fail "$what within ${t}s"
}

# The website, built first so a build failure stops the run early.
WEB_PORT=${WEB_PORT:-13000}
WEB=http://127.0.0.1:$WEB_PORT
(cd "$ROOT/frontend" && pnpm build) >"$WORK/web-build.log" 2>&1 || { tail -20 "$WORK/web-build.log" >&2; fail "website build"; }
# The standalone server serves its static assets from beside it, as the Dockerfile lays out.
STANDALONE=$ROOT/frontend/.next/standalone
rm -rf "$STANDALONE/.next/static" "$STANDALONE/public"
cp -r "$ROOT/frontend/.next/static" "$STANDALONE/.next/static"
cp -r "$ROOT/frontend/public" "$STANDALONE/public"

# Chains, keys, contracts.
anvil --port "$ANVIL_PORT" --block-time 1 >"$WORK/anvil.log" 2>&1 &
PIDS+=($!)
anvil_up() { cast chain-id --rpc-url "$RPC" >/dev/null 2>&1; }
wait_for 20 "anvil up" anvil_up
mapfile -t KEYS < <(awk '/Private Keys/{f=1;next} f&&/^\([0-9]\)/{print $2} /Wallet/{f=0}' "$WORK/anvil.log")
[ "${#KEYS[@]}" -ge 5 ] || fail "anvil keys"
DEPLOYER_KEY=${KEYS[0]} RELAYER_A_KEY=${KEYS[1]} RELAYER_B_KEY=${KEYS[2]} ADVERSARY_KEY=${KEYS[3]} USER_KEY=${KEYS[4]}
EVM_RPC=$RPC EVM_DEPLOYER_KEY=$DEPLOYER_KEY "$ROOT/scripts/devnet/deploy.sh" "$NETWORK" >"$WORK/deploy.log" 2>&1 ||
  { tail -20 "$WORK/deploy.log" >&2; fail "deploy"; }
D="$ROOT/deployments/$NETWORK.json"
c() { jq -r "$1" "$D"; }
TUSDC=$(c .sepolia.contracts.tusdc) VAULT=$(c .sepolia.contracts.bridge_vault) LC=$(c .sepolia.contracts.tendermint_light_client)
BONDS=$(c .sepolia.contracts.bond_manager) MINT=$(c .neutron.contracts.bridge_mint) ETHLC=$(c .neutron.contracts.eth_light_client)
pass "deployed (manifest $D)"
# The challenge window (deploy.sh reads TM_CHALLENGE_WINDOW); waits for delivery allow it plus 3 min.
W=$(cast call "$LC" "challengeWindow()(uint64)" --rpc-url "$RPC")
DELIVERY_WAIT=$((W + 180))

# Database: a fresh one, migrated, with a relayer login for this run only.
sql postgres "create database $DB_NAME" >/dev/null
DB_URL_ADMIN="postgres://postgres@$DB_HOST/$DB_NAME?sslmode=disable"
(cd "$ROOT/relayer" && TESSERA_DATABASE_ADMIN_URL=$DB_URL_ADMIN go run ./cmd/tessera migrate) >"$WORK/migrate.log" 2>&1 || fail "migrate"
DB_PASS=$(openssl rand -hex 16)
sql "$DB_NAME" "alter role tessera_relayer login password '$DB_PASS'" >/dev/null
(cd "$ROOT/relayer" && go build -o "$WORK/tessera" ./cmd/tessera && go build -o "$WORK/tessera-adversary" ./cmd/tessera-adversary)

# The website's server, as tessera_web, with its own login for this run only.
WEB_DB_PASS=$(openssl rand -hex 16)
sql "$DB_NAME" "alter role tessera_web login password '$WEB_DB_PASS'" >/dev/null
# Its settings stay in its own subshell, as the operators' do.
# shellcheck disable=SC2030
(export TESSERA_ENV=devnet TESSERA_NETWORK=$NETWORK TESSERA_DEPLOYMENTS_DIR=$ROOT/deployments
  export SEPOLIA_RPC_URLS=$RPC NEUTRON_RPC_URLS=http://127.0.0.1:26657
  export TESSERA_WEB_DATABASE_URL="postgres://tessera_web:$WEB_DB_PASS@$DB_HOST/$DB_NAME?sslmode=disable"
  TESSERA_RATE_LIMIT_SECRET=$(openssl rand -hex 32)
  # Cloudflare's published test keys, which pass every visitor.
  # nosemgrep: generic.secrets.security.detected-generic-secret.detected-generic-secret
  export TESSERA_TURNSTILE_SITE_KEY=1x00000000000000000000AA TESSERA_TURNSTILE_SECRET=1x0000000000000000000000000000000AA
  export TESSERA_RATE_LIMIT_SECRET TESSERA_CLIENT_IP_HEADER=x-forwarded-for PORT=$WEB_PORT HOSTNAME=127.0.0.1 TESSERA_SITE_URL=$WEB
  cd "$ROOT/frontend/.next/standalone" && exec node server.js) >"$WORK/web.log" 2>&1 &
PIDS+=($!)
# Each API check comes from its own client address, so the rate-limit check below cannot
# throttle the others.
api() { curl -sS -H 'x-forwarded-for: 198.51.100.1' "$WEB/api/v1/$1"; }
web_up() { [ "$(api health | jq -r .ok 2>/dev/null)" = true ]; }
wait_for 60 "website healthy" web_up
pass "website up ($WEB)"

# Operators: A runs everything, B only watches, with its own key.
for k in "$RELAYER_A_KEY" "$ADVERSARY_KEY"; do
  cast send "$BONDS" "deposit()" --value 1ether --rpc-url "$RPC" --private-key "$k" >/dev/null
done
# shellcheck disable=SC2031
common() {
  export TESSERA_ENV=devnet TESSERA_NETWORK=$NETWORK TESSERA_DEPLOYMENTS_DIR=$ROOT/deployments TESSERA_POLL_INTERVAL=2s
  export SEPOLIA_RPC_URL=$RPC NEUTRON_RPC_URL=http://127.0.0.1:26657
  export TESSERA_DATABASE_URL="postgres://tessera_relayer:$DB_PASS@$DB_HOST/$DB_NAME?sslmode=disable"
  export TESSERA_REPORT_URL=$WEB
}
ROLES_A=indexer,header-relay,watcher,executor
[ -n "${SEPOLIA_BEACON_URL:-}" ] && ROLES_A=$ROLES_A,eth-updater
# Each operator runs in a subshell so its key stays in its own environment.
# shellcheck disable=SC2030,SC2031
start_a() {
  (common; export TESSERA_OPERATOR=operator-a TESSERA_HTTP_ADDR=127.0.0.1:9201 RELAYER_EVM_PRIVATE_KEY=$RELAYER_A_KEY
    RELAYER_NEUTRON_MNEMONIC=$(docker exec "$NODE" cat /devnet/node0/relayer1.key.json | jq -r .mnemonic)
    export RELAYER_NEUTRON_MNEMONIC
    exec "$WORK/tessera" run --roles "$ROLES_A") >>"$WORK/operator-a.log" 2>&1 &
  PID_A=$!
  PIDS+=("$PID_A")
}
start_a
# shellcheck disable=SC2030,SC2031
start_b() {
  (common; export TESSERA_OPERATOR=operator-b TESSERA_HTTP_ADDR=127.0.0.1:9202 RELAYER_EVM_PRIVATE_KEY=$RELAYER_B_KEY
    exec "$WORK/tessera" run --roles watcher) >>"$WORK/operator-b.log" 2>&1 &
  PID_B=$!
  PIDS+=("$PID_B")
}
start_b
ready() { curl -sf 127.0.0.1:9201/readyz >/dev/null && curl -sf 127.0.0.1:9202/readyz >/dev/null; }
wait_for 60 "operators ready" ready
pass "operators ready ($ROLES_A | watcher)"

# Neutron helpers. Devnet: bridge-mint's inbox is user1 (see deploy.sh), so it can mint.
nd() { docker exec "$NODE" neutrond "$@"; }
KR=(--home /devnet/node0 --keyring-backend test)
TXF=(--chain-id tessera-local-1 --gas auto --gas-adjustment 1.4 --gas-prices 0.0055untrn -y -o json)
ntx() {
  local hash res=
  hash=$(nd tx "$@" "${KR[@]}" "${TXF[@]}" 2>/dev/null | jq -r .txhash)
  for _ in $(seq 30); do res=$(nd q tx "$hash" -o json 2>/dev/null) && break; sleep 1; done
  [ "$(jq -r .code <<<"$res")" = 0 ] || fail "neutron tx: $(jq -r .raw_log <<<"$res")"
}
USER1=$(nd keys show user1 -a "${KR[@]}")
USER1_HEX=$(nd keys parse "$USER1" --output json | jq -r .bytes | tr 'A-F' 'a-f')
DENOM=factory/$MINT/tusdc
bal() { cast call "$TUSDC" "balanceOf(address)(uint256)" "$1" --rpc-url "$RPC" | cut -d' ' -f1; }
burn() { # recipient(hex, no 0x) amount fee
  ntx wasm execute "$MINT" "$(jq -nc --arg r "$1" --arg f "$3" '{burn:{recipient:$r, fee:$f}}')" --amount "$2$DENOM" --from user1
}

# Backing on the vault (devnet stand-in for locks), wrapped tUSDC for user1.
cast send "$TUSDC" "claim()" --rpc-url "$RPC" --private-key "$USER_KEY" >/dev/null
cast send "$TUSDC" "transfer(address,uint256)" "$VAULT" 1000000000000000000000 --rpc-url "$RPC" --private-key "$USER_KEY" >/dev/null
VAULT32=000000000000000000000000$(echo "${VAULT#0x}" | tr 'A-F' 'a-f')
PAYLOAD=$(cast abi-encode "f(uint8,bytes32,uint256,uint256)" 20 "0x${USER1_HEX}000000000000000000000000" \
  500000000000000000000 0)
ntx wasm execute "$MINT" "$(jq -nc --arg sd "$(c .sepolia.domain | cut -c3-)" --arg sa "$VAULT32" --arg p "${PAYLOAD#0x}" \
  --arg e "$USER1" '{on_message:{src_domain:$sd, src_app:$sa, payload:$p, executor:$e}}')" --from user1

# E2.
R1=$(printf 'e2e-recipient-1-%s' "$$" | sha256sum | cut -c1-40)
A_ADDR=$(cast wallet address "$RELAYER_A_KEY")
FEE_BEFORE=$(bal "$A_ADDR")
T0=$(date +%s)
burn "$R1" 200000000000000000000 2000000000000000000
paid() { [ "$(bal "0x$1")" = "$2" ]; }
wait_for "$DELIVERY_WAIT" "E2 recipient paid" paid "$R1" 198000000000000000000
T1=$(date +%s)
[ "$(echo "$(bal "$A_ADDR") - $FEE_BEFORE" | bc)" = 2000000000000000000 ] || fail "E2 executor fee"
[ "$(bal "$VAULT")" = 800000000000000000000 ] || fail "E2 vault balance"
[ $((T1 - T0)) -ge "$W" ] || fail "E2 executed in $((T1 - T0))s, before the ${W}s window could close"
pass "E2 Neutron -> Sepolia: recipient 198, executor fee 2, vault 800, ${T1}-${T0}=$((T1 - T0))s wall clock (W=${W}s)"

# E3.
ADV=$(cast wallet address "$ADVERSARY_KEY")
(common; ADVERSARY_EVM_PRIVATE_KEY=$ADVERSARY_KEY "$WORK/tessera-adversary" -wait "$((W - 5))s") >"$WORK/adversary.log" 2>&1 ||
  { cat "$WORK/adversary.log" >&2; fail "E3 forged header not rejected inside the window"; }
ADV_BAL=$(cast call "$BONDS" "accountOf(address)((uint256,uint256,uint256,uint64))" "$ADV" --rpc-url "$RPC" | tr -d '()' | cut -d' ' -f1 | tr -d ,)
MIN_BOND=$(cast call "$BONDS" "minBond()(uint256)" --rpc-url "$RPC" | cut -d' ' -f1)
HALF_BOND=$((MIN_BOND / 2))
[ "$ADV_BAL" = $((1000000000000000000 - MIN_BOND)) ] || fail "E3 adversary bond is $ADV_BAL wei, want 1 ETH less the minimum bond ($MIN_BOND)"
[ "$(cast call "$BONDS" "totalBurned()(uint256)" --rpc-url "$RPC" | cut -d' ' -f1)" = "$((MIN_BOND - HALF_BOND))" ] || fail "E3 burned"
pass "E3 forged header rejected by a watcher; adversary bond down by $MIN_BOND wei, half burned, half to the challenger"

# E8: kill operator A once its header is submitted, before the window closes; restart.
R2=$(printf 'e2e-recipient-2-%s' "$$" | sha256sum | cut -c1-40)
SUBMITTED=$(grep -c '"header submitted"' "$WORK/operator-a.log" || true)
burn "$R2" 100000000000000000000 1000000000000000000
submitted() { [ "$(grep -c '"header submitted"' "$WORK/operator-a.log")" -gt "$SUBMITTED" ]; }
wait_for 60 "E8 header submitted" submitted
kill "$PID_A"
wait "$PID_A" 2>/dev/null || true
grep -q '"relayer stopped"' "$WORK/operator-a.log" || fail "E8 operator A did not stop cleanly"
sleep 5
start_a
wait_for "$DELIVERY_WAIT" "E8 recipient paid after restart" paid "$R2" 99000000000000000000
sleep 10
[ "$(bal "$VAULT")" = 700000000000000000000 ] || fail "E8 vault paid more than once"
pass "E8 restart mid-flight: executed exactly once (vault 700)"

# The index agrees with the chains.
indexed() { [ "$(sql "$DB_NAME" "select count(*) from public.messages where stage = 'executed'")" = 2 ]; }
wait_for "$INDEX_WAIT" "index caught up" indexed
sql "$DB_NAME" "select height, status from public.tm_headers order by height" | grep -q '|rejected' || fail "index: rejected header"
pass "index: 2 messages executed, forged header rejected"
# The submitter finalizes its own header as soon as the window closes, from the submit
# receipt, not once the index (which trails Sepolia's finality) lists it: E2's header is
# finalized within a few blocks of its deadline.
E2_WINDOW=$(sql "$DB_NAME" "select round(extract(epoch from resolved_block_time - submitted_block_time)) from public.tm_headers where status = 'finalized' order by height limit 1")
[ "$E2_WINDOW" -le $((W + 5)) ] || fail "E2 header finalized ${E2_WINDOW}s after submission, more than ${W}s window + 5s"
pass "E2 header finalized ${E2_WINDOW}s after submission (window ${W}s)"

if [ -n "${SEPOLIA_BEACON_URL:-}" ]; then
  wait_for 120 "eth-updater applied an update" grep -q '"eth light client updated"' "$WORK/operator-a.log"
  pass "eth-updater: $(nd q wasm contract-state smart "$ETHLC" '{"store":{}}' -o json | jq -c '.data | {finalized_slot: .finalized.slot, period}')"
fi
if grep -h '"level":"ERROR"' "$WORK"/operator-*.log | grep -v '"msg":"heartbeat failed"' | grep -q .; then
  grep -h '"level":"ERROR"' "$WORK"/operator-*.log | head -5 >&2
  fail "operators logged errors"
fi
pass "no operator errors"

# API: every figure against a direct read.
eq() { [ "$1" = "$2" ] || fail "API $3: got '$1', want '$2'"; }
lc() { tr 'A-F' 'a-f' <<<"$1"; }
eq "$(lc "$(api protocol/deployment | jq -r .sepolia.contracts.bond_manager)")" "$(lc "$BONDS")" "deployment bond_manager"
reported() { [ "$(api network/overview | jq -r .relayers.online)" -ge 1 ]; }
wait_for 90 "operator A's signed report accepted" reported
grep -q 'NOT_BONDED' "$WORK/operator-b.log" || fail "API accepted or never saw operator B's report (B holds no bond)"
O=$(api network/overview)
eq "$(jq -r .params.lightClient.challengeWindowSeconds <<<"$O")" "$W" "challenge window"
eq "$(jq -r .params.bonds.totalBurnedWei <<<"$O")" "$(cast call "$BONDS" "totalBurned()(uint256)" --rpc-url "$RPC" | cut -d' ' -f1)" "total burned"
eq "$(jq -r .params.bonds.totalBondedWei <<<"$O")" "$(cast call "$BONDS" "totalBalance()(uint256)" --rpc-url "$RPC" | cut -d' ' -f1)" "total bonded"
eq "$(jq -r .slashing.count <<<"$O")" 1 "slash count"
eq "$(jq -r .headers.rejected <<<"$O")" "$(sql "$DB_NAME" "select count(*) from public.tm_headers where status = 'rejected'")" "rejected headers"
[ "$(jq -r .index.sepolia.indexedTo <<<"$O")" -gt 0 ] || fail "API index cursor"
RL=$(api network/relayers)
eq "$(jq -r --arg a "$(lc "$A_ADDR")" '.relayers[] | select(.evmAddress == $a) | .operator' <<<"$RL")" operator-a "relayer list"
A_BAL=$(cast call "$BONDS" "accountOf(address)((uint256,uint256,uint256,uint64))" "$A_ADDR" --rpc-url "$RPC" | tr -d '()' | cut -d' ' -f1 | tr -d ,)
eq "$(jq -r --arg a "$(lc "$A_ADDR")" '.relayers[] | select(.evmAddress == $a) | .bond.balanceWei' <<<"$RL")" "$A_BAL" "operator A bond"
eq "$(jq -r '[.relayers[] | select(.operator == "operator-b")] | length' <<<"$RL")" 0 "unbonded relayer listed"
ACT=$(api "network/relayers/$A_ADDR" | jq -r '[.activity.items[].kind] | unique | join(",")')
[[ $ACT == *header_submitted* && $ACT == *message_executed* ]] || fail "API operator A activity: $ACT"
[[ $(api "network/relayers/$ADV" | jq -r '[.activity.items[].kind] | join(",")') == *bond_slashed* ]] || fail "API adversary slash"
T=$(api tusdc/overview)
eq "$(jq -r .backing.lockedOnSepolia <<<"$T")" "$(bal "$VAULT")" "vault balance"
eq "$(jq -r .backing.wrappedOnNeutron <<<"$T")" "$(nd q wasm contract-state smart "$MINT" '{"supply":{}}' -o json | jq -r .data)" "wrapped supply"
eq "$(jq -r .backing.holds <<<"$T")" true "supply invariant"
eq "$(jq -r .latency.neutronToSepolia.samples <<<"$T")" 2 "latency samples"
TR=$(api "tusdc/transfers?account=0x$R1")
eq "$(jq -r '.transfers | length' <<<"$TR")" 1 "transfers by recipient"
eq "$(jq -r '.transfers[0].stage' <<<"$TR")" executed "transfer stage"
eq "$(jq -r '.transfers[0].amount' <<<"$TR")" 200000000000000000000 "transfer amount"
ID=$(jq -r '.transfers[0].id' <<<"$TR")
TD=$(api "tusdc/transfers/$ID")
eq "$(jq -r .id <<<"$TD")" "$ID" "transfer by id"
eq "$(jq -r '.proof.kind + " " + .proof.status' <<<"$TD")" "neutron-header finalized" "transfer proof header"
[ "$(jq -r .proof.finalized.tx <<<"$TD")" != null ] || fail "transfer proof header has no finalize tx"
SA=$(api "tusdc/sepolia/accounts/0x$R1")
eq "$(jq -r .balance <<<"$SA")" "$(bal "0x$R1")" "sepolia account balance"
eq "$(jq -r .allowance <<<"$SA")" 0 "sepolia account allowance"
eq "$(jq -r .ethLightClient.finalizedSlot <<<"$O")" "$(nd q wasm contract-state smart "$ETHLC" '{"store":{}}' -o json | jq -r .data.finalized.slot)" "eth-light-client slot"
eq "$(jq -r .slashing.burnedWei <<<"$O")" "$(cast call "$BONDS" "totalBurned()(uint256)" --rpc-url "$RPC" | cut -d' ' -f1)" "slash burned"
eq "$(jq -r .slashing.toChallengersWei <<<"$O")" "$(sql "$DB_NAME" "select sum(amount::numeric)::text from public.bond_events where kind = 'slashed'")" "slash rewards"
SL=$(api network/slashes)
eq "$(jq -r '.slashes | length' <<<"$SL")" 1 "slash list"
eq "$(jq -r '.slashes[0].relayer' <<<"$SL")" "$(lc "$ADV")" "slashed relayer"
eq "$(jq -r '.slashes[0].headerHeight' <<<"$SL")" "$(sql "$DB_NAME" "select height from public.tm_headers where status = 'rejected'")" "slashed header"
eq "$(api "network/relayers/$ADV" | jq -r .slashing.slashed.count)" 1 "adversary slash count"
B_ADDR=$(cast wallet address "$RELAYER_B_KEY")
WON=$(( $(api "network/relayers/$A_ADDR" | jq -r .slashing.asChallenger.count) + $(api "network/relayers/$B_ADDR" | jq -r .slashing.asChallenger.count) ))
eq "$WON" 1 "challenges won by the two watchers"
pass "API figures match the chains and the index; signed report from operator A accepted, unbonded operator B refused"

# Pages: the landing page and every console page render (their figures load from the API
# checked above), and an invalid relayer address is a 404.
page() { curl -sS -w '\n%{http_code}' -H 'x-forwarded-for: 198.51.100.5' "$WEB$1"; }
for p in "/|Each chain checks the other." "/network|Who is keeping the bridge honest." \
  "/network/relayers|Every relayer that reports" "/network/relayers/$A_ADDR|All relayers" \
  "/network/headers|Every header, and what became of it." "/network/bonds|What a forged header costs." \
  "/network/attack|Forge a header. Watch it get caught." "/network/onboard|Run a relayer in five steps." "/tusdc|Move tUSDC between" \
  "/tusdc/transfers|Your transfers, both directions." "/tusdc/transfers/$ID|← My transfers" \
  "/tusdc/faucet|Test tUSDC, free." "/docs|did this really happen on the source chain?" \
  "/docs/run-a-relayer|Anyone can run a relayer." "/benchmark|Benchmarks" "/about|Why I built it" "/docs/whitepaper|Adding another chain" "/docs/licensing|What is original here"; do
  OUT=$(page "${p%%|*}")
  eq "$(tail -1 <<<"$OUT")" 200 "page ${p%%|*}"
  grep -qF "${p#*|}" <<<"$OUT" || fail "page ${p%%|*} lacks '${p#*|}'"
done
eq "$(page /network/relayers/0x12 | tail -1)" 404 "invalid relayer page"
eq "$(page /tusdc/transfers/0x12 | tail -1)" 404 "invalid transfer page"
eq "$(page /docs/no-such-page | tail -1)" 404 "unknown docs page"
# What crawlers and AI agents read. A devnet asks not to be indexed.
grep -q '^Disallow: /$' <<<"$(page /robots.txt)" || fail "devnet robots.txt allows indexing"
grep -qF "<loc>$WEB/docs/whitepaper</loc>" <<<"$(page /sitemap.xml)" || fail "sitemap lacks the brief"
grep -qF "$WEB/docs/architecture.md" <<<"$(page /llms.txt)" || fail "llms.txt lacks the architecture page"
grep -q '^# Architecture' <<<"$(page /docs/architecture.md)" || fail "architecture page as Markdown"
eq "$(page /docs/no-such-page.md | tail -1)" 404 "unknown Markdown page"
grep -q '"@type":"FAQPage"' <<<"$(page /docs/faq)" || fail "FAQ page lacks its structured data"
grep -q '^Contact: https://' <<<"$(page /.well-known/security.txt)" || fail "security.txt"
eq "$(page /manifest.webmanifest | tail -1)" 200 "web manifest"
grep -qF "<link rel=\"canonical\" href=\"$WEB/about\"" <<<"$(page /about)" || fail "canonical link of /about"
eq "$(curl -sS -o /dev/null -w '%{content_type}' "$WEB/opengraph-image")" image/png "link preview image"
# The browser must get the page's own scripts and styles, or nothing on it runs.
ASSETS=$(page /network | grep -oE '/_next/static/[^"]+\.(js|css)' | sort -u)
[ -n "$ASSETS" ] || fail "console page references no assets"
for a in $ASSETS; do eq "$(curl -sS -o /dev/null -w '%{http_code}' "$WEB$a")" 200 "asset $a"; done
pass "landing page, console, tUSDC, docs and benchmark pages render with their scripts and styles; invalid relayer and transfer IDs are a 404"

# API: typed errors, headers and the rate limit.
H=$(mktemp -p "$WORK")
BODY=$(curl -sS -D "$H" -H 'x-forwarded-for: 198.51.100.2' "$WEB/api/v1/tusdc/transfers/0x12")
eq "$(jq -r .error.code <<<"$BODY")" BAD_REQUEST "error code"
eq "$(jq -r .error.ref <<<"$BODY")" "$(grep -i '^x-request-id:' "$H" | cut -d' ' -f2 | tr -d '\r')" "error ref"
eq "$(curl -sS -o /dev/null -w '%{http_code}' -H 'x-forwarded-for: 198.51.100.2' "$WEB/api/v1/tusdc/transfers/0x$(printf '%064d' 0)")" 404 "unknown transfer"
eq "$(curl -sS -o /dev/null -w '%{http_code}' -X POST -H 'content-type: text/plain' -H 'x-forwarded-for: 198.51.100.2' -d x "$WEB/api/v1/network/reports")" 415 "report content type"
grep -qi "^content-security-policy: default-src 'none'" "$H" || fail "API CSP header"
PAGE=$(curl -sS -D - -o /dev/null -H 'x-forwarded-for: 198.51.100.2' "$WEB/")
grep -qi "^content-security-policy:.*script-src 'self' 'nonce-" <<<"$PAGE" || fail "page CSP nonce"
grep -qi '^x-frame-options: DENY' <<<"$PAGE" || fail "page frame options"
# The limit is a fixed window of a calendar minute (120 reads). A burst of a few seconds
# crosses at most one window boundary, so the 429 must come within 2 x 120 + 1 requests.
SENT=0
while [ "$SENT" -le 241 ]; do
  SENT=$((SENT + 1))
  [ "$(curl -sS -o /dev/null -w '%{http_code}' -H 'x-forwarded-for: 198.51.100.3' "$WEB/api/v1/protocol/deployment")" = 429 ] && break
done
[ "$SENT" -le 241 ] || fail "rate limit never applied in 241 requests"
eq "$(api protocol/deployment >/dev/null; curl -sS -o /dev/null -w '%{http_code}' -H 'x-forwarded-for: 198.51.100.4' "$WEB/api/v1/protocol/deployment")" 200 "other clients unaffected"
# A client that says it is a browser's prefetch gets no way around the limit.
eq "$(curl -sS -D - -o /dev/null -H 'purpose: prefetch' -H 'x-forwarded-for: 198.51.100.4' "$WEB/api/v1/protocol/deployment" |
  grep -ci '^ratelimit-remaining:')" 1 "rate limit on a request marked as a prefetch"
pass "API errors are typed with a request ref; CSP with nonce; rate limit 429 after 120/min per client"
# E7: a visitor delivers their own transfer, with no executor running. Operator A restarts
# without its executor; the burn goes through the website's API, signed as Keplr signs; once
# its header is finalized, the website's execute call is sent from the visitor's own
# Sepolia wallet, and the visitor is paid the executor fee.
kill "$PID_A"
wait "$PID_A" 2>/dev/null || true
ROLES_A=${ROLES_A/,executor/}
start_a
wait_for 60 "operator A ready without its executor" curl -sf 127.0.0.1:9201/readyz -o /dev/null
R3=$(printf 'e2e-recipient-3-%s' "$$" | sha256sum | cut -c1-40)
USER_ADDR=$(cast wallet address "$USER_KEY")
USER_BEFORE=$(bal "$USER_ADDR")
ID3=$(cd "$ROOT/frontend" && E2E_MNEMONIC=$(docker exec "$NODE" cat /devnet/node0/user1.key.json | jq -r .mnemonic) \
  node scripts/e2e-burn.ts "$WEB" 198.51.100.7 "0x$R3" 50000000000000000000 500000000000000000) || fail "E7 burn through the website"
api7() { curl -sS -H 'x-forwarded-for: 198.51.100.8' "$WEB/api/v1/$1"; }
e7_indexed() { api7 "tusdc/transfers/$ID3" | jq -e '.direction == "neutron-to-sepolia"' >/dev/null; }
wait_for 60 "E7 burn indexed" e7_indexed
e7_provable() { [ "$(api7 "tusdc/transfers/$ID3" | jq -r .stage)" = provable ]; }
wait_for "$DELIVERY_WAIT" "E7 header finalized" e7_provable
DEL=$(api7 "tusdc/transfers/$ID3/delivery")
eq "$(jq -r .status <<<"$DEL")" ready "E7 delivery status"
eq "$(lc "$(jq -r .to <<<"$DEL")")" "$(lc "$(c .sepolia.contracts.inbox)")" "E7 delivery target"
# The wallet's simulation: the call must succeed before it is sent.
cast call "$(jq -r .to <<<"$DEL")" "$(jq -r .data <<<"$DEL")" --from "$USER_ADDR" --rpc-url "$RPC" >/dev/null || fail "E7 delivery call does not simulate"
cast send "$(jq -r .to <<<"$DEL")" "$(jq -r .data <<<"$DEL")" --rpc-url "$RPC" --private-key "$USER_KEY" >/dev/null || fail "E7 delivery transaction"
[ "$(bal "0x$R3")" = 49500000000000000000 ] || fail "E7 recipient balance"
[ "$(echo "$(bal "$USER_ADDR") - $USER_BEFORE" | bc)" = 500000000000000000 ] || fail "E7 executor fee to the visitor"
[ "$(bal "$VAULT")" = 650000000000000000000 ] || fail "E7 vault balance"
# The page shows the delivery from Sepolia's newest blocks, before the index has it.
e7_live() { [ "$(api7 "tusdc/transfers/$ID3" | jq -r '"\(.stage) \(.executed.final)"')" = "executed false" ]; }
wait_for 20 "E7 delivery shown before finality" e7_live
eq "$(sql "$DB_NAME" "select count(executed_tx) from public.messages where id = '$ID3'")" 0 "E7 delivery not indexed before finality"
executed_by_user() { [ "$(lc "$(api7 "tusdc/transfers/$ID3" | jq -r 'select(.executed.final) | .executed.executor')")" = "$(lc "$USER_ADDR")" ]; }
wait_for "$INDEX_WAIT" "E7 execution indexed with the visitor as executor" executed_by_user
eq "$(api7 "tusdc/transfers/$ID3/delivery" | jq -r .status)" executed "E7 delivery after execution"
pass "E7 self-delivery: burn via the website API, header finalized, execute from the visitor's wallet; recipient 49.5, visitor fee 0.5, vault 650"

# The forged-header demonstration, as a visitor runs it. Requests that must be refused come
# first, while the attacker's service has never reported.
apid() { curl -sS -H 'x-forwarded-for: 198.51.100.13' "$@"; }
ask() { apid -X POST -H 'content-type: application/json' -d '{"token":"XXXX.DUMMY.TOKEN.XXXX"}' "$WEB/api/v1/network/attack"; }
eq "$(ask | jq -r .error.code)" DEMO_UNAVAILABLE "demo with no attacker service"
eq "$(apid -X POST -H 'content-type: application/json' -d '{}' "$WEB/api/v1/network/attack" | jq -r .error.code)" BAD_REQUEST "demo without a token"
# shellcheck disable=SC2030,SC2031
(common; export ADVERSARY_EVM_PRIVATE_KEY=$ADVERSARY_KEY
  exec "$WORK/tessera-adversary" -serve) >"$WORK/adversary-demo.log" 2>&1 &
PID_DEMO=$!
PIDS+=("$PID_DEMO")
demo() { apid "$WEB/api/v1/network/attack" | jq -r "$1"; }
demo_ready() { [ "$(demo '.online and .funded')" = true ]; }
wait_for 30 "demo attacker ready" demo_ready
eq "$(ask | jq -r .queued)" true "demo request"
eq "$(ask | jq -r .error.code)" RATE_LIMITED "second demo request inside the cooldown"
demo_caught() { [ "$(demo .latest.header.status)" = rejected ]; }
wait_for "$W" "demo header rejected inside the window" demo_caught
eq "$(demo '.latest.header.submittedTx == .latest.tx')" true "demo header transaction"
eq "$(demo .latest.header.submitter)" "$(lc "$ADV")" "demo submitter"
case $(demo .latest.header.challenger) in "$(lc "$A_ADDR")" | "$(lc "$B_ADDR")") ;; *) fail "demo challenger" ;; esac
kill "$PID_DEMO"
wait "$PID_DEMO" 2>/dev/null || true
grep -q '"level":"ERROR"' "$WORK/adversary-demo.log" && { cat "$WORK/adversary-demo.log" >&2; fail "demo attacker logged errors"; }
pass "demo: a visitor's forged header was submitted and rejected by a watcher; the next request has to wait"

# E3 again, with vote values no validator can sign. The contract accepts them, so the
# watchers must check and challenge them like any others.
for v in "-vote-time 18446744073709551615" "-vote-time 300000000000" "-vote-round 4294967295"; do
  # shellcheck disable=SC2030,SC2031,SC2086 # $v is a flag and its value
  (common; ADVERSARY_EVM_PRIVATE_KEY=$ADVERSARY_KEY "$WORK/tessera-adversary" -wait "$((W - 5))s" $v) >"$WORK/adversary-values.log" 2>&1 ||
    { cat "$WORK/adversary-values.log" >&2; fail "E3 forged header with $v not rejected inside the window"; }
done
pass "E3 forged headers with vote times and rounds no validator can sign: all rejected by a watcher"

if grep -q '"level":"error"' "$WORK/web.log"; then
  grep '"level":"error"' "$WORK/web.log" | head -5 >&2
  fail "website logged errors"
fi
pass "no website errors"

# E2E_RELAYER_IMAGE=<tag>: the relayer image runs as a third, bonded watcher on the same
# chains and index, from an env file laid out as the onboarding guide writes it. The key
# reaches the container from this shell's environment, never from a file.
if [ -n "${E2E_RELAYER_IMAGE:-}" ]; then
  C_KEY=${KEYS[5]}
  C_ADDR=$(cast wallet address "$C_KEY")
  cast send "$BONDS" "deposit()" --value 1ether --rpc-url "$RPC" --private-key "$C_KEY" >/dev/null
  C_ENV=$WORK/operator-c.env
  cat >"$C_ENV" <<ENV
TESSERA_ENV=devnet
TESSERA_NETWORK=$NETWORK
TESSERA_DEPLOYMENTS_DIR=./deployments
TESSERA_OPERATOR=operator-c
TESSERA_POLL_INTERVAL=2s
TESSERA_HTTP_ADDR=127.0.0.1:9090
SEPOLIA_RPC_URL=$RPC
NEUTRON_RPC_URL=http://127.0.0.1:26657
TESSERA_REPORT_URL=$WEB
ENV
  C_NAME=tessera-e2e-operator-c-$$
  # The two in-image paths override the file, as the image's own documentation says to.
  # shellcheck disable=SC2030,SC2031
  (export RELAYER_EVM_PRIVATE_KEY=$C_KEY TESSERA_DATABASE_URL="postgres://tessera_relayer:$DB_PASS@$DB_HOST/$DB_NAME?sslmode=disable"
    docker run -d --name "$C_NAME" --network host --env-file "$C_ENV" \
      -e RELAYER_EVM_PRIVATE_KEY -e TESSERA_DATABASE_URL -e TESSERA_HTTP_ADDR=127.0.0.1:9203 \
      -e TESSERA_DEPLOYMENTS_DIR=/etc/tessera/deployments -v "$ROOT/deployments:/etc/tessera/deployments:ro" \
      "$E2E_RELAYER_IMAGE" run --roles watcher >/dev/null) || fail "relayer image did not start"
  healthy() { [ "$(docker inspect -f '{{.State.Health.Status}}' "$C_NAME" 2>/dev/null)" = healthy ]; }
  wait_for 150 "relayer container healthy" healthy
  eq "$(curl -sS -o /dev/null -w '%{http_code}' http://127.0.0.1:9203/readyz)" 200 "relayer container ready"
  listed() { [ "$(api network/relayers | jq -r --arg a "$(lc "$C_ADDR")" '.relayers[] | select(.evmAddress == $a) | .operator')" = operator-c ]; }
  wait_for 90 "operator C's signed report accepted" listed
  [ "$(docker inspect -f '{{.Config.User}}' "$C_NAME")" = 10001:10001 ] || fail "relayer container runs as root"
  docker logs "$C_NAME" 2>&1 | grep -q '"level":"ERROR"' && { docker logs "$C_NAME" 2>&1 | tail -5 >&2; fail "relayer container logged errors"; }
  pass "relayer image: healthy, ready, non-root, signed report accepted as operator-c"
fi

# E2E_BENCH_TRANSFERS=N (make bench-latency-devnet): N more Neutron -> Sepolia transfers with
# every role running, one at a time, each paid before the next is sent, so no header serves two.
# One JSON line per transfer goes to E2E_BENCH_OUT: the website's record of it (stages with
# their block times), the receipts' gas of every transaction, and the wall clock from the
# burn's broadcast to the recipient's balance changing on Sepolia (polled every 0.25 s).
if [ "${E2E_BENCH_TRANSFERS:-0}" -gt 0 ]; then
  : "${E2E_BENCH_OUT:?set E2E_BENCH_OUT to the output file}"
  kill "$PID_A"
  wait "$PID_A" 2>/dev/null || true
  ROLES_A=$ROLES_A,executor
  start_a
  wait_for 60 "operator A ready with its executor" curl -sf 127.0.0.1:9201/readyz -o /dev/null
  AMOUNT=1000000000000000000 FEE=10000000000000000 # 1 tUSDC, 1% fee
  apib() { curl -sS -H 'x-forwarded-for: 198.51.100.9' "$WEB/api/v1/$1"; }
  : >"$E2E_BENCH_OUT.part"
  for i in $(seq "$E2E_BENCH_TRANSFERS"); do
    R=$(printf 'bench-%s-%s' "$$" "$i" | sha256sum | cut -c1-40)
    START=$EPOCHREALTIME DEADLINE=$((EPOCHSECONDS + DELIVERY_WAIT))
    HASH=$(nd tx wasm execute "$MINT" "$(jq -nc --arg r "$R" --arg f "$FEE" '{burn:{recipient:$r, fee:$f}}')" \
      --amount "$AMOUNT$DENOM" --from user1 "${KR[@]}" "${TXF[@]}" 2>/dev/null | jq -r .txhash)
    committed() { BURN=$(apib "tusdc/neutron/txs/$HASH") && [ "$(jq -r .status <<<"$BURN")" = committed ]; }
    wait_for 30 "bench $i burn committed" committed
    until [ "$(bal "0x$R")" = $((AMOUNT - FEE)) ]; do
      [ "$EPOCHSECONDS" -le "$DEADLINE" ] || fail "bench $i recipient not paid within ${DELIVERY_WAIT}s"
      sleep 0.25
    done
    PAID=$EPOCHREALTIME
    jq -nc --argjson i "$i" --arg id "$(jq -r .messageId <<<"$BURN")" --arg h "$HASH" --arg s "$START" --arg p "$PAID" \
      '{i:$i, id:$id, burn_tx:$h, wall:{broadcast:($s|tonumber), paid:($p|tonumber)}}' >>"$E2E_BENCH_OUT.part"
    echo "bench $i/$E2E_BENCH_TRANSFERS paid" >&2
  done
  LAST=$(tail -1 "$E2E_BENCH_OUT.part" | jq -r .id)
  last_indexed() { [ "$(apib "tusdc/transfers/$LAST" | jq -r .stage)" = executed ]; }
  wait_for "$INDEX_WAIT" "bench transfers indexed" last_indexed
  # cast prints receipt quantities as 0x-hex.
  receipt() {
    cast receipt "$1" --rpc-url "$RPC" --json | jq -c 'def num: ltrimstr("0x") | explode
      | reduce .[] as $c (0; . * 16 + (if $c >= 97 then $c - 87 else $c - 48 end));
      {gas_used:(.gasUsed|num), effective_gas_price:(.effectiveGasPrice|num), block:(.blockNumber|num)}'
  }
  : >"$E2E_BENCH_OUT"
  while read -r line; do
    T=$(apib "tusdc/transfers/$(jq -r .id <<<"$line")")
    [ "$(jq -r .stage <<<"$T")" = executed ] || fail "bench transfer not executed in the index: $T"
    BTX=$(nd q tx "$(jq -r .burn_tx <<<"$line")" -o json)
    jq -nc --argjson l "$line" --argjson t "$T" --argjson burn "$(jq -c '{gas_used:(.gas_used|tonumber), gas_wanted:(.gas_wanted|tonumber), height:(.height|tonumber)}' <<<"$BTX")" \
      --argjson submit "$(receipt "$(jq -r .proof.submitted.tx <<<"$T")")" \
      --argjson finalize "$(receipt "$(jq -r .proof.finalized.tx <<<"$T")")" \
      --argjson execute "$(receipt "$(jq -r .executed.tx <<<"$T")")" \
      '$l + {transfer:$t, receipts:{burn:$burn, submitHeader:$submit, finalize:$finalize, execute:$execute}}' >>"$E2E_BENCH_OUT"
  done <"$E2E_BENCH_OUT.part"
  rm -f "$E2E_BENCH_OUT.part"
  pass "bench: $E2E_BENCH_TRANSFERS transfers recorded in $E2E_BENCH_OUT (W=${W}s)"
fi

# E12: the case one honest watcher prevents, and the way back from it.
if [ "${E2E_BENCH_TRANSFERS:-0}" -eq 0 ]; then
  kill "$PID_A" "$PID_B"
  wait "$PID_A" "$PID_B" 2>/dev/null || true
  [ -n "${C_NAME:-}" ] && docker rm -f "$C_NAME" >/dev/null 2>&1
  FALSE_HASH=$(cast keccak "e2e forged state $$")
  (common; ADVERSARY_EVM_PRIVATE_KEY=$ADVERSARY_KEY "$WORK/tessera-adversary" -app-hash "$FALSE_HASH") >"$WORK/adversary-e12.log" 2>&1 ||
    { cat "$WORK/adversary-e12.log" >&2; fail "E12 forged header not submitted"; }
  FORGED=$(grep '"forged header submitted"' "$WORK/adversary-e12.log")
  FORGED_ID=$(jq -r .pending_id <<<"$FORGED") FORGED_H=$(jq -r .height <<<"$FORGED")
  forged_final() {
    cast send "$LC" "finalize(bytes32)" "$FORGED_ID" --rpc-url "$RPC" --private-key "$ADVERSARY_KEY" >/dev/null 2>&1
  }
  wait_for $((W + 30)) "E12 unwatched forged header finalized" forged_final
  eq "$(cast call "$LC" "finalizedAppHash(uint64)(bytes32)" "$FORGED_H" --rpc-url "$RPC")" "$FALSE_HASH" "E12 forged state"

  start_b
  reported_b() { grep '"the light client finalized a state Neutron never had' "$WORK/operator-b.log" | grep -q "\"height\":$FORGED_H,"; }
  wait_for 30 "E12 watcher reports the forged state" reported_b
  curl -s 127.0.0.1:9202/metrics | grep -q 'tessera_role_alerts_total{alert="state_mismatch",role="watcher"}' || fail "E12 state_mismatch alert"

  # The deployer is both guardian and owner here.
  cast send "$LC" "freeze()" --rpc-url "$RPC" --private-key "$DEPLOYER_KEY" >/dev/null
  cast call "$LC" "finalizedAppHash(uint64)(bytes32)" "$FORGED_H" --rpc-url "$RPC" >/dev/null 2>&1 && fail "E12 frozen client still serves states"
  api12() { curl -sS -H 'x-forwarded-for: 198.51.100.12' "$WEB/api/v1/$1"; }
  shown_frozen() { [ "$(api12 network/overview | jq -r .params.lightClient.frozen)" = true ]; }
  wait_for 60 "E12 website shows the freeze" shown_frozen

  # Recover from a real header, read as deploy.sh reads the first one.
  TRUSTED=$(($(curl -sf http://127.0.0.1:26657/status | jq -r .result.sync_info.latest_block_height) - 1))
  H=$(curl -sf "http://127.0.0.1:26657/commit?height=$TRUSTED" | jq .result.signed_header.header)
  STATE="(0x$(jq -r .app_hash <<<"$H"),0x$(jq -r .validators_hash <<<"$H"),0x$(jq -r .next_validators_hash <<<"$H"),$(date -d "$(jq -r .time <<<"$H")" +%s%N))"
  cast send "$LC" "recover(uint64,(bytes32,bytes32,bytes32,uint64))" "$TRUSTED" "$STATE" --rpc-url "$RPC" --private-key "$DEPLOYER_KEY" >/dev/null
  cast call "$LC" "finalizedAppHash(uint64)(bytes32)" "$FORGED_H" --rpc-url "$RPC" >/dev/null 2>&1 && fail "E12 forged state survived the recovery"

  case ,$ROLES_A, in *,executor,*) ;; *) ROLES_A=$ROLES_A,executor ;; esac
  start_a
  wait_for 60 "operators ready after the recovery" ready
  R4=$(printf 'e2e-recipient-4-%s' "$$" | sha256sum | cut -c1-40)
  burn "$R4" 100000000000000000000 1000000000000000000
  wait_for "$DELIVERY_WAIT" "E12 recipient paid after the recovery" paid "$R4" 99000000000000000000
  dropped() { [ "$(sql "$DB_NAME" "select superseded from public.tm_headers where pending_id = '$FORGED_ID'")" = t ]; }
  wait_for "$INDEX_WAIT" "E12 index marks the forged header as dropped" dropped
  pass "E12 missed forgery at height $FORGED_H: reported by a watcher, frozen, recovered at $TRUSTED, forged state gone, next transfer delivered"
fi

# E2E_HOLD_SECONDS keeps the chains, operators and website running after the checks, to
# look at the website against real data; cleanup runs when it ends or on Ctrl-C.
if [ "${E2E_HOLD_SECONDS:-0}" -gt 0 ]; then
  echo "holding for ${E2E_HOLD_SECONDS}s: website $WEB" >&2
  sleep "$E2E_HOLD_SECONDS"
fi

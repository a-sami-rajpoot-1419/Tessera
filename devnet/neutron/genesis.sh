#!/usr/bin/env bash
# Builds a fresh 4-validator Neutron genesis into $DEVNET_DIR (bind-mounted).
# Runs inside the tessera/neutrond image. Keys are generated per run with the
# test keyring and stay in the local, gitignored data directory: they guard
# nothing but a throwaway local chain.
set -euo pipefail

DEVNET_DIR=${DEVNET_DIR:-/devnet}
CHAIN_ID=${CHAIN_ID:-tessera-local-1}
DENOM=untrn
NUM_VALIDATORS=${NUM_VALIDATORS:-4}
# Short unbonding so trusting-period expiry can be exercised in tests.
UNBONDING_TIME=${UNBONDING_TIME:-1800s}
# Neutron production networks run vote extensions (Slinky oracle); match that.
VOTE_EXTENSIONS_HEIGHT=${VOTE_EXTENSIONS_HEIGHT:-1}

rm -rf "${DEVNET_DIR:?}"/node* "$DEVNET_DIR/accounts.json"
mkdir -p "$DEVNET_DIR"

home() { echo "$DEVNET_DIR/node$1"; }
kr=(--keyring-backend test)

for i in $(seq 0 $((NUM_VALIDATORS - 1))); do
  neutrond init "node$i" --chain-id "$CHAIN_ID" --home "$(home "$i")" >/dev/null 2>&1
  neutrond keys add "val$i" "${kr[@]}" --home "$(home "$i")" --output json > "$(home "$i")/val$i.key.json" 2>&1
done

# Funded non-validator accounts for deployment and relaying, kept in node0's keyring.
H0=$(home 0)
for name in deployer relayer1 relayer2 adversary user1; do
  neutrond keys add "$name" "${kr[@]}" --home "$H0" --output json > "$H0/$name.key.json" 2>&1
done

G0="$H0/config/genesis.json"
for i in $(seq 0 $((NUM_VALIDATORS - 1))); do
  addr=$(neutrond keys show "val$i" -a "${kr[@]}" --home "$(home "$i")")
  neutrond add-genesis-account "$addr" "100000000000000$DENOM" --home "$H0"
done
for name in deployer relayer1 relayer2 adversary user1; do
  addr=$(neutrond keys show "$name" -a "${kr[@]}" --home "$H0")
  neutrond add-genesis-account "$addr" "100000000000000$DENOM" --home "$H0"
done

# Genesis parameters. Neutron requires at least one global minimum gas price.
jq --arg d "$DENOM" --arg ub "$UNBONDING_TIME" --arg ve "$VOTE_EXTENSIONS_HEIGHT" '
  (.. | objects | select(has("bond_denom")) | .bond_denom) |= $d
  | (.. | objects | select(has("mint_denom")) | .mint_denom) |= $d
  | .app_state.staking.params.unbonding_time = $ub
  | .app_state.globalfee.params.minimum_gas_prices = [{"denom": $d, "amount": "0"}]
  | .app_state.feemarket.params.fee_denom = $d
  | .app_state.feemarket.params.min_base_gas_price = "0.0025"
  | .app_state.feemarket.state.base_gas_price = "0.0025"
  | .consensus.params.block.max_gas = "1000000000"
  | .consensus.params.abci.vote_extensions_enable_height = $ve
' "$G0" > "$G0.tmp" && mv "$G0.tmp" "$G0"

for i in $(seq 1 $((NUM_VALIDATORS - 1))); do cp "$G0" "$(home "$i")/config/genesis.json"; done

mkdir -p "$H0/config/gentx"
for i in $(seq 0 $((NUM_VALIDATORS - 1))); do
  neutrond gentx "val$i" "1000000000$DENOM" --chain-id "$CHAIN_ID" "${kr[@]}" \
    --home "$(home "$i")" --output-document "$H0/config/gentx/gentx-$i.json" >/dev/null 2>&1
done
neutrond collect-gentxs --home "$H0" >/dev/null 2>&1
neutrond validate "$G0"

peers=""
for i in $(seq 0 $((NUM_VALIDATORS - 1))); do
  [ "$i" -eq 0 ] || cp "$G0" "$(home "$i")/config/genesis.json"
  id=$(neutrond comet show-node-id --home "$(home "$i")")
  peers="${peers:+$peers,}$id@node$i:26656"
done

for i in $(seq 0 $((NUM_VALIDATORS - 1))); do
  c="$(home "$i")/config/config.toml"; a="$(home "$i")/config/app.toml"
  sed -i \
    -e 's/^timeout_commit = .*/timeout_commit = "1s"/' \
    -e 's/^timeout_propose = .*/timeout_propose = "1s"/' \
    -e 's#^laddr = "tcp://127.0.0.1:26657"#laddr = "tcp://0.0.0.0:26657"#' \
    -e "s#^persistent_peers = .*#persistent_peers = \"$peers\"#" \
    -e 's/^addr_book_strict = .*/addr_book_strict = false/' \
    -e 's/^allow_duplicate_ip = .*/allow_duplicate_ip = true/' \
    -e 's/^cors_allowed_origins = .*/cors_allowed_origins = ["*"]/' "$c"
  # Enable only the REST API section ([api] enable = false is its first "enable" line).
  sed -i -e "s/^minimum-gas-prices = .*/minimum-gas-prices = \"0.0025$DENOM\"/" \
    -e '/^\[api\]/,/^\[/ s/^enable = false/enable = true/' \
    -e '/^\[api\]/,/^\[/ s#^address = .*#address = "tcp://0.0.0.0:1317"#' \
    -e '/^\[grpc\]/,/^\[/ s#^address = .*#address = "0.0.0.0:9090"#' \
    -e '/^\[oracle\]/,/^\[/ s/^enabled = .*/enabled = "false"/' "$a"
  # No Slinky sidecar locally: with the oracle client off, validators return
  # empty vote extensions at once instead of waiting for a timeout.
done

# Public account list (addresses only) for tools; mnemonics stay in the key files.
{
  echo '{'
  echo "  \"chain_id\": \"$CHAIN_ID\","
  echo "  \"denom\": \"$DENOM\","
  echo '  "accounts": {'
  first=1
  for name in deployer relayer1 relayer2 adversary user1; do
    addr=$(neutrond keys show "$name" -a "${kr[@]}" --home "$H0")
    [ $first -eq 1 ] || echo ','
    printf '    "%s": "%s"' "$name" "$addr"; first=0
  done
  echo; echo '  }'; echo '}'
} > "$DEVNET_DIR/accounts.json"

echo "genesis ready: $NUM_VALIDATORS validators, chain $CHAIN_ID"

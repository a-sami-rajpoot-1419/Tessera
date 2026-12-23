.PHONY: abi abi-check setup build test test-db test-db-down lint audit audit-contracts wasm vectors fixtures-e2e fixtures-sepolia bench-gas bench-eth-light-client bench-latency-devnet bench-report bench-report-check docs docs-check e2e devnet-image devnet-up devnet-down devnet-status

# Pinned CosmWasm optimizer (rustc 1.86); see docs/research/spikes.md.
OPTIMIZER := cosmwasm/optimizer@sha256:7e0b9229c1a4118d0c9a2af2e7f5d95a91f264c26a2ce5681c779926e74d7f85
OPTIMIZER_CACHE ?= $(HOME)/.cache/tessera-optimizer
WASM_CAPABILITIES := iterator,staking,stargate,neutron,cosmwasm_1_1,cosmwasm_1_2,cosmwasm_1_3,cosmwasm_1_4,cosmwasm_2_0,cosmwasm_2_1,cosmwasm_2_2

# Same pinned analyzer versions as CI.
STATICCHECK := go run honnef.co/go/tools/cmd/staticcheck@v0.8.2
GOVULNCHECK := go run golang.org/x/vuln/cmd/govulncheck@v1.11.0

setup:
	cd frontend && pnpm install --frozen-lockfile
	cd relayer && go mod download
	cd tools && go mod download
	git submodule update --init --recursive

build:
	@echo "── contracts-evm ──"
	cd contracts-evm && forge build --sizes
	@echo "── contracts-cosmwasm ──"
	cd contracts-cosmwasm && cargo build --workspace
	cd contracts-cosmwasm && cargo check --target wasm32-unknown-unknown --workspace
	@echo "── go ──"
	cd relayer && go build ./...
	cd tools && go build ./...
	@echo "── frontend ──"
	cd frontend && pnpm build

# Disposable local Postgres for the relayer's database tests (same as CI).
TEST_DATABASE_URL ?= postgres://postgres@127.0.0.1:55432/postgres?sslmode=disable

test-db:
	@docker inspect tessera-test-db >/dev/null 2>&1 || docker run -d --rm --name tessera-test-db \
		-e POSTGRES_HOST_AUTH_METHOD=trust -p 127.0.0.1:55432:5432 \
		postgres:17-alpine@sha256:84962f84a57fd2e6333de040999ad81cb6497e10bbf428579955fec06c5db325
	@until docker exec tessera-test-db pg_isready -U postgres >/dev/null 2>&1; do sleep 1; done

test-db-down:
	-docker stop tessera-test-db

test: test-db
	@echo "── contracts-evm ──"
	cd contracts-evm && FORGE_SNAPSHOT_CHECK=true forge test
	@echo "── contracts-cosmwasm ──"
	cd contracts-cosmwasm && cargo test --workspace
	@echo "── go ──"
	cd relayer && TESSERA_TEST_DATABASE_URL=$(TEST_DATABASE_URL) go test -race -count=1 ./...
	cd tools && go test -race -count=1 ./...

# Contract ABIs the relayer and the website call and decode, generated from the contracts so
# none of them can drift.
CONTRACT_ABI_DIR := relayer/internal/contracts/abi
FRONTEND_ABI_DIR := frontend/lib/abi
CONTRACT_ABI_NAMES := TesseraOutbox TesseraInbox TendermintLightClient BondManager BridgeVault TUSDC

abi:
	@mkdir -p $(CONTRACT_ABI_DIR) $(FRONTEND_ABI_DIR)
	@for c in $(CONTRACT_ABI_NAMES); do \
	  (cd contracts-evm && forge inspect $$c abi --json) | python3 scripts/abi-json.py > $(CONTRACT_ABI_DIR)/$$c.json || exit 1; \
	  python3 scripts/abi-ts.py $$c < $(CONTRACT_ABI_DIR)/$$c.json > $(FRONTEND_ABI_DIR)/$$c.ts || exit 1; \
	done

abi-check: abi
	git diff --exit-code -- $(CONTRACT_ABI_DIR) $(FRONTEND_ABI_DIR)
	test -z "$$(git ls-files --others --exclude-standard -- $(CONTRACT_ABI_DIR) $(FRONTEND_ABI_DIR))"

# Same gates as CI: any warning fails.
lint: abi-check
	cd contracts-evm && forge fmt --check
	# Snapshot from a full build (as CI does): the bytecode depends on which sources share the compiler run.
	cd contracts-evm && forge build && forge snapshot --check
	cd contracts-cosmwasm && cargo fmt --all -- --check
	cd contracts-cosmwasm && cargo clippy --all-targets -- -D warnings
	cd relayer && test -z "$$(gofmt -l .)" && go vet ./... && $(STATICCHECK) ./...
	cd tools && test -z "$$(gofmt -l .)" && go vet ./... && $(STATICCHECK) ./...
	cd frontend && pnpm lint
	cd frontend && pnpm typecheck
	cd frontend && pnpm check:diagrams
	python3 benchmarks/report.py --check
	python3 scripts/docs.py --check

# Dependency, secret and contract audit. Findings and their triage are in
# docs/security-review.md.
audit: audit-contracts
	cd contracts-cosmwasm && cargo audit
	cd relayer && $(GOVULNCHECK) ./...
	cd tools && $(GOVULNCHECK) ./...
	cd frontend && pnpm audit
	gitleaks git --no-banner --redact .

# Contract audit pipeline. Needs slither 0.11.6, aderyn 0.6.8, semgrep,
# halmos 0.3.3, echidna 2.3.3, medusa 1.5.1, cosmwasm-check 3.0.12 and Docker.
audit-contracts: wasm
	cd contracts-evm && slither . --config-file slither.config.json
	cd contracts-evm && aderyn . --src src -o cache/aderyn.md
	cd contracts-evm && semgrep scan --config p/smart-contracts --metrics=off --quiet src
	cd contracts-evm && forge coverage --no-match-coverage 'test/|lib/' --report summary
	# halmos cannot run forge's dynamically linked test builds (`new` becomes vm.deployCode).
	cd contracts-evm && FOUNDRY_DYNAMIC_TEST_LINKING=false halmos --match-contract SymbolicProperties --solver-timeout-assertion 0
	cd contracts-evm && echidna . --contract VaultFuzz --config echidna.yaml
	cd contracts-evm && echidna . --contract BondFuzz --config echidna-bonds.yaml
	cd contracts-evm && medusa fuzz --config medusa.json
	cosmwasm-check --available-capabilities $(WASM_CAPABILITIES) contracts-cosmwasm/artifacts/*.wasm

# Reproducible contract builds; checksums land in contracts-cosmwasm/artifacts/checksums.txt.
wasm:
	mkdir -p $(OPTIMIZER_CACHE)/cargo $(OPTIMIZER_CACHE)/target
	docker run --rm -u "$$(id -u):$$(id -g)" -e HOME=/tmp -e CARGO_HOME=/tmp/cargo \
		-v $(CURDIR)/contracts-cosmwasm:/code -v $(OPTIMIZER_CACHE)/cargo:/tmp/cargo \
		-v $(OPTIMIZER_CACHE)/target:/target $(OPTIMIZER)

# Relayer end to end on real chains: the Neutron devnet, anvil, the real contracts and two
# operators (scripts/devnet/e2e.sh). Set SEPOLIA_BEACON_URL to include the eth-updater.
e2e: wasm test-db
	scripts/devnet/e2e.sh

# Regenerate the cross-language vectors; CI fails if they drift.
vectors:
	cd tools && go run ./fixturegen vectors -out ../test-vectors
	cd tools && go run ./fixturegen lc-synthetic -out ../contracts-evm/test/fixtures/comet

# Re-record the real-chain end-to-end fixtures (devnet up; anvil and cast on PATH).
fixtures-e2e: wasm
	scripts/fixtures/neutron-burn-proof.sh contracts-evm/test/fixtures/e2e/neutron-burn.json
	scripts/fixtures/anvil-lock-proof.sh contracts-cosmwasm/contracts/bridge-mint/tests/fixtures/anvil-lock.json

# Re-record the real Sepolia light-client fixture. Needs a beacon API with the
# light-client endpoints and an execution RPC that serves eth_getProof for recent
# blocks: make fixtures-sepolia SEPOLIA_BEACON=<url> SEPOLIA_RPC=<url>
# The proven storage slot is slot 0 (the token name) of Sepolia WETH, a stable public contract.
fixtures-sepolia:
	@test -n "$(SEPOLIA_BEACON)" && test -n "$(SEPOLIA_RPC)" || { echo "set SEPOLIA_BEACON and SEPOLIA_RPC" >&2; exit 1; }
	cd tools && go run ./fixturegen ethlc -beacon $(SEPOLIA_BEACON) -rpc $(SEPOLIA_RPC) \
		-address 0xfFf9976782d46CC05630D1f6eBAb18b2324d6B14 \
		-slot 0x0000000000000000000000000000000000000000000000000000000000000000 \
		-out ../contracts-cosmwasm/contracts/eth-light-client/tests/fixtures/sepolia.json

# ── Benchmarks (BENCHMARKS.md) ─────────────────────────────────────────────
# Each run refuses uncommitted changes and writes raw data with its provenance to
# benchmarks/data/<UTC date>/; make bench-report turns benchmarks/data into the tables,
# charts and the website's summary.
BENCH_DIR ?= benchmarks/data/$(shell date -u +%Y-%m-%d)
BENCH_WINDOW ?= 60
BENCH_TRANSFERS ?= 30

# Sepolia-side gas per operation (Foundry, checked against anvil receipts).
bench-gas:
	scripts/bench/gas-evm.sh $(BENCH_DIR)

# Gas of the eth-light-client on the local Neutron devnet, with the recorded Sepolia data.
bench-eth-light-client: wasm
	scripts/bench/require-clean.sh
	scripts/devnet/eth-light-client-gas.sh $(BENCH_DIR)/eth-light-client-gas.json

# Neutron -> Sepolia latency on the devnet:
#   make bench-latency-devnet BENCH_WINDOW=60 BENCH_TRANSFERS=30
bench-latency-devnet: wasm test-db
	scripts/bench/latency-devnet.sh $(BENCH_WINDOW) $(BENCH_TRANSFERS) $(BENCH_DIR)

bench-report:
	python3 benchmarks/report.py

# CI: the committed tables, charts and website summary match benchmarks/data.
bench-report-check:
	python3 benchmarks/report.py --check

# ── Documentation ──────────────────────────────────────────────────────────
# Fill in the figures, tables and diagrams in the docs, and write versions.txt and the
# website's docs pages (frontend/data/docs.json).
docs: bench-report
	python3 scripts/docs.py

docs-check:
	python3 scripts/docs.py --check

# ── Local devnet ────────────────────────────────────────────────────────────
# To start over from a fresh genesis: run make devnet-down, delete
# devnet/neutron/.data yourself, then run make devnet-up.
NEUTRON_DIR := devnet/neutron
NEUTRON_IMAGE := tessera/neutrond:v11.1.0
DEVNET_ENV := DEVNET_UID=$(shell id -u) DEVNET_GID=$(shell id -g)

devnet-image:
	docker image inspect $(NEUTRON_IMAGE) >/dev/null 2>&1 || docker build -t $(NEUTRON_IMAGE) $(NEUTRON_DIR)

# Generates a genesis only when none exists, so restarts keep chain state.
devnet-up: devnet-image
	mkdir -p $(NEUTRON_DIR)/.data
	test -f $(NEUTRON_DIR)/.data/node0/config/genesis.json || docker run --rm \
		-u $(shell id -u):$(shell id -g) -e HOME=/tmp \
		-v $(CURDIR)/$(NEUTRON_DIR)/.data:/devnet \
		-v $(CURDIR)/$(NEUTRON_DIR)/genesis.sh:/genesis.sh:ro \
		$(NEUTRON_IMAGE) bash /genesis.sh
	cd $(NEUTRON_DIR) && $(DEVNET_ENV) docker compose up -d
	for i in $$(seq 1 60); do curl -sf http://127.0.0.1:26657/status >/dev/null && break; sleep 1; done
	@$(MAKE) --no-print-directory devnet-status

devnet-status:
	@curl -sf http://127.0.0.1:26657/status \
		| jq -r '"neutron: chain=" + .result.node_info.network + " height=" + .result.sync_info.latest_block_height'

devnet-down:
	cd $(NEUTRON_DIR) && $(DEVNET_ENV) docker compose down

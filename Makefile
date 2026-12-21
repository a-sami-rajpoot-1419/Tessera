.PHONY: setup build test lint audit devnet-image devnet-up devnet-down devnet-status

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

test:
	@echo "── contracts-evm ──"
	cd contracts-evm && forge test
	@echo "── contracts-cosmwasm ──"
	cd contracts-cosmwasm && cargo test --workspace
	@echo "── go ──"
	cd relayer && go test -race -count=1 ./...
	cd tools && go test -race -count=1 ./...

# Same gates as CI: any warning fails.
lint:
	cd contracts-evm && forge fmt --check
	cd contracts-evm && forge snapshot --check
	cd contracts-cosmwasm && cargo fmt --all -- --check
	cd contracts-cosmwasm && cargo clippy --all-targets -- -D warnings
	cd relayer && test -z "$$(gofmt -l .)" && go vet ./... && $(STATICCHECK) ./...
	cd tools && test -z "$$(gofmt -l .)" && go vet ./... && $(STATICCHECK) ./...
	cd frontend && pnpm lint
	cd frontend && pnpm typecheck
	cd frontend && pnpm check:diagrams

# Dependency and secret audit. The contract audit pipeline (slither, aderyn,
# semgrep, halmos, echidna, medusa) is added with the v2 contracts.
audit:
	cd contracts-cosmwasm && cargo audit
	cd relayer && $(GOVULNCHECK) ./...
	cd tools && $(GOVULNCHECK) ./...
	cd frontend && pnpm audit
	gitleaks git --no-banner --redact .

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

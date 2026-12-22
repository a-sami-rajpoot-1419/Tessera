# Tessera

A cross-chain message bridge between an EVM chain (Sepolia) and a CosmWasm chain (Neutron), with **tUSDC** transfers as its first application.

> **Status: v2 in development.** v1 was a bonded-relayer prototype on Sepolia and Neutron pion-1. Its testnet deployment is retired (addresses kept in [`deployments/v1.json`](deployments/v1.json)), and v2 will be deployed fresh.

## What v2 adds

v2 adds on-chain light clients in both directions, so each chain verifies messages against the other chain's own consensus:

| Direction | How a message is verified |
|---|---|
| Sepolia → Neutron | A CosmWasm **Ethereum sync-committee light client** verifies the committee's BLS signature directly (CosmWasm BLS12-381 host functions), then the message is proven with an Ethereum **storage proof (MPT)** against the finalized state root. |
| Neutron → Sepolia | An **optimistic Tendermint light client** on Sepolia. Bonded relayers submit headers. Validator signatures are accepted after a challenge window unless someone proves **one** Ed25519 signature invalid on-chain, which slashes the submitter (50% to the challenger, 50% burned). The message is then proven with an **ICS23/IAVL storage proof** against the finalized app hash. |

Relaying, light-client updates and message execution are permissionless: anyone, including the user, can deliver a message. Performance numbers will be published only with a reproducible method and raw data, once they have been measured.

## Repository layout

```
contracts-evm/       Solidity contracts (Foundry)
contracts-cosmwasm/  Rust CosmWasm contracts
relayer/             Go relayer
frontend/            Next.js app
tools/               Fixture generator and research spikes (Go, CosmWasm probes)
devnet/              Local 4-validator Neutron network (Docker)
supabase/            Database migrations
docs/                Documentation (v1 pages, being rewritten for v2) and research notes
deployments/         Deployment records
```

## Building and testing

```bash
make setup   # install dependencies and submodules
make build   # forge, cargo (native and wasm), go, next build
make test    # forge test, cargo test, go test -race
make lint    # formatters, clippy, vet, staticcheck, eslint, tsc, gas snapshot
make audit   # contract audit (below), cargo audit, govulncheck, pnpm audit, gitleaks
make wasm    # reproducible CosmWasm build with the pinned optimizer (checksums in artifacts/)
make vectors # regenerate the cross-language test vectors (CI fails on drift)
```

`make audit-contracts` runs slither, aderyn, semgrep, forge coverage, halmos, echidna, medusa and cosmwasm-check. The findings and how each was resolved are in [docs/security-review.md](docs/security-review.md). `make fixtures-e2e` re-records the real-chain fixtures: a burn on the devnet proven to Sepolia, and a lock on anvil proven to Neutron. `make fixtures-sepolia` re-records the real Sepolia light-client data (bootstrap, a committee rotation, a finality update, execution headers and a storage proof), and `make bench-eth-light-client` measures the Neutron light client's gas on the devnet.

Requirements: Foundry, Rust 1.100 with the `wasm32-unknown-unknown` target, Go 1.26 or later, Node 24 with pnpm 10, and Docker for the devnet and the optimizer. Copy `.env.example` to `.env` for anything that talks to a network; never commit `.env`.

## Local devnet

```bash
make devnet-up      # build neutrond v11.1.0 (first run only), create genesis, start 4 validators
make devnet-status  # chain id and height
make devnet-down    # stop; chain state is kept in devnet/neutron/.data
```

The network listens on 127.0.0.1 only: RPC on 26657, REST on 1317, gRPC on 9090. Funded test accounts (`deployer`, `relayer1`, `relayer2`, `adversary`, `user1`) are generated fresh for each genesis and listed in `devnet/neutron/.data/accounts.json`. They are throwaway keys for this local chain only.

The v2 protocol is specified in [SPEC.md](SPEC.md), with its [threat model](docs/threat-model.md), [design decisions](docs/adr/README.md) and [documentation index](docs/README.md). Research findings that the v2 design depends on, with the commands that reproduce them, are in [docs/research/spikes.md](docs/research/spikes.md).

## License

[Apache-2.0](LICENSE)

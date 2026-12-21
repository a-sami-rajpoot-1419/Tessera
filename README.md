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
supabase/            Database migrations
docs/                Documentation (v1 pages, being rewritten for v2)
deployments/         Deployment records
```

## Building and testing

```bash
make build   # forge build, cargo build, go build, next build
make test    # forge test, cargo test, go test -race, tsc
make lint
```

Requirements: Foundry, Rust (with the `wasm32-unknown-unknown` target), Go and pnpm. Copy `.env.example` to `.env` for anything that talks to a network; never commit `.env`.

## License

[Apache-2.0](LICENSE)

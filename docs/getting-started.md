# Getting started

This tutorial runs the whole bridge on your machine: a four-validator Neutron network, a local Ethereum chain, the contracts, two relayer operators, the database and the website. At the end you will have moved tokens from Neutron to the Ethereum side, and watched a forged header get caught.

Nothing here uses a public network or real funds.

## 1. Install the tools

| Tool | Version used in CI |
|---|---|
| [Foundry](https://getfoundry.sh/) (forge, cast, anvil) | <!-- v:foundry_version -->v1.10.1<!-- /v --> |
| [Rust](https://rustup.rs/), with the `wasm32-unknown-unknown` target | <!-- v:rust_version -->1.100.1<!-- /v --> |
| [Go](https://go.dev/dl/) | <!-- v:go_version -->1.27.5<!-- /v --> |
| [Node.js](https://nodejs.org/) | <!-- v:node_version -->26<!-- /v --> |
| [pnpm](https://pnpm.io/) | <!-- v:pnpm_version -->12.30.1<!-- /v --> |

You also need Docker, `jq`, `curl`, `bc`, `openssl` and `make`. The scripts are written for Linux.

## 2. Get the code

```bash
git clone --recurse-submodules https://github.com/a-sami-rajpoot-1419/Tessera.git
```

```bash
cd Tessera && make setup
```

## 3. Start the Neutron network

```bash
make devnet-up
```

The first run builds the Neutron node from source, which takes a while. Later runs start in seconds. When it is ready, it prints the chain ID and height:

```
neutron: chain=tessera-local-1 height=…
```

## 4. Run the bridge

```bash
make e2e
```

This builds the contracts, deploys them to both chains, starts the relayers and the website, and then runs a series of checks. Each one prints a line starting with `PASS`:

| Check | What you are seeing |
|---|---|
| E2 | tUSDC burned on Neutron is released on the Ethereum side. The recipient gets the amount minus the fee, and the relayer gets the fee. |
| E3 | An attacker submits a header with a corrupted signature. A watcher challenges it, and the attacker's bond is slashed. |
| E8 | A relayer is stopped halfway through a transfer and restarted. The transfer still completes exactly once. |
| E7 | A user delivers their own transfer with no executor running. |
| E12 | Every watcher is down, so a forged header becomes final. A restarted watcher reports it, the guardian freezes the light client, the owner recovers it, and the next transfer is delivered. |
| API and pages | The website's figures match what the chains report. |

The run stops at the first failed check and prints where it kept its logs.

## 5. Look around the website

Everything shuts down when the checks finish. To keep it running for 15 minutes:

```bash
E2E_HOLD_SECONDS=900 make e2e
```

Then open `http://127.0.0.1:13000`. The relayer console is at `/network`, and the token app is at `/tusdc`.

## 6. Clean up

```bash
make devnet-down
```

```bash
make test-db-down
```

The Neutron chain's data stays in `devnet/neutron/.data`, so the next start continues from the same height.

## What this run does not show

Transfers from Ethereum to Neutron need Ethereum's beacon chain, which the local setup does not have. In this run, a test key takes the place of the Neutron inbox to mint the first tokens. The real path is covered by tests that use recorded Sepolia data. See [Limitations](limitations.md#not-verified-yet).

## Next

- [Architecture](architecture.md) explains what you just ran.
- [Development](development.md) covers changing the code.

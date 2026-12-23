# Development

How to build, test and change Tessera. To see it run first, follow [Getting started](getting-started.md).

## Where things are

| Folder | Contents |
|---|---|
| `contracts-evm/` | Solidity contracts and tests (Foundry) |
| `contracts-cosmwasm/` | Rust contracts and shared packages |
| `relayer/` | The Go relayer and the database schema |
| `frontend/` | The Next.js website and its API |
| `tools/` | Generators for test vectors and recorded chain data |
| `devnet/` | The local Neutron network |
| `scripts/` | Devnet deployment, end-to-end run, benchmarks, fixtures and docs |
| `test-vectors/` | Inputs and results shared by the Solidity, Rust and Go tests |
| `benchmarks/` | Raw measurements, charts and the report generator |
| `deployments/` | Contract addresses per network |
| `docs/` | These documents |

## Everyday commands

| Command | What it does |
|---|---|
| `make build` | Builds everything |
| `make test` | Contract, relayer and tool tests. Starts a throwaway Postgres in Docker. |
| `make lint` | Formatting, static checks, gas snapshots, and checks for generated files |
| `make wasm` | Builds the CosmWasm contracts reproducibly |
| `make e2e` | Runs the bridge end to end on local chains |
| `make audit` | Contract analyzers, fuzzers and dependency checks |
| `make docs` | Regenerates the tables and figures in these documents |

Website tests run from `frontend/` with `pnpm test`.

## Kinds of tests

- **Unit and fuzz tests** in each language.
- **Shared vectors.** All three languages must produce the same message IDs, storage keys and payloads.
- **Recorded chain data.** Real Neutron headers and proofs, and real Sepolia light-client data.
- **Invariants and symbolic checks** for token conservation, bond accounting and single execution.
- **End to end**, with real contracts, relayers and proofs on local chains.

A test for a bug should fail before the fix.

## Generated files

CI fails if any of these no longer matches its source.

| File | Source | Regenerate with |
|---|---|---|
| Contract ABIs in the relayer and website | The Solidity contracts | `make abi` |
| `test-vectors/` | `tools/fixturegen` | `make vectors` |
| `contracts-evm/snapshots/` and `.gas-snapshot` | The gas tests | `forge test`, `forge snapshot` |
| Tables and charts in `BENCHMARKS.md` | `benchmarks/data` | `make bench-report` |
| Figures in these documents, and the website's copy | Code and benchmark data | `make docs` |

## Changing these documents

The website's docs pages are built from the Markdown files in this folder, so there is one text to edit.

- **Numbers.** A measured or configured number is written between `<!-- v:NAME -->` and `<!-- /v -->`, and `make docs` fills it in. `scripts/docs.py` defines the names.
- **Diagrams.** Sources are in `docs/diagrams/`. `make docs` copies them into the pages that name them.
- **New pages.** Add them to the list in `scripts/docs.py`.

`make docs-check` also verifies links, and that every API route, relayer setting and alert is documented.

## Continuous integration

Every push to `main` and every pull request runs the build, tests, linters, dependency audits, a secret scan and all the checks above. Tools are pinned to exact versions.

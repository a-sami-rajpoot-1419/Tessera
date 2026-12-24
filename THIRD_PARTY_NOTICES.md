# Third-party notices

Tessera's own code is licensed under [Apache-2.0](LICENSE). It builds on the work below, which stays under its own licenses and copyrights.

## In this repository

Git submodules, fetched from their own repositories:

| Component | Used for | License |
|---|---|---|
| [OpenZeppelin Contracts](https://github.com/OpenZeppelin/openzeppelin-contracts) | Token, ownership, pause and reentrancy contracts | MIT |
| [forge-std](https://github.com/foundry-rs/forge-std) | Solidity tests and scripts | MIT or Apache-2.0 |

Test cases in `test-vectors/ed25519.json`, converted to one format. The expected results were produced by CometBFT's verifier:

| Source | License |
|---|---|
| ZIP-215 cases, from the test data of [curve25519-voi](https://github.com/oasisprotocol/curve25519-voi) | BSD-3-Clause |
| [C2SP CCTV `ed25519vectors`](https://github.com/C2SP/CCTV/tree/main/ed25519) | BSD, © 2019 Google LLC, © 2022 Filippo Valsorda |
| [Wycheproof](https://github.com/C2SP/wycheproof) | Apache-2.0 |
| [ed25519-speccheck](https://github.com/novifinancial/ed25519-speccheck) | Apache-2.0 |

Some fixtures are recordings of public chain data from Ethereum Sepolia.

## Main dependencies

Package managers download these when you build. The lock files list every package and version.

| Area | Component | License |
|---|---|---|
| Relayer | [CometBFT](https://github.com/cometbft/cometbft), [ICS23](https://github.com/cosmos/ics23) | Apache-2.0 |
| Relayer | [go-ethereum](https://github.com/ethereum/go-ethereum) library | LGPL-3.0 |
| Relayer | [pgx](https://github.com/jackc/pgx) | MIT |
| CosmWasm contracts | [CosmWasm](https://github.com/CosmWasm/cosmwasm), [cw-storage-plus](https://github.com/CosmWasm/cw-storage-plus) | Apache-2.0 |
| CosmWasm contracts | [RustCrypto hashes](https://github.com/RustCrypto/hashes) | MIT or Apache-2.0 |
| Website | [Next.js](https://github.com/vercel/next.js), [React](https://github.com/facebook/react), [viem](https://github.com/wevm/viem), [Mermaid](https://github.com/mermaid-js/mermaid), [Motion](https://github.com/motiondivision/motion), [Zod](https://github.com/colinhacks/zod) | MIT |
| Website | [CosmJS](https://github.com/cosmos/cosmjs) | Apache-2.0 |
| Website | [Lucide](https://github.com/lucide-icons/lucide) icons | ISC |
| Website | [Instrument Serif](https://github.com/Instrument/instrument-serif) typeface | OFL-1.1 |

If you distribute a compiled relayer, go-ethereum's LGPL terms apply to that library as well.

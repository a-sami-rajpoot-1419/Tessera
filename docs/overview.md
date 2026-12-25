# Overview

Tessera is a cross-chain message bridge between Ethereum Sepolia and Neutron, a CosmWasm chain. Each chain runs a light client of the other, so a message is accepted only after code on the destination chain has checked it against the source chain's own consensus. The first application moves a test token, tUSDC.

Tessera runs on test networks only. It holds no real funds and is not meant for mainnet.

## The problem

A bridge has to answer one question on the destination chain: did this really happen on the source chain? The common ways to answer it differ in who has to be trusted.

| Approach | Who vouches for a message | What it costs |
|---|---|---|
| Committee or multisig | A group of signers chosen by the bridge | Cheap to check. The signers can forge any message together. |
| Zero-knowledge light client | The source chain's validators, through a proof | Small on-chain cost. Proofs must be generated for every update. |
| Light client that checks every signature | The source chain's validators, directly | Simple and strong. On Ethereum, checking Ed25519 signatures is expensive. |
| Optimistic light client | The source chain's validators, plus one honest watcher | Cheap in the normal case. Adds a waiting period. |

Tessera uses a direct light client where the destination chain can afford it, and an optimistic one where it cannot.

## How Tessera answers it

| Direction | Consensus check | Message check |
|---|---|---|
| Sepolia → Neutron | A CosmWasm contract verifies the Ethereum sync committee's BLS signature directly. | A Merkle-Patricia storage proof against the finalized state root |
| Neutron → Sepolia | A Solidity contract checks hashes, validator sets and voting power at once. Signatures are accepted after a challenge window unless someone proves one of them invalid. | An ICS23 storage proof against the finalized app hash |

The second row is optimistic because Ethereum has no built-in Ed25519 check. One verification in Solidity costs <!-- v:ed25519_gas -->530,814<!-- /v --> gas, so a full commit stops fitting in one transaction at <!-- v:full_verify_exceeds -->32<!-- /v --> validators. Proving a single signature wrong always fits. [Light clients](light-clients.md) explains both designs, and [Benchmarks](../BENCHMARKS.md) has the measurements.

<!-- diagram: docs/diagrams/overview.mmd -->
```mermaid
flowchart LR
  subgraph S[Ethereum Sepolia]
    SO[TesseraOutbox]
    SI[TesseraInbox]
    TLC[TendermintLightClient]
    BM[BondManager]
    BV[BridgeVault]
    T[TUSDC]
  end
  subgraph N[Neutron]
    NO[outbox]
    NI[inbox]
    ELC[eth-light-client]
    MINT[bridge-mint]
  end
  BV -- send --> SO
  SO -. "MPT storage proof" .-> NI
  NI -- state_root --> ELC
  NI -- on_message --> MINT
  MINT -- send --> NO
  NO -. "ICS23 proof" .-> SI
  SI -- consensus state --> TLC
  TLC -- lock / slash --> BM
  SI -- onMessage --> BV
  BV -- transfer --> T
```

## What you have to trust

1. **Neutron's validators:** less than one third of the voting power is dishonest.
2. **Ethereum's sync committee:** fewer than two thirds of its members collude.
3. **One watcher:** at least one honest watcher is online and can get a transaction into Sepolia during the challenge window.
4. **The deployment:** the starting checkpoints are correct, and the contract owner's keys are safe.
5. **Nobody else.** Relayers, RPC providers, the database and the website can delay a message or show a wrong number, but they cannot forge a message.

The [threat model](threat-model.md) goes through each assumption and what happens if it fails.

## What is built and what is not

| Part | Status |
|---|---|
| Contracts on both chains, relayer, website | Built and tested |
| Neutron → Sepolia transfer | Runs end to end on local chains and public testnets |
| Sepolia → Neutron transfer | Runs end to end on public testnets. The local network has no beacon chain, so there each step is tested with recorded Sepolia data. |
| Public testnet deployment of v2 | Contracts live, with transfers in both directions ([evidence](demo-evidence.md)). The website is at [tessera-bridge.vercel.app](https://tessera-bridge.vercel.app). |
| External audit | Not done. The project's own review is in the [security review](security-review.md). |

## Where to go next

- **Try it:** [Getting started](getting-started.md) runs the whole bridge on your machine.
- **Understand it:** [Architecture](architecture.md), then [Light clients](light-clients.md) and [Economics](economics.md).
- **Run a relayer:** [Run a relayer](run-a-relayer.md).
- **Look up a format or rule:** the [protocol specification](../SPEC.md).

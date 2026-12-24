# Architecture

This page describes the parts of Tessera and how a message moves through them. Exact formats and checks are in the [specification](../SPEC.md).

## The system and its surroundings

<!-- diagram: docs/diagrams/context.mmd -->
```mermaid
%% C4 level 1: system context
flowchart LR
  user([User with Sepolia and Neutron wallets])
  op([Relayer operators])
  visitor([Website visitor])
  subgraph tessera[Tessera]
    sys[Tessera bridge: contracts on both chains, relayers, website]
  end
  sepolia[(Ethereum Sepolia)]
  neutron[(Neutron)]
  beacon[(Sepolia beacon API)]
  user -- "lock / burn tUSDC, self-relay" --> sys
  visitor -- "watch transfers, trust panel" --> sys
  op -- "run relayer roles, post bonds" --> sys
  sys -- "contracts, txs" --> sepolia
  sys -- "contracts, txs" --> neutron
  sys -- "light-client updates" --> beacon
```

## The parts

<!-- diagram: docs/diagrams/containers.mmd -->
```mermaid
%% C4 level 2: containers
flowchart TB
  subgraph sep[Sepolia]
    outboxE[TesseraOutbox]
    inboxE[TesseraInbox]
    tlc[TendermintLightClient]
    bond[BondManager]
    vault[BridgeVault]
    tusdc[TUSDC]
  end
  subgraph neu[Neutron]
    outboxN[outbox]
    inboxN[inbox]
    elc[eth-light-client]
    mint[bridge-mint]
  end
  subgraph off[Off-chain]
    relayer[Go relayer: header-relay, watcher, eth-updater, executor, indexer]
    db[(Postgres)]
    web[Next.js website]
  end
  vault --> outboxE
  vault --> tusdc
  inboxE --> tlc
  tlc --> bond
  inboxE --> vault
  mint --> outboxN
  inboxN --> elc
  inboxN --> mint
  relayer --> tlc
  relayer --> inboxE
  relayer --> elc
  relayer --> inboxN
  relayer --> db
  web --> db
  web --> sep
  web --> neu
```

### On Sepolia (Solidity)

| Contract | What it does |
|---|---|
| `TesseraOutbox` | Gives each message a nonce and stores its commitment |
| `TesseraInbox` | Verifies the proof of a Neutron message, then calls the destination application once |
| `TendermintLightClient` | Tracks Neutron's headers, with a challenge window for signatures |
| `BondManager` | Holds relayers' ETH bonds, locks them behind pending headers and pays out slashes |
| `BridgeVault` | Locks tUSDC on the way out and releases it on the way back |
| `TUSDC` | The test token, with a public faucet |

### On Neutron (CosmWasm)

| Contract | What it does |
|---|---|
| `outbox` | Gives each message a nonce and stores its commitment |
| `inbox` | Verifies the proof of a Sepolia message, then calls the destination application once |
| `eth-light-client` | Tracks Ethereum's finalized headers through the sync committee |
| `bridge-mint` | Mints wrapped tUSDC on arrival and burns it on departure |

### Off chain

- **Relayer** (Go): one program with five roles. Each role is a loop that any operator can run. See [Run a relayer](run-a-relayer.md).
- **Index** (Postgres): a searchable copy of both chains' events. No contract depends on it. See [Database](database.md).
- **Website** (Next.js): the tUSDC app, the relayer console, the benchmarks and these docs. See [HTTP API](http-api.md).
- **Attack demonstration** (Go, optional): a separate program with its own key and bond that forges a header when a visitor asks. The relayers do not know about it. See [Operations](operations.md#run-the-attack-demonstration).

## Layers

The message layer knows nothing about tokens. An application sends bytes through the outbox and receives bytes from the inbox, together with the chain and application they came from.

```
application      BridgeVault / bridge-mint        what a message means
message layer    outbox / inbox                   identity, single execution
light client     TendermintLightClient /          what the other chain finalized
                 eth-light-client
```

A second application would need one contract on each chain, registered with that chain's outbox. The light clients, inboxes and relayer would not change. Only tUSDC has been built, so this is a design property, not a tested one.

## Neutron → Sepolia

<!-- diagram: docs/diagrams/neutron-to-sepolia.mmd -->
```mermaid
sequenceDiagram
  autonumber
  actor U as User
  participant M as bridge-mint (Neutron)
  participant O as outbox (Neutron)
  participant H as Relayer (header-relay)
  participant W as Watcher
  participant T as TendermintLightClient (Sepolia)
  participant X as Relayer (executor)
  participant I as TesseraInbox (Sepolia)
  participant V as BridgeVault (Sepolia)
  U->>M: Burn(recipient, fee) with funds
  M->>O: Send(payload)
  O-->>O: store 0x01 ‖ id = 0x01
  H->>T: submitHeader(trusted, header H+1, commit, validators), bond locked
  T-->>W: SubmissionPublished log
  W-->>W: verify every signature off-chain
  Note over T: challenge window W
  H->>T: finalize(pendingId), bond unlocked
  X->>I: execute(message, H+1, ICS23 proof from height H)
  I->>T: consensus state at H+1 gives appHash
  I-->>I: verify IAVL then multistore proof, mark executed
  I->>V: onMessage(payload, executor)
  V-->>U: transfer amount - fee
  V-->>X: transfer fee
```

A message sent in Neutron block H is proven against header H + 1, because a CometBFT header carries the state root produced by the block before it.

On local chains with a <!-- v:w60 -->60<!-- /v --> s window, the median time from burn to payment was <!-- v:n2s_total_w60 -->71.5<!-- /v --> s. The window accounts for almost all of it. See [Benchmarks](../BENCHMARKS.md#latency-neutron--sepolia).

## Sepolia → Neutron

<!-- diagram: docs/diagrams/sepolia-to-neutron.mmd -->
```mermaid
sequenceDiagram
  autonumber
  actor U as User
  participant V as BridgeVault (Sepolia)
  participant O as TesseraOutbox (Sepolia)
  participant B as Beacon API
  participant R as Relayer (eth-updater, executor)
  participant L as eth-light-client (Neutron)
  participant I as inbox (Neutron)
  participant M as bridge-mint (Neutron)
  U->>V: lock(amount, fee, recipient)
  V->>O: send(dstDomain, dstApp, payload)
  O-->>O: commitments[id] = 1, emit MessageSent
  Note over B: about two epochs later the block is finalized
  R->>B: finality_update
  R->>L: Update (sync aggregate, BLS verified)
  R->>L: ProveExecutionHeader(rlp) gives stateRoot
  R->>I: Execute(message, block, account_proof, storage_proof)
  I->>L: StateRoot(block)
  I-->>I: verify MPT proofs, mark executed
  I->>M: OnMessage(payload, executor)
  M-->>U: mint amount - fee
  M-->>R: mint fee
```

This direction has no challenge window, but it waits for Ethereum finality, about two epochs. On the public testnets the median was <!-- v:live_s2n_min -->17<!-- /v --> minutes. See [Benchmarks](../BENCHMARKS.md#latency-and-gas-on-the-public-testnets).

## What makes a message safe

- **Identity.** A message's ID is a hash of all its fields. Solidity, Rust and Go compute it the same way, and shared [test vectors](../SPEC.md#11-conformance-and-test-vectors) check that they do.
- **One execution.** The inbox marks the ID as executed before it calls the application. A second attempt reverts.
- **Known source.** Each application accepts messages only from its registered counterpart on the other chain.
- **Computed keys.** The inbox works out which storage entry must be proven. The relayer cannot choose it.

## Delivering your own message

Every relayer step is open to anyone; submitting a Neutron header also needs a bond. If no executor picks up a transfer, the website builds the proof and you send the transaction from your own wallet. You then earn the fee you had offered. This works today for Neutron → Sepolia, once a header that covers the transfer has been finalized.

## Design decisions

The reasons behind the main choices are recorded as [architecture decision records](adr/README.md).

# Case study: building Tessera

Tessera is a cross-chain bridge between Ethereum Sepolia and Neutron. This page describes the problem, the main decisions, how the work was checked and what came out of it.

## The problem

Ethereum and Cosmos chains cannot read each other's state. A bridge has to convince one chain that something happened on the other, and the convincing part is where the difficulty lies.

The goal for v2 was that no relayer, server or committee should be able to forge a message. Only the two chains' own validators should be able to vouch for one.

## Where it started

v1 was a prototype with bonded relayers. They verified events off chain, translated proofs between the two chains' formats and could be challenged. It ran on Sepolia and Neutron's testnet and showed the full path of a transfer, from wallet to wallet.

v2 builds on that by moving verification into the contracts. Each chain now runs a light client of the other.

## The decision that shaped the design

Following Ethereum from Neutron is direct. CosmWasm has built-in functions for Ethereum's signature scheme, so the contract checks each update in full.

The other direction is harder. Ethereum has no built-in check for the signatures Neutron's validators use. We measured one verification at <!-- v:ed25519_gas -->530,814<!-- /v --> gas. A network of <!-- v:full_verify_exceeds -->32<!-- /v --> or more validators would not fit in a single transaction.

So signatures are checked optimistically. A relayer puts up a bond and submits a header. For a short window, anyone can point to one signature and have the contract check it. A forged signature costs the relayer their bond.

| At 150 validators | Gas |
|---|---:|
| Submit and finalize a header | <!-- v:optimistic_150 -->2,409,052<!-- /v --> |
| Challenge one signature | <!-- v:challenge_150 -->1,124,849<!-- /v --> |
| Check every signature | <!-- v:full_150 -->84,513,236<!-- /v --> |

The price is time. Every transfer from Neutron waits for the window.

NEAR's Rainbow Bridge used this pattern first. The [research note](research/optimistic-signature-verification.md) covers how the two compare.

## Problems worth describing

**Two correct libraries can disagree.** Ed25519 leaves room for interpretation in rare cases. If the contract rejected a signature that Neutron accepts, an honest relayer could be slashed. The contract follows the exact rule Neutron uses, and it is tested against results from Neutron's own consensus code.

**A submission could be hidden.** Watchers first rebuilt each header from the transaction's input. A submitter calling through another contract could have kept that input out of sight. The light client now publishes every submission in a log, and a test covers the hidden case.

**The relayer waited longer than it had to.** Benchmarks showed headers being finalized about eight seconds after the window closed. The relayer was waiting for its index, which lists only finalized blocks. It now reads the deadline from its own transaction, and finalizes about two seconds after the window.

**The gas numbers were wrong in a subtle way.** The first measurements used older pricing rules than Sepolia's. They were redone under newer rules and compared with receipts from a real node.

## How it was checked

- The same test vectors run in Solidity, Rust and Go.
- Tests use real Neutron headers and proofs, and real Sepolia light-client data.
- Fuzzers, symbolic checks and static analyzers run on the contracts.
- An end-to-end run starts both sides, moves tokens, forges a header, and stops a relayer halfway through.

The project has had no external audit. The [security review](security-review.md) lists every finding and how it was resolved.

## Results

Measured on local chains:

| | |
|---|---:|
| Neutron → Sepolia, median time with a <!-- v:w60 -->60<!-- /v --> s window | <!-- v:n2s_total_w60 -->71.5<!-- /v --> s |
| Time added on top of the window | <!-- v:n2s_minus_w60 -->11.6<!-- /v --> s |
| Ethereum gas per Neutron → Sepolia transfer | <!-- v:n2s_gas -->750,929<!-- /v --> |
| Ethereum gas per Sepolia → Neutron transfer | <!-- v:s2n_gas -->132,282<!-- /v --> |

v2 was deployed to Sepolia and Fetch.ai's testnet on 2026-12-23. Transfers completed in both directions, and a forged header was rejected one block after it was submitted ([transactions](demo-evidence.md)). Over <!-- v:live_samples -->30<!-- /v --> transfers in each direction, the median was <!-- v:live_n2s -->127<!-- /v --> s to Sepolia and <!-- v:live_s2n_min -->17<!-- /v --> minutes from Sepolia, where most of the time is Ethereum finality.

## Lessons

1. **Measure before designing around a cost.** The gas limit decided the architecture, so it was worth measuring first.
2. **Match the other system's behaviour, not its documentation.** The signature rule came from CometBFT's source and test results.
3. **Generate numbers instead of typing them.** Every figure on this page is filled in from benchmark data by a script, and CI fails if one goes stale.
4. **Look for prior work early.** The closest related design was already running in production.
5. **Test what happens after an assumption fails.** Writing the recovery runbook showed that one missed forgery could have left the light client beyond repair. The fix lets a guardian freeze it, and a recovery now drops every earlier state. The end-to-end run rehearses the whole incident.

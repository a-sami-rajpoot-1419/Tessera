# Tessera: messages between chains, checked by the chains

*A technical brief by Abdul Sami Rajpoot. Figures are measured on this repository's code unless a source is given.*

## Summary

Tessera is a relayer network for passing messages between blockchains that cannot read each other's state. A relayer carries a message, but it cannot vouch for one. The destination chain checks each message itself, against the source chain's own consensus.

The first deployment connects an Ethereum testnet and a Cosmos testnet, in both directions. The two chains use different signatures, different state proofs and different virtual machines. A test-token transfer, tUSDC, is the first application and serves as the proof of concept. The project itself is the layer beneath it: light clients, message contracts and an open set of relayers.

Tessera runs on test networks only and has had no external audit.

## Why it exists

Cosmos chains already have a standard way to talk to each other, the Inter-Blockchain Communication protocol (IBC). Each chain runs a light client of the other and checks proofs directly. The design needs no trusted middleman, and it works because verifying another Cosmos chain is cheap there.

Ethereum breaks that assumption. Cosmos validators sign with Ed25519, and Ethereum has no built-in way to check those signatures. In Solidity, one check costs <!-- v:ed25519_gas -->530,814<!-- /v --> gas in our measurements. Checking every signature of a block stops fitting in one transaction at <!-- v:full_verify_exceeds -->32<!-- /v --> validators.

Bridges have answered this in two main ways. Some replace verification with a group of signers, which is cheap but asks users to trust that group. Others prove the signatures with zero-knowledge proofs, which keeps the trust model but needs proving infrastructure.

Tessera explores a third way. It accepts a header with a bond behind it, and lets anyone challenge a single signature on-chain. It began with two questions: can this be done without a committee or a prover, and what does it really cost?

## How it works

Every message takes the same path.

1. **Commit.** An application sends bytes to the *outbox* contract on its chain. The outbox stores a commitment to the message in the chain's state.
2. **Follow.** A *light client* contract on the destination chain tracks which blocks the source chain has finalized.
3. **Prove.** A relayer fetches a proof that the commitment is in a finalized block, and submits it to the *inbox*.
4. **Execute.** The inbox checks the proof against its light client. It then hands the message to the destination application, once.

The two directions differ only in the second step:

| Direction | How consensus is checked | What the user waits for |
|---|---|---|
| Ethereum → Cosmos | The contract verifies the signature of Ethereum's sync committee in full | Ethereum finality |
| Cosmos → Ethereum | The contract checks everything except the signatures at once. Any one signature can be challenged during a window. | The challenge window |

If a challenged signature is invalid, the header is rejected and its submitter loses their bond. Half goes to the challenger and half is burned. If the signature is valid, the challenge fails.

NEAR's Rainbow Bridge used single-signature challenges first. Tessera applies the idea to CometBFT, the consensus engine of Cosmos chains. The [research note](research/optimistic-signature-verification.md) sets out the differences and the security argument.

## The relayer network

The relayer is one program with five roles: relay headers, watch for forgeries, update the Ethereum client, deliver messages, and index both chains. An operator may run any mix of them. One operator can submit headers and also challenge the headers of others.

Nobody grants permission to join. Submitting headers needs a bond. Watching, challenging and delivering need only gas. Users can deliver their own message if no relayer does.

This keeps the trust placed in relayers small. A dishonest or broken relayer can delay a message, but cannot forge one as long as one honest watcher is online during the window. The [threat model](threat-model.md) states every assumption.

## Adding another chain

The message format, the rule that a message runs only once, and the application interface do not depend on a chain. What does depend on it is how that chain proves its own state. Supporting a new one means studying how it reaches consensus and stores data, then building an adapter:

| Part | What it answers | Built so far |
|---|---|---|
| Light client, on each chain that receives from it | Which blocks are final? | CometBFT on Ethereum; Ethereum sync committee on CosmWasm |
| State-proof verifier | Is this commitment in that block? | ICS23 in Solidity; Merkle Patricia trie in Rust |
| Outbox and inbox contracts | How do applications there send and receive? | Solidity; CosmWasm |
| Relayer module | How are its headers and proofs fetched and submitted? | Ethereum; CometBFT chains |

Where a consensus check is affordable, the contract does it directly. Where it is not, the bond and challenge scheme can stand in.

**What exists today.** The same Cosmos contracts have run on a local Neutron chain and on Fetch.ai's public testnet. That move needed a new configuration and deployment, not new contracts.

**What does not exist yet.** Each deployment connects one pair of chains. The relayer's roles are written for that pair, and the common adapter interface has not been extracted from them. A third kind of chain has not been attempted.

## For application developers

An application needs one contract on each chain. It sends bytes through the outbox and receives bytes from the inbox, along with the chain and application they came from. It never handles a proof.

tUSDC works this way: it locks a token on one side and mints a wrapped one on the other. Other uses, such as governance votes or contract calls across chains, would use the same layer. Only tUSDC has been built, so that generality is a design property and not yet a demonstrated one.

## What was measured

Claims about cost and speed are easy to make and hard to check, so measurement was a goal from the start. Every figure here is filled in from raw data by a script, and automated checks fail if one goes stale.

| Measurement | Result |
|---|---:|
| Cosmos testnet → Sepolia, median of <!-- v:live_samples -->30<!-- /v --> transfers | <!-- v:live_n2s -->127<!-- /v --> s |
| Sepolia → Cosmos testnet, median of <!-- v:live_samples -->30<!-- /v --> transfers | <!-- v:live_s2n_min -->17<!-- /v --> min |
| Sepolia gas for one transfer to Sepolia | <!-- v:live_n2s_gas -->2,057,771<!-- /v --> |
| Submit and finalize a header, 150 validators | <!-- v:optimistic_150 -->2,409,052<!-- /v --> gas |
| Check every signature instead, 150 validators | <!-- v:full_150 -->84,513,236<!-- /v --> gas |

The first three come from public testnets. The last two are gas measurements on synthetic headers. The testnet window is short, chosen for demonstration, and a production one would be longer. [Benchmarks](../BENCHMARKS.md) gives the method and data, and sets the results beside published figures from other systems.

## What it was built to teach

Tessera is also a study of how blockchains work underneath: how they agree on a block, lay out storage, prove a value and pay for computation. Connecting two of them leaves little room for approximation. Three findings carried the most weight:

- **Matching another system means matching its edge cases.** Two correct Ed25519 libraries can disagree on rare signatures. Here, that disagreement could cost an honest relayer their bond, so the contract follows CometBFT's exact rule.
- **Costs decide architecture.** Ethereum's limit on gas per transaction is why one direction is optimistic and the other is not.
- **Recovery has to be designed too.** One missed forgery could have left a light client beyond repair. A guardian can now freeze it, and a recovery drops every earlier state.

## Where it could go

Tessera could grow into a relayer network joining many chains, where developers deploy a contract on each and start communicating. These are the steps toward that. None has been started.

1. Extract the adapter interface and add a third, different chain.
2. Build a second application that is not a token.
3. Pay header relayers and watchers. Today, submitting headers earns nothing, and watchers earn only when someone cheats.
4. Decide how clients scale. If every chain follows every other, the number of light clients grows with the square of the number of chains. Routing through a hub needs fewer, but adds trust in the hub.
5. Set windows and bonds that match the value at risk, and commission an external audit.

## Limits

One honest watcher must be online in every window. The contract owner is trusted. The bond, window and rate limit are demonstration values. [Limitations](limitations.md) has the full list, including what has not been verified.

## Using this work

The code is open source under Apache-2.0, with credit to its author. [Using and crediting Tessera](licensing.md) explains how.

## References

1. Interchain Foundation, [*Inter-Blockchain Communication protocol specifications*](https://github.com/cosmos/ibc).
2. Near One, [*Rainbow Bridge*](https://github.com/Near-One/rainbow-bridge).
3. The [research note](research/optimistic-signature-verification.md#references) lists the papers, standards and source code behind the design.

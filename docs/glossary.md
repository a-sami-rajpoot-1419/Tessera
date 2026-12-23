# Glossary

| Term | Meaning |
|---|---|
| App hash | The hash of a Cosmos chain's whole state, carried in the next block's header |
| Bond | ETH a header relayer deposits, which can be taken if it submits a forged header |
| Challenge window (W) | The time during which a submitted Neutron header can be challenged |
| Checkpoint | The header a light client starts from, chosen by the deployer |
| CometBFT | The consensus engine Neutron uses, formerly called Tendermint |
| Commitment | The storage entry an outbox writes for each message. Proving it exists proves the message was sent. |
| CosmWasm | The smart-contract platform on Neutron |
| Domain | A chain's identifier inside a message: the hash of its CAIP-2 name |
| Ed25519 | The signature scheme CometBFT validators use |
| Epoch | 32 Ethereum slots, or 6.4 minutes |
| Equivocation | A validator signing two different blocks at the same height |
| Executor | Whoever delivers a message on the destination chain |
| Finality | The point after which a block can no longer be replaced |
| Fraud proof | Evidence, checked on-chain, that a submission is false. Here, it is one invalid signature. |
| Guardian | An address that can pause an application or freeze the Neutron light client, but not resume either |
| ICS23 | The Cosmos standard for proofs about a chain's stored data |
| Inbox, outbox | The contracts that receive and send messages on each chain |
| Light client | A contract or program that follows a chain by checking its headers only |
| Lock and mint | Locking a token on its home chain and creating a wrapped copy on the other |
| MPT | Merkle-Patricia trie, the structure behind Ethereum's state proofs |
| Quorum | More than two thirds of the voting power |
| Rate limit | The most an application will pay out in an hour, as an allowance that refills steadily |
| Slashing | Taking a bond as a penalty |
| Sync committee | 512 Ethereum validators who sign recent headers for light clients |
| Trusting period | How long a light client may rely on a Neutron header |
| tUSDC | Tessera's test token |
| Watcher | A relayer role that checks submitted headers and challenges forged ones |
| ZIP-215 | The precise rule for which Ed25519 signatures are valid, used by CometBFT |

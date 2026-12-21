# 2. Verify messages with on-chain light clients

Date: 2026-12-21

## Status

Accepted

## Context

v1 was a bonded-relayer prototype: relayers attested to messages and could be challenged. v2 aims for messages that are accepted only when checked against the source chain's consensus. Options: (a) a committee or multisig of attesters; (b) on-chain light clients plus storage proofs; (c) zero-knowledge light clients.

## Decision

Use on-chain light clients of each chain on the other, with native storage proofs: ICS23/IAVL on Sepolia and Merkle-Patricia proofs on Neutron.

## Consequences

Safety then rests on the two chains' consensus plus one honest watcher (threat model A-1 to A-3), not on relayer honesty. It costs more gas and more code than an attestation committee; ZK proving is out of scope because of proving infrastructure cost (SPEC §1).

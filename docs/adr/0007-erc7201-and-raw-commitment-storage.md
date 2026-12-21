# 7. Pin commitment storage locations: ERC-7201 on Sepolia, a raw key on Neutron

Date: 2026-12-21

## Status

Accepted

## Context

Storage proofs verify a specific storage key. If a compiler or library chose the location, a layout change would silently break the proofs.

## Decision

The Sepolia Outbox keeps commitments in an ERC-7201 namespace (`tessera.storage.Outbox`). The Neutron outbox writes the raw key `0x01 ‖ messageId` with the raw value `0x01` (S1), not through cw-storage-plus.

## Consequences

Both locations are fixed by the spec and pinned by test vectors. Neither depends on library internals.

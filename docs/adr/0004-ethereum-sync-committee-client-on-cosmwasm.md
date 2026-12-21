# 4. Verify Ethereum with a sync-committee light client in CosmWasm

Date: 2026-12-21

## Status

Accepted

## Context

Neutron (wasmvm v3) exposes BLS12-381 host functions. Measured: a real 485-signer Sepolia sync aggregate verified for 559,375 gas (S7).

## Decision

Implement the consensus-specs light-client sync protocol (Gloas layout, finalized path only) in CosmWasm. Require at least 342 of 512 participants, stricter than the spec's minimum of 1.

## Consequences

No optimistic step is needed in this direction. Fork upgrades that change SSZ generalized indices need a contract migration; the owner can add future fork versions.

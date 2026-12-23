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

Measured with the implementation (Neutron v11.1.0 devnet, real Sepolia data; current figures in [BENCHMARKS.md](../../BENCHMARKS.md#gas-on-neutron)): a finality update costs 355,900 gas, because committee keys are stored once and read from storage instead of being sent with each update. Learning or rotating a committee costs 1.63M to 2.46M gas, mostly the storage write of 24.6 KB of keys, once per 27-hour period.

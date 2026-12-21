# 5. Use lock-and-mint with tUSDC canonical on Sepolia

Date: 2026-12-21

## Status

Accepted

## Context

v1 had a mintable tUSDC on both chains, so neither side's supply was backed by the other. A bridge should have a checkable supply invariant.

## Decision

tUSDC is canonical on Sepolia and locked in BridgeVault. Neutron holds a Token Factory denom minted and burned only by bridge-mint.

## Consequences

Invariant I-1 (wrapped supply ≤ locked balance) can be checked live from both chains and is shown on the website. The Neutron faucet goes away; users claim on Sepolia and bridge.

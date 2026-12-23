# 5. Use lock-and-mint with tUSDC canonical on Sepolia

Date: 2026-12-21

## Status

Accepted

## Context

v1 was a prototype with a test token that could be minted on both chains. v2 adds a supply rule that anyone can check: every wrapped token on one chain is matched by a locked token on the other.

## Decision

tUSDC is canonical on Sepolia and locked in BridgeVault. Neutron holds a Token Factory denom minted and burned only by bridge-mint.

## Consequences

Invariant I-1 (wrapped supply ≤ locked balance) can be checked live from both chains and is shown on the website. The Neutron faucet goes away; users claim on Sepolia and bridge.

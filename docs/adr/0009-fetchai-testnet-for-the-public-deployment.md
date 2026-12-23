# 9. Use the Fetch.ai testnet for the public deployment

Date: 2026-12-23

## Status

Accepted

## Context

The CosmWasm side was designed for Neutron and is tested on a local Neutron chain. Neutron's public testnet, `pion-1`, did not answer on 2026-12-21 or 2026-12-23. The public deployment needs a testnet with BLS12-381 host functions, Token Factory, Ed25519 validators, open contract uploads, and a token creation fee that a faucet can cover.

Every testnet in the Cosmos chain registry was queried. Only Fetch.ai's `dorado-1` met all of these ([measurements](../research/spikes.md)).

## Decision

Deploy the CosmWasm side to `dorado-1`. Keep the local Neutron chain for development, tests and benchmarks.

Whatever differs between host chains (name, address prefix, fee token, gas price) is data in the deployment manifest. Contracts, database and API keep the name `neutron` for that side.

## Consequences

- The contracts are the same on both chains. Moving to another suitable chain is a new configuration file and a new deployment.
- `dorado-1` had 4 validators and one listed public RPC provider. It demonstrates the protocol. It says nothing about how a large validator set behaves, which the synthetic benchmarks cover.
- Neutron → Sepolia figures from the local chain and testnet figures come from different chains, so they are reported separately.

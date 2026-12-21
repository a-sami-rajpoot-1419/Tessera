# 8. Identify chains by the keccak-256 of their CAIP-2 identifier

Date: 2026-12-21

## Status

Accepted

## Context

Messages need chain identifiers that are unambiguous across ecosystems. EVM chain IDs and Cosmos chain-id strings live in different namespaces.

## Decision

`domain = keccak256(caip2)`, for example `keccak256("eip155:11155111")` or `keccak256("cosmos:pion-1")`.

## Consequences

Identifiers are fixed-size, need no central registry, and cannot collide across ecosystems.

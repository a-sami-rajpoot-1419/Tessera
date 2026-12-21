# 6. Split slashed bonds 50% to the challenger and 50% burned

Date: 2026-12-21

## Status

Accepted

## Context

Paying the whole bond to the challenger lets a forger challenge their own forgery and recover the bond, so a failed attack would cost nothing. Burning everything leaves watchers with no reward.

## Decision

A slashed `minBond` is split: half to the challenger, half sent to 0x…dEaD.

## Consequences

A self-challenging forger still loses half the bond. Watchers have an incentive, though on testnet the amount is small (SPEC §9.3).

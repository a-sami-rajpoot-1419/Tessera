# 3. Verify Tendermint signatures optimistically, with single-signature fraud proofs

Date: 2026-12-21

## Status

Accepted

## Context

Verifying a CometBFT commit on Ethereum needs one Ed25519 verification per signer. Measured cost is about 0.75M gas each (spikes S9). Sepolia caps a transaction's execution gas at 2^24 (S6). A 150-validator commit cannot be verified in one transaction. There is no Ed25519 precompile.

## Decision

Header submissions are bonded and checked cheaply on-chain (hashes, validator sets, claimed voting power). Signatures are presumed valid for a challenge window W. Anyone can force on-chain verification of one chosen signature; if it fails, the header is rejected and the submitter's bond is slashed. Verification follows ZIP-215 exactly, implemented in Solidity (S9 recommendation): field arithmetic and SHA-512 adapted from chengwenxi/Ed25519 (Apache-2.0, attributed in NOTICE), with the verification equation rewritten for ZIP-215.

## Consequences

Neutron → Sepolia latency gains W. Safety needs one honest live watcher (A-3). One challenge transaction costs about 0.75M gas regardless of validator count. The Ed25519 code is unaudited upstream, so it gets the full audit gate, ZIP-215/RFC 8032/Wycheproof vectors and differential fuzzing against curve25519-voi.

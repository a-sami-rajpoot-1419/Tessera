# 3. Verify Tendermint signatures optimistically, with single-signature fraud proofs

Date: 2026-12-21

## Status

Accepted

## Context

Verifying a CometBFT commit on Ethereum needs one Ed25519 verification per signer. Measured cost is about 0.5M gas each with the Phase 4 implementation (500,286 gas for a 128-byte message; spike S9 measured about 0.75M with an older library). Sepolia caps a transaction's execution gas at 2^24 (S6). A 150-validator commit cannot be verified in one transaction. There is no Ed25519 precompile.

*Added 2026-12-23:* the figures above count execution only. [BENCHMARKS.md](../../BENCHMARKS.md) has the current whole-transaction figures by validator count. NEAR's Rainbow Bridge already used single-signature challenges for NEAR headers; the [research note](../research/optimistic-signature-verification.md#related-work) compares the two.

## Decision

Header submissions are bonded and checked cheaply on-chain (hashes, validator sets, claimed voting power). Signatures are presumed valid for a challenge window W. Anyone can force on-chain verification of one chosen signature; if it fails, the header is rejected and the submitter's bond is slashed. Verification follows ZIP-215 exactly. `Ed25519.sol` and `Sha512.sol` are written for this repository from RFC 8032, FIPS 180-4 and ZIP-215 (extended twisted Edwards coordinates, the `modexp` precompile for inversion and square roots, a joint double-and-add for `[S]B − [k]A`). No third-party code is included, so no attribution is needed.

## Consequences

Neutron → Sepolia latency gains W. Safety needs one honest live watcher (A-3). One successful challenge (sign-bytes, one verification, slash) costs 677,135 gas regardless of validator count; submitting a header costs 339,217 gas at N = 4 and 2,274,208 at N = 150 (including the `SubmissionPublished` log that lets watchers rebuild the submission; the log is 7–30% of that, growing with N), while verifying every signature would cost 2.09M at N = 4 and 83.3M at N = 150, past the 16.7M cap from about N = 30 (execution gas only, `contracts-evm/snapshots/`; calldata cost is measured in the benchmark phase).

The verifier is new code, not externally audited. It passes the contract audit gate and agrees with CometBFT's own `VerifySignature` on all 1264 cases of `test-vectors/ed25519.json` (ZIP-215, C2SP, Wycheproof, speccheck and generated edge cases; 653 of them separate ZIP-215 from cofactorless RFC 8032). Removing the cofactor multiplication, or rejecting non-canonical `y`, makes those tests fail. Randomized differential fuzzing against curve25519-voi in a live loop is not run; the generated cases are the differential set.

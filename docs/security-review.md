# Security review: v2 contracts

This record covers the v2 message layer and the tUSDC application: what was reviewed, which tools ran with which versions, every finding, and how each was resolved. Later phases have sections of their own, and the [last one](#8-final-review-phase-11) covers the whole system. Rerun the whole audit with `make audit`.

**Status labels:** *fixed* (changed, with a test), *accepted* (kept as is, reason given), *false positive* (the tool's premise does not hold; reason given).

## 1. Scope (message layer, phase 3)

| Chain | Contracts |
|---|---|
| Sepolia (Solidity 0.8.24, `contracts-evm/src`) | `TesseraOutbox`, `TesseraInbox`, `BridgeVault`, `TUSDC`, libraries `Message`, `Ics23`, `RateLimit`, `TusdcPayload` |
| Neutron (CosmWasm 3, `contracts-cosmwasm`) | `outbox`, `inbox`, `bridge-mint`; packages `tessera-types`, `mpt` |

**Out of scope here:**
- The light clients. The Tendermint light client (phase 4) and the Ethereum light client (phase 5) are reviewed with their phases. In this phase the inboxes read finalized roots through the `ILightClient` / `StateRoot` interfaces, and tests stand in for them.
- The relayer and the frontend.

## 2. Tools and results

| Tool | Version | Command (from `make audit-contracts`) | Result |
|---|---|---|---|
| forge test (unit, fuzz, invariant, real-proof end-to-end) | Foundry 1.8.1 | `forge test` | 75 passed, 0 failed |
| forge coverage | Foundry 1.8.1 | `forge coverage --no-match-coverage 'test/\|lib/'` | `src/`: 100% lines (189/189), statements (269/269), branches (43/43), functions (36/36) |
| slither | 0.11.6 | `slither . --config-file slither.config.json` | 7 findings: 1 fixed, 6 accepted inline; 0 open |
| aderyn | 0.6.8 | `aderyn . --src src` | 2 High, 4 Low: all false positive or accepted (§3) |
| semgrep `p/smart-contracts` | registry rules, 2026-12-21 | `semgrep scan --config p/smart-contracts src` | 0 security findings; 22 gas-style suggestions, not applied |
| halmos | 0.3.3 | `halmos --match-contract SymbolicProperties` | 4 properties proved for all inputs |
| echidna | 2.3.3 | `echidna . --contract VaultFuzz --config echidna.yaml` (seed 1337, 50,000 calls) | 3 properties hold |
| medusa | 1.5.1 | `medusa fuzz --config medusa.json` (100,000-call limit) | 3 properties hold |
| cargo test (unit, multi-test, real-proof end-to-end) | Rust 1.100.1 | `cargo test --workspace` | 26 passed, 0 failed |
| cargo clippy | Rust 1.100.1 | `cargo clippy --all-targets -- -D warnings`, plus `arithmetic_side_effects`, `indexing_slicing`, `unwrap_used`, `cast_possible_truncation`, and `unsafe_code = forbid` | clean |
| cargo audit | 0.23.0 | `cargo audit` | 2 advisories accepted (§3, C-1), 1 informational warning |
| cosmwasm-check | 3.0.12 | on the optimizer artifacts | all 3 contracts pass |
| cosmwasm/optimizer | 0.17.0, digest `sha256:7e0b9229…7d7f85` | `make wasm` | two consecutive builds gave identical checksums; CI rebuilds and compares |
| gitleaks | 8.30.1 | `gitleaks git` plus the working tree | clean (fixture allowlist below) |
| secops | local | `secops audit --diff`, `secops audit-deep` | OK |

### What the property checks cover

- **halmos** (`test/symbolic/Properties.t.sol`) proves four properties:
  - an accepted transfer has `1 ≤ amount < 2^128`, `fee ≤ amount / 100`, a recipient length of 20 or 32, and a non-zero recipient;
  - a payload decodes back to the values it was encoded from;
  - the rate-limit bucket never offers more than its capacity, and a consume subtracts exactly the amount (or reverts if the amount is above what is available);
  - lowering the capacity never leaves more available than the new capacity.
- **Foundry invariants** (`test/invariant/`):
  - the vault balance equals locked minus released;
  - releases within any hour are at most twice the capacity (the bound a token bucket permits);
  - the real devnet message executes at most once, even when replayed with mutations from random executors.
  - Both handlers were checked to reach the code under test: a deliberately false probe invariant failed on a successful release, on a rate-limit hit, and on a successful execution.
- **echidna and medusa** (`test/fuzz/VaultFuzz.sol`) check three properties: the vault conserves tokens, the bucket stays within its capacity, and the token supply is fully accounted for.

### Real-chain end-to-end evidence

| Direction | What ran for real | Fixture and script |
|---|---|---|
| Neutron → Sepolia | On the Neutron v11.1.0 devnet: `bridge-mint` created the Token Factory denom, minted 500 tUSDC and burned 200. Bank supply and tracked supply were both 300. The outbox committed the message, and the ICS23 proof was checked by ics23 v0.11.0 when recorded. On Sepolia (forge), `TesseraInbox` verified that proof and `BridgeVault` released 198 tUSDC to the recipient and 2 to the executor, exactly once. | `contracts-evm/test/fixtures/e2e/neutron-burn.json`, `scripts/fixtures/neutron-burn-proof.sh` |
| Sepolia → Neutron | On anvil, `BridgeVault.lock` was called and `eth_getProof` returned the commitment slot. In cw-multi-test, the real `inbox` verified the account and storage proofs, and the real `bridge-mint` minted 247.5 tUSDC plus a 2.5 fee, exactly once. | `contracts-cosmwasm/contracts/bridge-mint/tests/fixtures/anvil-lock.json`, `scripts/fixtures/anvil-lock-proof.sh` |

**Stand-ins in these runs:**
- In both directions, the light client returns the recorded root.
- In the devnet run, a test key stood in for the Neutron inbox when calling `OnMessage`. The inbox's own proof path is covered by the multi-test run.
- cw-multi-test accepts Token Factory messages without effect. The devnet run exercises the real module.

## 3. Findings

### Solidity

| ID | Source | Finding | Status |
|---|---|---|---|
| S-1 | slither `unindexed-event-address` | `GuardianSet(address)` had no indexed parameter | **Fixed**: the parameter is now indexed |
| S-2 | slither `reentrancy-events` | `BridgeVault.lock` emits `Locked` after `outbox.send` | **Accepted**: the event needs the id the outbox returns. The outbox is our own immutable contract and makes no external calls, so there is no reentry path. |
| S-3 | slither `timestamp` (×3) | `TUSDC.claim` cooldown and `RateLimit` use `block.timestamp` | **Accepted**: time-based by design. A few seconds of drift moves at most `capacity × drift / 1 h` of allowance, or a 24-hour cooldown by seconds. |
| S-4 | slither `assembly` (×2) | ERC-7201 slot accessor in `TesseraOutbox`; the length shrink in `Ics23._uvarint` | **Accepted**: both are reviewed and marked `memory-safe`. The slot is pinned by the vector test; the buffer is freshly allocated and not aliased. |
| S-5 | aderyn H-1 `abi.encodePacked` hash collision | `Ics23.calculate` hashes concatenations | **False positive**: the concatenation is the ICS23 byte format being verified. Ambiguity is excluded the way ics23 v0.11.0 excludes it: the key length is varint-prefixed, the leaf prefix starts with `0x00` and an inner prefix does not, prefix and suffix lengths are bounded, and IavlSpec layer metadata is validated. Each rule has a negative test. |
| S-6 | aderyn H-2 state change after external call | `TesseraInbox.execute` sets `executed[id]` after calling `lightClient.finalizedAppHash` | **False positive**: that is a `view` call, compiled to `STATICCALL`, so it cannot change state. `execute` is also `nonReentrant`, and the only state-changing call (`onMessage`) comes after the effects. |
| S-7 | aderyn L-1 centralization | owner and guardian powers | **Accepted**: by design for testnet (SPEC §10). Mainnet would place them behind a multisig and timelock. |
| S-8 | aderyn L-2, L-3, L-4 | literals, revert inside a loop, "unused" `STORAGE_LOCATION` | **Accepted / false positive**: the literals are ICS23 format bytes; reverting on an invalid proof layer is intended; the constant is used in assembly. |
| S-9 | semgrep performance rules (22) | nested `if`, prefix increment, cached array length, non-payable constructor, unchecked loop arithmetic | **Accepted**: readability is kept over micro-optimizations. Gas is measured in the benchmark phase. |

### CosmWasm

| ID | Source | Finding | Status |
|---|---|---|---|
| C-1 | cargo audit RUSTSEC-2026-0387, RUSTSEC-2026-0620 | `crypto-bigint` 0.5 timing variability; `curve25519-dalek` 4 AVX-512 bug | **Accepted**: both come only through `cosmwasm-crypto` 3.0.12, which pins those major versions. They are not in the contract build (`cargo tree -i <crate> --target wasm32-unknown-unknown` prints nothing); they run natively in unit tests only. Recorded with a removal point in `.cargo/audit.toml`. |
| C-2 | cargo audit RUSTSEC-2024-0436 (warning) | `paste` is unmaintained | **Accepted**: a build-time macro dependency of upstream crates, with no fixed release. |
| C-3 | clippy `arithmetic_side_effects` | unchecked subtractions in the RLP decoder | **Fixed**: `wrapping_sub` after each match arm has bounded the operand, with a comment explaining why it cannot wrap. |
| C-4 | clippy `cast_possible_truncation` | `u64 as u8` in the protobuf varint encoder | **Fixed**: masked to 7 bits and converted with `try_from`. Unit tests pin the encodings. |

### Manual review checklist

**Message layer** (SPEC §4–§7):
- IDs are recomputed on-chain and never taken from input.
- Proof keys and values are computed by the contract (`commitmentKey`, `sepolia_slot`), not read from the proof.
- `executed` is set before dispatch.
- A failed dispatch reverts the whole transaction, so the message stays executable (pause, rate limit).
- Each app binds its `(srcDomain, srcApp)`.
- The domain checks run in both inboxes.

**ICS23** (Solidity): every IavlSpec and TendermintSpec rule from ics23 v0.11.0 has a negative test. A fuzz test flips single bits throughout the real proof.

**MPT** (Rust):
- Hash and inline node references are both checked.
- Extra nodes, a diverging path or an incomplete path are rejected; non-canonical RLP is rejected.
- An absent key never counts as present.
- Tested against go-ethereum tries, live Sepolia and anvil proofs.

**tUSDC:**
- Bounds are checked at both source and destination, and the fee is capped at 1%.
- 20-byte recipients must be zero-padded.
- On Neutron, wrapped supply is tracked and burns above the tracked supply are rejected.
- `bridge-mint` is the denom admin and exposes no admin change, so it is the only minter.

**Access control:**
- Only the inbox can call `onMessage` / `OnMessage`.
- Only registered apps can send.
- The guardian or owner can pause; only the owner can unpause.
- Ownership transfers in two steps.
- The remote app is set once on Sepolia.

**SWC registry and SCSVS:**
- No `delegatecall`, `selfdestruct`, `tx.origin` or proxies.
- SafeERC20 is used.
- The compiler version is pinned to 0.8.24 (checked arithmetic).

**CosmWasm pitfalls:**
- Addresses are validated (`addr_validate`, `addr_humanize`).
- No floats; `unsafe` is forbidden.
- No unbounded iteration.
- Raw storage writes use a prefix (`0x01`) that cannot collide with `cw-storage-plus` namespaces (SPEC §5.2).

## 4. Secret scanning of fixtures

`.gitleaks.toml` keeps every default rule. It relaxes only `generic-api-key`, and only for JSON under `test-vectors/` and `tests/fixtures`/`test/fixtures` directories. Those files hold public chain data and synthetic tries whose hex strings trip the entropy rule. We checked that a private key and a Stripe-style token planted in a fixture path are still reported.

## 5. Residual risk and open items

- **Light clients:** the Tendermint light client is reviewed in [§6](#6-tendermint-light-client-phase-4). The Ethereum light client is reviewed in [§7](#7-ethereum-light-client-on-neutron-phase-5).
- **medusa** 1.5.1 has no seed setting. Its runs are bounded by call count, not fixed by seed; echidna's run is seeded.
- **Governance:** owner powers (rate limit, pause, app registration) are trusted. See the threat model.

## 6. Tendermint light client (phase 4)

### Scope

`TendermintLightClient`, `BondManager`, and the libraries `CometEncoding`, `Ed25519`, `Sha512` (`contracts-evm/src`), against SPEC §6.1–§6.6 and ADRs 0003 and 0006. The message layer from §1 was rerun with them.

### Tools and results

| Tool | Command | Result |
|---|---|---|
| forge test | `forge test` | 134 passed, 0 failed (after M-1), including the real-chain end-to-end test: a real devnet burn released only through a real devnet header submitted, challenged on every signature, and finalized |
| forge coverage | `forge coverage --no-match-coverage 'test\|script'` | `src/`: 100% lines (609/609), statements (812/812), branches (120/120), functions (88/88) |
| slither 0.11.6 | `slither . --config-file slither.config.json` | 15 results: 5 fixed, 10 accepted inline (L-1 to L-4); 0 open |
| aderyn 0.6.8 | `aderyn . --src src` | on phase 4 code: 4 High and 4 Low categories; 1 fixed, the rest false positive or accepted (L-5 to L-9) |
| semgrep `p/smart-contracts` | `semgrep scan --config p/smart-contracts src` | 0 security findings; gas-style suggestions only, not applied (as S-9) |
| halmos 0.3.3 | `FOUNDRY_DYNAMIC_TEST_LINKING=false halmos --match-contract SymbolicProperties` | 2 new bond properties proved for all inputs: exact 50/50 slash split and conservation; `lock` never exceeds the available bond |
| echidna 2.3.3 | `echidna . --contract BondFuzz --config echidna-bonds.yaml` (seed 1337, 50,000 calls) | 4 bond properties hold |
| medusa 1.5.1 | `medusa fuzz --config medusa.json` (100,000 calls, both harnesses) | 7 properties hold |
| forge invariant | `BondManagerInvariantTest` (64 runs × 40 calls) | 4 properties hold |

`FOUNDRY_DYNAMIC_TEST_LINKING=false` is needed because halmos 0.3.3 cannot execute the `vm.deployCode` calls that forge's dynamic test linking turns `new` into.

**The checks were shown to bite:**
- Removing the cofactor doublings from `Ed25519`, or rejecting `y ≥ p`, makes the vector tests fail.
- Changing `slash` to under-count the burn by one wei fails the halmos split property and three forge invariants.

### Ed25519 conformance

`Ed25519.verify` agrees with CometBFT's `PubKey.VerifySignature` (curve25519-voi, ZIP-215 options) on all 1264 cases of `test-vectors/ed25519.json`: the ZIP-215 set, C2SP `ed25519vectors`, Wycheproof, speccheck, and generated edge cases. 653 of the cases are valid under ZIP-215 but not under cofactorless RFC 8032, so a stricter verifier fails the suite. `Sha512` matches 18 FIPS 180-4 cases, including every padding boundary. Running out of gas at any point up to the first `modexp` call either reverts or returns the correct verdict, never a wrong one.

### Findings

| ID | Source | Finding | Status |
|---|---|---|---|
| L-1 | slither `uninitialized-local` (×6) | counters in `_checkTrust`/`_checkQuorum`, `_le64`'s accumulator, the SHA-512 message schedule | **Fixed** (5): initialised explicitly. **Accepted** (schedule): every word is written before it is read. |
| L-2 | slither `incorrect-equality`, `timestamp` (×4) | `timestampNs == 0` sentinel; trusting period, clock drift and window checks | **Accepted**: zero is the "no state" sentinel, and header times are never zero. Time checks are the protocol (SPEC §6). Validator skew of seconds is small against a 20-minute trusting period and a 60-second window. |
| L-3 | slither `divide-before-multiply` | `Sha512._pad` rounds the length up to 128 bytes | **Accepted**: the truncating division is the rounding. |
| L-4 | slither `too-many-digits` (×3) | curve constants and byte-reversal masks | **Accepted**: exact constants from RFC 8032. |
| L-5 | aderyn H-1 `abi.encodePacked` hash collision | `CometEncoding` hashes concatenations | **False positive**: the bytes are CometBFT's protobuf and RFC 6962 formats, and fields are length-prefixed or fixed-size; the encodings are checked byte for byte against CometBFT on every fixture. |
| L-6 | aderyn H-2 "locks Ether without a withdraw function" | `BondManager` | **False positive**: `withdraw` sends the bond back after the delay; slashed ETH goes to the burn address. The invariants check that the contract holds exactly the accounted balance. |
| L-7 | aderyn H-4 unsafe cast | `uint64(word)` in `Sha512` | **False positive**: `word` is `shr(192, …)`, so it has 64 bits. |
| L-8 | aderyn H-5 weak randomness | `keccak256(…, block.number)` for `pendingId` | **False positive**: an identifier, not randomness. Duplicates revert `DuplicatePending`. |
| L-9 | aderyn L-4 `nonReentrant` is not the first modifier | `BondManager.slash` | **Fixed**: `nonReentrant` now comes first. Other new aderyn lows (centralization of `recover`, literals, internal functions used once) are accepted as S-7 and S-8. |
| L-10 | design review | An unchallenged forged header finalizes | **Accepted**: assumption A-3 (one honest watcher live within W). The test `test_unchallengedForgeryFinalizes` documents it. The guardian then freezes the client and the owner recovers it (M-2). |
| M-1 | design review (phase 6, writing the watcher) | **Submission data availability.** A challenge must present the exact submission behind `submissionHash`, but only its hash was stored and the events carried neither it nor a way to rebuild it. A bonded contract, or an EIP-7702 account, could call `submitHeader` internally with the submission decoded from masked input, so it never appeared in readable calldata. Watchers could then not challenge, a forged header would finalize, and the submitter's bond would be unlocked. | **Fixed** in `fix/header-submission-da`: `submitHeader` emits `SubmissionPublished(pendingId, abi.encode(trustedHeight, sub))`, the same bytes it hashes. Regression test `test_watcherRecoversAHiddenSubmissionFromLogs` (a masked submission through a contract, recovered from logs alone, then slashed) failed with "submission not published" before the fix and passes after; `test_publishedSubmissionMatchesTheStoredHash` checks the log against the stored hash. Cost: +25,063 gas at N = 4 to +518,444 at N = 150 (`snapshots/tendermint-light-client.json`). |
| M-2 | design review (phase 9, checking the operations runbook) | **Recovery from a missed forgery.** If every watcher misses one window (A-3 broken), the forged header can name the forger's own key as the next validator set. Later headers are then validly signed, so challenges fail. The real header at the forged height is refused (`AlreadyFinalized`), and forged heights above Neutron's head conflict with nothing, so the client never froze. `recover` needed a frozen or expired client, and the forger could keep it from expiring. When it was allowed, it replaced one height and left the other forged states usable. The vault's pause and rate limit bounded the loss, but Neutron → Sepolia delivery could not be restored without a new deployment. | **Fixed** in `fix/light-client-recovery`: the guardian or the owner can `freeze()`; `recover` starts a new epoch, so every earlier state and pending header is dropped; watchers compare each finalized state with Neutron and raise `state_mismatch`. Before the fix, a proof of concept held the client for 24 simulated hours with no bond lost, and forged states stayed usable after `recover`. `test_missedForgeryIsFrozenAndRecovered`, `test_recoveryDiscardsPendingHeaders` and `test_guardianOrOwnerFreezes` cover the fix; removing the epoch change, the pending-header check or the `latestHeight` reset each makes at least one of them fail. The end-to-end run repeats it on real chains (E12). Cost: 1,473 to 1,492 gas per `submitHeader`, 2,130 per `finalize`. |
| M-3 | code review (phase 10, before deployment) | **Watcher bypass.** The contract accepts any vote time and round, and its challenge encodes any of them. The relayer's watcher rebuilt the vote with CometBFT's encoder, which refuses a time above 2^63−1 or a round above 2^31−1 and panics from the year 10000. For the first two the watcher logged an error and treated the header as settled; the third stopped the process. A forged header carrying such a value would have finalized with watchers running. No contract change was needed: the contract rejects and slashes these headers when challenged. | **Fixed** in `fix/watcher-unusual-votes`: the watcher encodes every value as the contract does, and a header it cannot check is never settled as good. It raises `check_failed` and is checked again until its window closes. A panic is a failed step, not the end of the process. `TestWatcherChallengesVotesCometBFTCannotEncode`, `TestWatcherKeepsAHeaderItCannotCheck` and `TestRunnerSurvivesAPanic` failed before the fix. `test-vectors/vote-sign-bytes.json` holds the relayer and the contract to the same bytes, and the end-to-end run repeats the attack on real chains (E3). |
| M-4 | code review (with M-3) | **Watcher timing.** Three ways a forged header could be missed: challenges were sent one at a time, each waiting to be mined, so several forged headers in one block could outlast the window; an RPC node that did not know the header yet made it look resolved; and a reorg could put another submission under a pending ID already checked. | **Fixed** in the same branch: challenges run side by side and are sent again when not mined in a third of the window; a header that is not found is asked for again until its window is over; checks are remembered by ID and submission together. A challenge that does not go through raises `challenge_failed`. Each case has a test in `relayer/internal/roles/watcher_test.go` that failed before the fix. |
| M-5 | code review (with M-3) | **A header too large to challenge.** Nothing limited the size of a submission. A contract could build one from a small transaction, by naming hundreds of validators or by padding the lists an adjacent header does not use. A challenge has to carry the whole submission, and nodes refuse transactions above 128 KiB, so no watcher could send it. In a proof of concept a 2,372-byte transaction using 8.0M gas submitted a forged header with 604 validators, whose challenge needed about 175 KB; it finalized and the bond was returned. | **Fixed** in `fix/header-size-limit`: `submitHeader` refuses a submission above `MAX_SUBMISSION_SIZE` (120,000 bytes), and the testnet contracts were redeployed on 2026-12-24. `test_rejectsAHeaderTooLargeToChallenge` and `test_rejectsAnAdjacentHeaderPaddedWithUnusedLists` failed before the fix. `test_largestSubmissionCanBeChallenged` shows that the largest accepted submission is challenged within the size and gas limits of one transaction. |
| L-11 | design review | A submitter can challenge its own forged header | **Accepted**: it gets back `minBond / 2` and loses the other half to the burn address, so self-challenge never pays. Tested. |

No High or Medium finding is open. After the M-1 fix the gate was rerun: forge test 134 passed; coverage still 100% on all four measures (611/611 lines); slither 0 results; aderyn no new findings (same set, shifted lines); semgrep gas-style only; halmos all properties proved.

After the M-2 fix it was rerun: forge test 142 passed; coverage of `src/` 100% on all four measures (628/628 lines, 833/833 statements, 137/137 branches, 90/90 functions); slither 0 results; aderyn one more instance of the accepted centralization low (`setGuardian`); semgrep gas-style only; halmos 6, echidna 7 and medusa 7 properties hold.

### Manual review checklist

- **Data availability:** every pending header's exact submission is in a `SubmissionPublished` log, and its hash is checked against the stored `submissionHash` by test (M-1).
- **Header binding:** the contract computes the header leaves it relies on (chain ID, height, time, both validator-set hashes, app hash), so a submitter cannot change them without changing the block hash the signatures cover. The other eight leaves are submitter-supplied 32-byte hashes, as SPEC §6.2 states.
- **Validator sets:** both sets are hashed on-chain. Trusted-set overlap is matched by public key, through an index with a seen bitmap, so no validator counts twice.
- **Power:** a `uint64` power sum over a calldata array cannot overflow `uint256`. Quorum is `3 × signed > 2 × total`, trust is `3 × signed > total`.
- **Challenge:** the full submission is rebound by hash; only `Commit` signatures can be challenged; a valid signature reverts, so an honest relayer cannot be slashed.
- **Bonds:** a header locks `minBond` of available bond, so a slash cannot fail for lack of funds. Withdrawals wait `max(2W, 1 h)` and cannot touch locked bond. The challenger's reward is credited, not sent, so a challenger contract cannot block a slash.
- **Freeze:** two different finalized states at one height freeze the client. A frozen client blocks execution, discards pending headers (unlocking their bonds) and accepts no submissions until owner recovery.
- **Recovery:** states and pending headers are keyed by epoch, and `recover` moves to a new one, so nothing accepted before it can be executed against, built on or finalized (M-2). The guardian can only freeze.

### Residual risk

- The Ed25519 and SHA-512 libraries are new code. They are tested against vectors and the audit gate, not externally audited.
- Randomized differential fuzzing against curve25519-voi in a live loop is not run; the generated vector set is the differential test.
- Calldata cost per header: measured in the benchmark phase. `submitHeader` is measured as a whole transaction, calldata included, for each validator count ([BENCHMARKS.md](../BENCHMARKS.md)).

## 7. Ethereum light client on Neutron (phase 5)

### Scope

`contracts-cosmwasm/contracts/eth-light-client` (`contract.rs`, `ssz.rs`, `msg.rs`) against SPEC §7.1 and ADR 0004, and its interface with the inbox (`EthLightClientQueryMsg::StateRoot`).

### Tools and results

| Tool | Command | Result |
|---|---|---|
| cargo test | `cargo test --workspace` | 39 passed, 0 failed; 13 in the light client |
| real-data tests | `tests/sepolia.rs` on `fixtures/sepolia.json` | A real Sepolia bootstrap, the period-P update (485/512 signers) and the period-P+1 update (478/512) rotate the committee; the latest finality update applies; two execution headers are proven; a real `eth_getProof` verifies against the proven state root with the inbox's own query type |
| Neutron devnet | `make bench-eth-light-client` | The same data applied by neutrond v11.1.0; the proven state root matches; gas in [BENCHMARKS.md](../BENCHMARKS.md#gas-on-neutron) (`benchmarks/data/<date>/eth-light-client-gas.json`) |
| cargo clippy | `cargo clippy --all-targets -- -D warnings` with the workspace's security lints | clean |
| cargo audit | `cargo audit` | no new advisories (C-1, C-2 unchanged) |
| cosmwasm-check | on the optimizer artifact | pass; 367,658 bytes |
| reproducible build | `make wasm` | the three existing contracts keep their checksums; the new one is recorded in `artifacts/checksums.txt` |
| secops, gitleaks | `secops audit --diff`, `gitleaks git` | clean |

**The checks were shown to bite:** removing the signature check fails the two tests that cover a removed signer, a changed attested header, a different signature and a wrong fork version; removing the finality-branch check fails the branch test. A property test builds every branch of pseudo-random trees up to depth 11 and checks that each verifies only at its own generalized index, and not after a one-bit change. The workspace has no proptest dependency; the property test is deterministic.

### Findings

| ID | Source | Finding | Status |
|---|---|---|---|
| E-1 | design review | No owner override of the trusted state | **Accepted**: a stalled client catches up period by period from the beacon API's per-period updates. Past the beacon nodes' retention, a new deployment with a new checkpoint is needed. This keeps the owner out of the trust path (threat model, eth-light-client DoS row). |
| E-2 | design review | 342 of 512 participants required, against the spec's 1 | **Accepted**: stricter on purpose (SPEC §7.1). During low Sepolia participation, updates wait; they are never accepted with weaker signatures. |
| E-3 | design review | `current_slot` comes from the Neutron block time | **Accepted**: it only bounds the signature slot from above (no update from the future). Validator clock skew of seconds can delay an update by one slot at most. |
| E-4 | design review | The update's `aggregate_pubkey` is not used to verify | **By design**: as in the spec, the participants' keys are aggregated by the contract. The aggregate key is part of the committee root, which is proven by its branch. |
| E-5 | design review | `finalized` and `execution` maps grow without bound | **Accepted**: one entry per update or proven header, paid by the caller; no iteration over them anywhere. |
| E-6 | design review | Host-function errors (malformed point, bad signature encoding) | **Checked**: they return errors, so a malformed input rejects the update; only `pairing_equality == true` accepts. |
| E-7 | design review | Only the Gloas SSZ layout is implemented | **Accepted**: the bootstrap must be in the last scheduled fork; a fork that changes generalized indices needs a new contract (ADR 0004). |

No High or Medium finding is open.

### Manual review checklist

- **Trust anchor:** the bootstrap header hashes to the deployer-chosen `trusted_block_root`; the test fixture checks the contract's `hash_tree_root` against the root served independently by `/eth/v1/beacon/headers`.
- **Committee continuity:** the signing committee is the stored current one, or the stored next one for the next period; the next committee is learned only through a branch against a signed attested state root, and must match the one already known.
- **Ordering and replay:** an update must advance the finalized slot or teach the next committee; a replay does neither.
- **Domain separation:** `DOMAIN_SYNC_COMMITTEE` with the fork version at `signature_slot − 1` and the genesis validators root; a wrong fork version fails the signature.
- **Execution binding:** the execution block hash is proven against the body root of both headers; the RLP header must hash to the finalized hash; the RLP decoder is strict, and the number and timestamp must be canonical integers of at most 8 bytes.
- **Arithmetic:** no unchecked arithmetic in contract code (`arithmetic_side_effects`, `indexing_slicing` and `unwrap_used` are denied).

### Residual risk

- A full Sepolia → Neutron message through the real light client needs a commitment written by a deployed Sepolia outbox in a finalized block. It cannot run on local chains, where the inbox is tested with real MPT proofs and a stand-in client (§2), and the light client with real Sepolia data and a real storage proof. On the public testnets it has run ([transactions](demo-evidence.md)).
- The BLS host functions are trusted as part of wasmvm (cosmwasm-crypto 3.0.12).

## 8. Final review (phase 11)

Done on 2026-12-25 at commit `2f3a867`, by the project itself. It is not an external audit.

### Scope

- Read in full: the Solidity contracts except `Ed25519` and `Sha512`, whose evidence is in §6; the CosmWasm contracts and the `mpt` package; the relayer's watcher, executor, header relay and account claim; the website's request handling and write endpoints.
- Checked in part: the build and deployment pipeline, and the live website, database and relayers.

### Tools and results

| Tool | Result |
|---|---|
| forge test | 146 passed, 0 failed |
| forge coverage | `src/`: 100% of lines, statements, branches and functions |
| slither | 0 results |
| aderyn | no new kind of finding; those listed are covered by §3 and §6 |
| semgrep `p/smart-contracts` | gas-style suggestions only |
| halmos | 6 properties hold |
| echidna, medusa | 7 properties hold in each (50,000 calls per echidna run; medusa past 100,000) |
| cargo test, clippy, cargo audit | 39 passed; no warnings; no new advisory (C-1 and C-2 stand) |
| go test with the race detector, staticcheck | relayer and tools pass; no warnings |
| govulncheck | 0 vulnerabilities in code that is called (F-2) |
| Website tests, type check, lint, pnpm audit | 143 passed; no warnings; no known vulnerability |
| gitleaks, whole history | no leaks in 132 commits |

### Findings

| ID | Source | Finding | Status |
|---|---|---|---|
| F-1 | code review | The contracts accept a transfer larger than the destination's hourly limit, which then cannot be delivered until the owner raises the limit. The website refuses one and the relayer raises `above_capacity`, but the user guide did not say so. | **Fixed** in the documentation. The behaviour is by design (SPEC §8.3): neither chain can read the other's limit. |
| F-2 | govulncheck | GO-2025-3442, a block-sync flaw in the required CometBFT module | **Accepted**: it affects nodes. The relayer uses the module's types and light-client checks and never syncs blocks. |
| F-3 | Supabase advisor | `public.rls_auto_enable()` can be executed by the public roles | **False positive**: it returns `event_trigger`, so Postgres refuses to run it as a query. The hosting provider created it. The public roles can write to none of this project's tables. |
| F-4 | operations | GitHub started the hourly check of the live site 3 times in 17 hours | **Accepted**: the schedule is best effort on GitHub's side, and the operations guide now says so. Safety does not depend on it. |
| F-5 | code review | The account claim is a database lock, so whoever can log in to the database can keep a relayer from starting | **Accepted**: this can delay delivery, not forge a message. The login is the relayer's own secret or the website's. |

No High or Medium finding is open.

### Live checks

- **Hostile requests** to the website's API were all refused with the intended error: malformed and oversized bodies, script and SQL text in parameters, an out-of-range limit, a transaction that is not a burn, and an attack request without the human check.
- **Security headers** are present on pages and API responses, with a content policy that allows scripts by nonce only.
- **The attack demonstration** ran on the hosted services, and operator B slashed the forger after 12 seconds ([transactions](demo-evidence.md#the-hosted-deployment)).

### Not covered

- An external audit.
- Freeze and recovery on the live contracts.
- The website's own error log at its host.

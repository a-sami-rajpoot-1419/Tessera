# Security review: v2 contracts

This record covers the v2 message layer and the tUSDC application: what was reviewed, which tools ran with which versions, every finding, and how each was resolved. A section is added for every later contract phase. Rerun the whole audit with `make audit`.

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

- **Light clients:** the light-client trust is not yet implemented, which is phases 4 and 5. Until then the inboxes' security rests on the interface contract: they accept only finalized roots, and a frozen client reverts.
- **medusa** 1.5.1 has no seed setting. Its runs are bounded by call count, not fixed by seed; echidna's run is seeded.
- **Governance:** owner powers (rate limit, pause, app registration) are trusted. See the threat model.

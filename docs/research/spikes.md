# Phase 1 spikes: facts the v2 design depends on

Date: 2026-12-21. Each spike answers one question that the v2 protocol specification relies on. Every answer is labelled:

- **Verified:** observed by running the stated command against real data.
- **Inferred:** read from source code or specs, not yet observed end to end.
- **Blocked:** could not be checked.

Commands assume the repository root, with a running local devnet (`make devnet-up`).

## Environment

| Item | Version |
|---|---|
| Neutron | v11.1.0, commit `c8c561170bbd0fe1c2f729c0f17fa280c731b1d8`, built from source in `devnet/neutron/Dockerfile` |
| CometBFT | v0.38.21 (Neutron's dependency, and the version used in `tools/`) |
| Local network | 4 validators (Ed25519), chain `tessera-local-1`, vote extensions enabled from height 1 |
| CosmWasm optimizer | `cosmwasm/optimizer:0.17.0`, pinned by digest `sha256:7e0b9229…7d7f85` (rustc 1.86) |
| go-ethereum | v1.17.11 |
| consensus-specs | commit `518f3954360f78c6f9842d5d16169720aa3490fd` (2026-12-18) |
| Sepolia endpoints | public publicnode execution RPC and beacon API |

## Summary

| # | Question | Answer | Status |
|---|---|---|---|
| S1 | IAVL key of a raw CosmWasm storage entry | `0x03 ‖ contract address (32 bytes, no length prefix) ‖ storage key` | Verified |
| S2 | Which ICS23 specs verify a Neutron proof | `IavlSpec` (wasm store), then `TendermintSpec` (multistore), against the app hash in header H+1 | Verified |
| S3 | What CometBFT validators sign, and how it is verified | Varint-delimited protobuf `CanonicalVote`; Ed25519 with ZIP-215 rules | Verified |
| S4 | Gloas light-client proof layout | Finality branch at gindex 735; execution block hash at gindex 2856 (bid `parent_block_hash`) | Verified on live Sepolia |
| S5 | Local Ethereum devnet with the Gloas light-client server | Not needed: Sepolia → Neutron tests use recorded real Sepolia data | Decision |
| S6 | Per-transaction gas limit on Sepolia | Execution gas capped at 16,777,216 minus intrinsic gas (EIP-7825 / EIP-8037); block gas limit 199,609,569 | Cap inferred; block limit verified |
| S7 | Cost of verifying a sync-committee signature on Neutron | 559,375 gas for a real 485-signer aggregate | Verified |
| S8 | Public Cosmos testnet | `pion-1` unreachable; `dorado-1` meets every requirement | **Measured** |
| S9 | Solidity Ed25519 implementation | No audited ZIP-215 implementation exists; one verification costs about 0.75M gas with the reviewed library, 0.5M with the Phase 4 implementation | See S9 |

---

## S1: raw storage key layout (verified)

**Method.** A probe contract (`tools/spikes/store-probe`) writes one value with each storage shape a contract can use. We built it with the pinned optimizer, stored and executed it on the localnet, read its state back, and queried the IAVL key with `prove=true`.

**What the chain stored:**

| Write | Contract-level key | Stored value |
|---|---|---|
| `Map<&[u8], u8>` named `c`, 32-byte key | `0001 63 ‖ key`: 2-byte big-endian namespace length, the namespace, then the key | `31` (JSON `1`) |
| `Item<u64>` named `item` | `6974656d` (the bare name) | `3432` (JSON `42`) |
| `deps.storage.set(b"rawkey", [0x01])` | `7261776b6579` | `01` |

**IAVL key.** `abci_query /store/wasm/key` returned the value for `0x03 ‖ addr ‖ key`, where `addr` is the 32-byte contract address. The same query with a 1-byte length before the address returned nothing.

**Consequences for the design:**
- The Neutron outbox writes its commitment with a raw `storage.set(commitmentKey(id), [0x01])`. A `cw-storage-plus` value would be stored as JSON text, adding an encoding step the Ethereum-side verifier would have to reproduce.
- The commitment key layout is defined in the spec. It is not left to a storage library.

## S2: ICS23 proof verification (verified)

**Method.** `tools/spikes/ics23check` checks a real proof with the official `cosmos/ics23` Go library (v0.11.0):

```
go run ./tools/spikes/ics23check http://127.0.0.1:26657 <abci_query response JSON>
```

**Result (localnet, query height 225):**
- The `ics23:iavl` proof calculates the wasm store root. `VerifyMembership(IavlSpec, storeRoot, …)` passes.
- The `ics23:simple` proof binds `"wasm" → storeRoot` to the header's app hash. `VerifyMembership(TendermintSpec, appHash, …)` passes, using the app hash in **header 226, i.e. H+1**.
- Negative controls fail as they should: a flipped value bit and a flipped key bit are both rejected.

**Leaf format** (IAVL): hash SHA-256, key not prehashed, value prehashed with SHA-256, length `VAR_PROTO`, prefix `0002ae03`. The 4 inner steps of the IAVL proof and 3 of the multistore proof are the measured depths for this state. They are not constants.

**Consequences for the design:**
- The leaf prefix encodes the node's height, size and version, so it differs between leaves. The Solidity verifier must check the spec's rules (leaf prefix starts with `0x00`; inner-node prefix lengths stay within the spec's bounds). It must not compare against a fixed value.
- A proof for state at height H is checked against the app hash in header H+1, so the light client must hold header H+1 before the message can execute.

## S3: CometBFT vote signatures (verified)

**Source** (CometBFT v0.38.21):
- `crypto/ed25519/ed25519.go:27-28`: verification uses `VerifyOptionsZIP_215`.
- `types/canonical.go:57`: `CanonicalizeVote` keeps type, height, round, block ID, timestamp and chain ID. It drops the validator index and address and all vote-extension fields.
- `types/vote.go:148`: the sign-bytes are that message, protobuf-encoded with a varint length prefix.

**Method.** `tools/spikes/cometsig` rebuilds the sign-bytes of every vote in a real localnet commit and verifies each signature:

```
go run ./tools/spikes/cometsig http://127.0.0.1:26657 <height>
```

**Result (height 338, vote extensions enabled):**
- 4/4 signatures verify, and `VerifyCommitLight` passes.
- `header.Hash()` equals the commit's block ID, and the validator-set hash matches the header.
- A flipped signature byte is rejected.

Vote 0's 116 sign-bytes decode as:

| Bytes | Field |
|---|---|
| `73` | length prefix (115) |
| `08 02` | type = precommit |
| `11` + 8 bytes LE | height (`sfixed64`) |
| *(absent)* | round = 0: proto3 omits zero values |
| `22 48 …` | `CanonicalBlockID`: hash, then part-set header |
| `2a 0b 08… 10…` | timestamp: varint seconds, then varint nanos |
| `32 0f …` | chain ID |

**Consequences for the design:**
- The Solidity encoder must omit zero-valued fields exactly as protobuf does (round 0, nanos 0). The fixtures include round-0 and multi-round cases.
- Vote extensions are signed separately (`CanonicalVoteExtension`) and are not part of commit signatures. Header verification does not depend on Slinky data.
- Real commits contain **absent** votes. In the localnet fixtures, one of the four validators is often absent. Voting power must be counted only over `BlockIDFlagCommit` signatures.

## S4: Gloas light-client layout (verified on live Sepolia)

**Spec** (consensus-specs `specs/gloas/light-client/sync-protocol.md`):
- `LightClientHeader` is `{beacon, execution_block_hash, execution_branch}`.
- With ePBS (EIP-7732), the execution hash comes from `signed_execution_payload_bid.message.parent_block_hash`, at `EXECUTION_BLOCK_HASH_GINDEX_GLOAS = 2856`. That is the last **delivered** payload, one slot behind the beacon block.
- `FINALIZED_ROOT_GINDEX_GLOAS = 735`, `CURRENT_SYNC_COMMITTEE_GINDEX_GLOAS = 2945`, `NEXT_SYNC_COMMITTEE_GINDEX_GLOAS = 2946`.

**Live data** (Sepolia beacon `finality_update`, finalized slot 11843840):
- Fork `gloas`: `GLOAS_FORK_EPOCH = 353024`, `GLOAS_FORK_VERSION = 0x90000076`.
- `genesis_validators_root = 0xd8ea171f3c94aea21ebc42a1ed61052acf3f9209c00e4efbaaddac09ed9b8078`.

**Checks:**

| Check | Result |
|---|---|
| Finality branch, 9 nodes, gindex 735 → attested state root | pass |
| Execution branch, 11 nodes, gindex 2856 → body root (finalized and attested headers) | pass |
| Sync participation 485/512 (≥ 342 needed) | pass |
| Tampered execution hash | rejected |

The finalized execution hash `0x7cb7…b3e7` is Sepolia block **12383210**. `tools/spikes/ethheader` re-encodes its header with go-ethereum v1.17.11:
- The header has 23 RLP fields, including `blockAccessListHash` and `slotNumber`.
- keccak256(RLP) equals the finalized hash.
- RLP field 3 is the state root `0xaed4…5857`.

**Consequences for the design:**
- The Neutron light client proves an execution block hash, then a relayer-supplied RLP header that hashes to it, then reads the state root from field 3. It never needs to know the full header field list.
- Header fields change with forks (Amsterdam added two), so the relayer must use an up-to-date go-ethereum to rebuild the RLP. The contract treats the RLP as opaque apart from field 3.
- Bridged messages become provable once their block is the parent of a finalized beacon block, about two epochs after inclusion. The latency model in the benchmarks must say so.

## S5: local Ethereum devnet (decision)

A local beacon chain running Gloas with the light-client server would add a large, fast-moving dependency. Everything Sepolia → Neutron needs is available from real Sepolia data: finality updates, bootstraps, execution headers and `eth_getProof`. `tools/fixturegen beacon` records it with a provenance block.

Sepolia → Neutron tests therefore use recorded real data, plus live read-only checks. Solidity unit tests use anvil.

## S6: gas limits on Sepolia

- **Block gas limit, verified:** 199,609,569 (`0xbe5cce1`, latest block, 2026-12-21).
- **Per-transaction cap, inferred:** Sepolia headers carry `blockAccessListHash`, so Amsterdam is active.
  - go-ethereum v1.17.11 then caps a transaction's **execution** gas at `MaxTxGas − intrinsic = 2^24 − intrinsic` (16,777,216 − intrinsic). Gas above that goes to the EIP-8037 state-gas reservoir (`core/state_transition.go:528-538`, `params/protocol_params.go:31`).
  - `eth_call` and `eth_estimateGas` on a public RPC skip this cap, so a live transaction is needed to observe it. That check is scheduled for Phase 4, when testnet ETH is available.
- **Consequence:** verifying many Ed25519 signatures in one transaction is bounded by about 16.7M execution gas. At about 0.75M per signature (S9), that is roughly 20 signatures, while CometBFT commits commonly carry 100 or more. The Phase 4 implementation costs about 0.53M per signature inside a full commit check, measured as a transaction under Osaka rules. The cap is crossed at 32 signatures: 31 fit (Phase 8, [BENCHMARKS.md](../../BENCHMARKS.md)). This is the measured motivation for optimistic single-signature fraud proofs.

## S7: BLS sync-committee verification on Neutron (verified)

**Method.** `tools/spikes/bls-probe` aggregates participant public keys with `bls12_381_aggregate_g1`, hashes the signing root to G2 using Ethereum's proof-of-possession ciphersuite, and checks `e(g1, sig) = e(aggPK, H(m))` with `bls12_381_pairing_equality`.

**Input:**
- The real Sepolia sync aggregate from the S4 update: 485 of 512 signers.
- The committee taken from the light-client bootstrap at the finalized root.
- The signing root computed per consensus-specs with `DOMAIN_SYNC_COMMITTEE`, the Gloas fork version and the genesis validators root.

**Result on the Neutron v11.1.0 localnet:**

| Case | Result | `gas_used` |
|---|---|---|
| Valid aggregate | success | **559,375** |
| Signing root replaced with zeros | rejected ("sync committee signature invalid") | 559,367 |

This gas covers the whole transaction, including about 33 KB of public keys in the message.

**Consequence:** the Ethereum light client on Neutron can verify every update in full, with no optimistic shortcut. Storing the committee once per period, instead of sending it with every update, will cut the per-update cost further.

## S8: the public Cosmos testnet (measured)

Both RPC endpoints listed in `cosmos/chain-registry` (`testnets/neutrontestnet/chain.json`) returned nothing on 2026-12-21. The validator count and key types are unknown. As agreed, development continues on the local devnet, and the testnet is checked at deploy time; if pion-1 is gone, another Cosmos testnet with wasmvm ≥ 2.1 and Token Factory will be used.

**Checked again on 2026-12-23.** `pion-1`'s endpoints returned HTTP 522 or did not resolve. The other testnets in the registry were queried directly:

| Testnet | Result |
|---|---|
| Fetch.ai `dorado-1` | All requirements met; the token costs 1 TESTFET to create |
| XION | Creating a token costs 1,000 XION |
| MANTRA | Creating a token costs 352 MANTRA; the faucet held 29 |
| Osmosis | Uploading contracts is restricted |
| Nibiru | No BLS12-381 host functions |

**`dorado-1`, measured:** CometBFT 0.38.19, wasmd 0.61.11, 4 validators with Ed25519 keys, blocks about 5.6 s apart, 21-day unbonding, minimum gas price 10⁹ atestfet. The four contracts upload in simulation (2,109,250, 2,173,415, 2,579,807 and 2,304,728 gas), and so does creating a token. The relayer's header code rebuilt live headers, adjacent and 500 blocks apart, with every signature valid. Store proofs have the expected `ics23:iavl` and `ics23:simple` steps.

**Not covered by simulation:** creating the contracts, and a light-client update with real BLS checks. A simulation does not keep uploaded code, so both need real transactions.

## S9: Solidity Ed25519 (measured; library decision pending)

**Requirement.** The on-chain fraud-proof verifier must accept **exactly** the signatures CometBFT accepts: ZIP-215, with cofactored verification, non-canonical point encodings accepted, and S < L required.
- If it is **stricter**, a malicious validator can put a ZIP-215-valid but RFC-8032-invalid signature into a real commit. A challenger could then "prove" it invalid and slash an honest relayer.
- If it is **looser**, a forged signature survives a challenge.

**Candidates reviewed:**

| Library | License | Audit | Semantics | Fit |
|---|---|---|---|---|
| chengwenxi/Ed25519 (`34d8c57`, 2021) | Apache-2.0 | none | RFC 8032 strict (cofactorless; rejects S ≥ L) | Field arithmetic and SHA-512 reusable; verify equation differs from ZIP-215 |
| FreshCryptoLib `FCL_eddsa.sol` (`b1bf47c4`) | MIT | none (README: "FCL has no audit") | RFC 8032 | Takes Weierstrass-form keys, not 32-byte Ed25519 keys |

**Gas, measured with Foundry (solc 0.6.12, optimizer 200 runs):** one RFC 8032 vector verified, plus one tampered-message rejection, cost 1,506,706 gas. That is about **0.75M per verification**, far below the S6 cap.

**Recommendation, awaiting approval before Phase 4:**
- Write `Ed25519.sol` implementing ZIP-215 exactly. Reuse chengwenxi's Apache-2.0 field arithmetic and SHA-512, ported to Solidity 0.8 with attribution in `NOTICE`.
- Prove equivalence with:
  - the ZIP-215 test vectors;
  - RFC 8032 and Wycheproof vectors;
  - differential fuzzing against `curve25519-voi`, the library CometBFT uses;
  - the full contract audit gate.

**Outcome (Phase 4).** The library was written from the specifications instead of ported, so no upstream code or `NOTICE` entry is needed: `contracts-evm/src/libraries/Ed25519.sol` and `Sha512.sol`. Equivalence is shown by the 1264-case vector file `test-vectors/ed25519.json`, whose expected results come from CometBFT's `crypto/ed25519` (curve25519-voi, ZIP-215 options), and the audit gate. One verification of a 128-byte message executes in 500,286 gas (solc 0.8.24, cancun gas rules, optimizer 200 runs). Phase 8 re-measured it as a whole transaction under Sepolia's Osaka gas rules: see [BENCHMARKS.md](../../BENCHMARKS.md).

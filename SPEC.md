# Tessera protocol specification, v2

Status: **implemented** and deployed on Sepolia and Fetch.ai's `dorado-1` testnet ([evidence](docs/demo-evidence.md)). Last changed: 2026-12-23.

This document is normative for the v2 contracts, relayer and frontend. The key words MUST, MUST NOT, SHOULD and MAY are used as in RFC 2119. Every byte format here is pinned by a test vector in the repository (see [§11](#11-conformance-and-test-vectors)). If this document and a test vector disagree, it is a bug in one of them, and the build fails.

Design rationale is in the ADRs (`docs/adr/`). The threat model is in [`docs/threat-model.md`](docs/threat-model.md). The facts this specification relies on were measured in [`docs/research/spikes.md`](docs/research/spikes.md), referred to below as S1–S9.

## Contents

1. [Scope](#1-scope)
2. [System overview](#2-system-overview)
3. [Invariants](#3-invariants)
4. [Identifiers and messages](#4-identifiers-and-messages)
5. [Commitments](#5-commitments)
6. [Neutron → Sepolia: Tendermint light client and ICS23 proofs](#6-neutron--sepolia)
7. [Sepolia → Neutron: Ethereum light client and MPT proofs](#7-sepolia--neutron)
8. [tUSDC application](#8-tusdc-application)
9. [Roles, economics and parameters](#9-roles-economics-and-parameters)
10. [Governance, safety rails and upgrades](#10-governance-safety-rails-and-upgrades)
11. [Conformance and test vectors](#11-conformance-and-test-vectors)
12. [Requirements index](#12-requirements-index)

---

## 1. Scope

**Goal.** Move tUSDC between Ethereum Sepolia and Neutron. Every message is accepted only after it has been checked against the source chain's consensus, by code running on the destination chain.

**In scope:**
- one Ethereum network and one CometBFT network per deployment;
- the general message layer (Outbox, Inbox, light clients);
- the tUSDC application;
- permissionless relaying;
- testnet deployment.

**Out of scope:**
- mainnet and real funds;
- assets other than tUSDC;
- zero-knowledge proving;
- multi-round interactive fraud games;
- upgradeable proxies.

## 2. System overview

<!-- diagram: docs/diagrams/overview.mmd -->
```mermaid
flowchart LR
  subgraph S[Ethereum Sepolia]
    SO[TesseraOutbox]
    SI[TesseraInbox]
    TLC[TendermintLightClient]
    BM[BondManager]
    BV[BridgeVault]
    T[TUSDC]
  end
  subgraph N[Neutron]
    NO[outbox]
    NI[inbox]
    ELC[eth-light-client]
    MINT[bridge-mint]
  end
  BV -- send --> SO
  SO -. "MPT storage proof" .-> NI
  NI -- state_root --> ELC
  NI -- on_message --> MINT
  MINT -- send --> NO
  NO -. "ICS23 proof" .-> SI
  SI -- consensus state --> TLC
  TLC -- lock / slash --> BM
  SI -- onMessage --> BV
  BV -- transfer --> T
```

Off-chain relayers carry headers, light-client updates and proofs. They are untrusted for safety: every item they deliver is re-verified on-chain. A relayer can delay a message but cannot forge one. Users can deliver their own messages ([R-LIVE-1](#12-requirements-index)).

### 2.1 Host chain of the CosmWasm side

This document calls the CosmWasm side **Neutron**, the chain it was designed on and is tested against. The contracts use nothing specific to Neutron. Any CometBFT chain can host that side if it has:

- Ed25519 validators, and an IAVL store under a simple-Merkle multistore (§5.3);
- CosmWasm 2.1 or later with the BLS12-381 host functions (§7);
- the Token Factory module with the `osmosis.tokenfactory.v1beta1` messages (§8), open to contracts;
- secp256k1 accounts, and permission for the deployer to upload code;
- a block gas limit of at least <!-- v:cosmos_max_gas -->6,000,000<!-- /v -->, the most a Tessera transaction may ask for.

What differs between such chains is in the manifest, `deployments/<network>.json`, under `neutron.chain`: display name, bech32 prefix, fee denom and its symbol and decimals, and gas price. The relayer and the website read it from there. In the manifest, the database, the API and the event names, the side is called `neutron` whichever chain hosts it. The parameters of a deployment are in `deployments/config/<network>.json`; the reasons for the public testnet's choice are in [ADR 9](docs/adr/0009-fetchai-testnet-for-the-public-deployment.md).

## 3. Invariants

| ID | Invariant |
|---|---|
| I-1 | **Supply.** The wrapped tUSDC supply on Neutron is ≤ the tUSDC held by `BridgeVault` on Sepolia, at every finalized state of both chains (modulo messages in flight, which can only make the left side smaller). |
| I-2 | **Single execution.** A `messageId` is executed at most once on its destination chain. |
| I-3 | **Authenticity.** A message is executed only if its commitment is proven against a source-chain state root that the destination light client has accepted as final. |
| I-4 | **Source binding.** An application accepts a message only from the `(srcDomain, srcApp)` pair registered for it. |
| I-5 | **Ordering-free.** Messages need not be executed in nonce order. Each message is independent. |
| I-6 | **Liveness.** Header relaying, light-client updates and message execution are permissionless. |
| I-7 | **Accountability.** A Tendermint header containing an invalid counted signature can be rejected within the challenge window by anyone, and its submitter loses the locked bond. |
| I-8 | **Freeze on conflict.** If two different headers are finalized for the same height, the Tendermint light client freezes and no message can be executed against it. |
| I-9 | **Clean recovery.** After the Tendermint light client is recovered, no state finalized and no header submitted before the recovery is ever used again. |

## 4. Identifiers and messages

### 4.1 Domains

A domain identifies a chain. It is the keccak-256 of the chain's [CAIP-2](https://chainagnostic.org/CAIPs/caip-2) identifier, as UTF-8 bytes:

```
domain = keccak256(utf8(caip2))
```

| Chain | CAIP-2 | Domain |
|---|---|---|
| Ethereum Sepolia | `eip155:11155111` | `0xafa90c317deacd3d68f330a30f96e4fa7736e35e8d1426b2e1b2c04bce1c2fb7` |
| Neutron testnet | `cosmos:pion-1` | `0x3f84bc396ef567e53d1f75cb91f8e8db407010452825929f9882e4e59a5c9695` |
| Local anvil | `eip155:31337` | `0x318e51c37247d03bad135571413b06a083591bcc680967d80bf587ac928cf369` |
| Local Neutron devnet | `cosmos:tessera-local-1` | `0x680d87c9ef30e72f2b07db463c368915636b2aa4f9e559aa1caea1b9ab9d4da1` |

Each contract stores its own domain as an immutable constructor or instantiate parameter.

### 4.2 Application addresses

An application address is a `bytes32`:
- **EVM:** the 20-byte address, left-padded with 12 zero bytes.
- **CosmWasm:** the 32-byte canonical contract address. Neutron contract addresses are 32 bytes (S1).

### 4.3 Message

| Field | Type | Meaning |
|---|---|---|
| `version` | `uint8` | Protocol version. MUST be `1`. |
| `srcDomain` | `bytes32` | Source chain domain |
| `srcApp` | `bytes32` | Sending application |
| `nonce` | `uint64` | Assigned by the source Outbox: 0, 1, 2, … per Outbox |
| `dstDomain` | `bytes32` | Destination chain domain |
| `dstApp` | `bytes32` | Receiving application |
| `payload` | `bytes` | Application data. At most 1024 bytes. |

### 4.4 Message ID

```
messageId = keccak256(abi.encode(
    uint8   version,
    bytes32 srcDomain,
    bytes32 srcApp,
    uint64  nonce,
    bytes32 dstDomain,
    bytes32 dstApp,
    bytes32 keccak256(payload)))
```

The encoding is the Solidity ABI encoding of seven static values: 7 × 32 = 224 bytes, each value right-aligned in its word. Non-Solidity implementations build the 224 bytes directly. Hashing the payload first keeps the preimage fixed-size.

## 5. Commitments

When an application sends a message, the source Outbox writes a **commitment**: the value `1` at a storage location derived from `messageId`. The destination proves that this storage entry exists in the source chain's finalized state.

### 5.1 Sepolia Outbox storage ([ERC-7201](https://eips.ethereum.org/EIPS/eip-7201))

```solidity
/// @custom:storage-location erc7201:tessera.storage.Outbox
struct OutboxStorage {
    mapping(bytes32 messageId => uint256) commitments; // slot offset 0
    uint64 nonce;                                     // slot offset 1
}
```

- Namespace base: `keccak256(abi.encode(uint256(keccak256("tessera.storage.Outbox")) - 1)) & ~bytes32(uint256(0xff))`
  `= 0x4b64ee5fb91616de713c69291232571dc49e68e781e8e6926d50f69c030d5300`
- Commitment slot: `slot(id) = keccak256(abi.encode(id, base))`
- Value: `1`. In the storage trie this is the RLP encoding of the integer 1, a single byte `0x01`.

### 5.2 Neutron outbox storage

The outbox writes the raw store entry `0x01 ‖ messageId` → `0x01` (33-byte key, 1-byte value) with `deps.storage.set`.
- The `0x01` key prefix cannot collide with `cw-storage-plus` keys: map namespaces start with a 2-byte length (`0x00..`), and items use printable names.
- The value is a raw byte, not JSON (S1).

The full IAVL key in the `wasm` store is:

```
iavlKey(id) = 0x03 ‖ outboxAddress (32 bytes) ‖ 0x01 ‖ messageId
```

## 6. Neutron → Sepolia

### 6.1 TendermintLightClient state

A **consensus state** is `{ appHash: bytes32, validatorsHash: bytes32, nextValidatorsHash: bytes32, timestampNs: uint64 (Unix nanoseconds) }`, keyed by height. Nanoseconds keep header times exactly as CometBFT orders them; `timestampNs == 0` means no state is stored at that height.

**Immutable parameters:**

| Parameter | Testnet value | How chosen |
|---|---|---|
| `chainId` | `dorado-1` (devnet: `tessera-local-1`) | Source chain (§2.1) |
| `trustingPeriod` | 2/3 of the source chain's unbonding period: 20 min on the devnet (30-min unbonding), 14 days on the testnet (21-day unbonding); the deployment command refuses a longer one | CometBFT light-client guidance |
| `maxClockDrift` | 10 s | CometBFT default |
| `challengeWindow` (W) | 60 s (devnet tests also use 30 s and 300 s) | ≥ 5 Sepolia slots, so a watcher has several blocks to land a challenge |
| `minBond` | 0.01 ETH | Testnet: cheap to obtain. Mainnet sizing is in [§9.3](#93-bond-sizing). |

The client is seeded at deployment with one trusted consensus state (the checkpoint). Its height, time and block hash are recorded in `deployments/records/<network>.json`.

### 6.2 Header submission

`submitHeader(uint64 trustedHeight, HeaderSubmission sub)`

The caller MUST have at least `minBond` unlocked in `BondManager`. That amount is locked to the pending header.

**`HeaderSubmission` fields:**
- `header`:
  - `height`, `time` (seconds and nanos), `chainId`;
  - `validatorsHash`, `nextValidatorsHash`, `appHash`;
  - `otherLeaves[8]`: the 32-byte RFC 6962 leaf hashes of the remaining header fields (version, last_block_id, last_commit_hash, data_hash, consensus_hash, last_results_hash, evidence_hash, proposer_address), in header field order.
- `commit`: `round`, `blockId` (hash, partSetHeader total and hash), and `signatures[]`, each `{flag, timestamp seconds and nanos, signature (64 bytes)}`.
- `validators[]`: the validator set at `height`, each `{pubKey (32 bytes Ed25519), votingPower}`, in the set's canonical order.
- `trustedValidators[]`: required only when `height > trustedHeight + 1`; same format, the trusted state's *next* validator set.
- `trustedIndex[]`: required only when `height > trustedHeight + 1`, with one entry per commit signature: the index of the same public key in `trustedValidators`, or `type(uint256).max` for none.

**Checks performed at submission (all MUST pass, or the call reverts):**

1. The client is not frozen. A consensus state exists and is finalized at `trustedHeight`, and `trusted.timestampNs / 1e9 + trustingPeriod > block.timestamp`.
2. `header.chainId == chainId`, `header.height > trustedHeight`, `header.timeNanos < 1e9`, `header.time > trusted.timestampNs` (in nanoseconds), `header.timeSeconds < block.timestamp + maxClockDrift`.
3. No consensus state is finalized at `header.height`.
4. **Header hash.** The CometBFT header hash ([§6.3](#63-cometbft-encodings)) of `header` equals `commit.blockId.hash`.
5. **Validator set.** `merkleRoot(validators) == header.validatorsHash`, and `signatures.length == validators.length`.
6. **Adjacent header** (`height == trustedHeight + 1`): `header.validatorsHash == trusted.nextValidatorsHash`.
7. **Non-adjacent header:** `merkleRoot(trustedValidators) == trusted.nextValidatorsHash`. Then sum the power of trusted validators whose public key equals the public key of a commit signature with flag `Commit`, located through `trustedIndex`. Each trusted index is counted at most once (bitmap). The sum must satisfy `3 × sum > total(trustedValidators)` (trust level 1/3).
8. **Quorum.** The power of validators whose signature has flag `Commit` must satisfy `3 × sum > 2 × total(validators)`.
9. Every flag is `Absent` (1), `Commit` (2) or `Nil` (3). Signatures with flag `Absent` are empty.
10. **Size.** `abi.encode(trustedHeight, sub)` is at most <!-- v:max_submission -->120,000<!-- /v --> bytes (`MAX_SUBMISSION_SIZE`). A challenge carries the whole submission, and nodes refuse a transaction above 128 KiB, so a larger header could never be challenged. This also bounds `trustedValidators` and `trustedIndex` of an adjacent header, which no other check reads.

The client stores `pending[id] = {submissionHash = keccak256(abi.encode(trustedHeight, sub)), submitter, height, deadline = block.timestamp + W, consensusState}`, where `id = keccak256(abi.encode(height, header hash, submitter, block.number))`.

It then emits `HeaderSubmitted` and `SubmissionPublished(id, abi.encode(trustedHeight, sub))`. The second event carries the exact preimage of `submissionHash`, which a challenge must present ([§6.4](#64-signature-challenge)). Publishing it in a log is what makes A-3 sufficient: any watcher can rebuild the submission from `eth_getLogs`, which every RPC serves. Transaction calldata is not enough, because a contract or an EIP-7702 account can call `submitHeader` internally with the submission computed from other input.

**What is not checked at submission:** the Ed25519 signatures. This is the optimistic step. Checking one costs <!-- v:ed25519_gas -->530,814<!-- /v --> gas: one verification over a 128-byte message, as a transaction under Sepolia's Osaka gas rules. Checking every signature of a commit therefore passes the 2^24 per-transaction cap (S6): it fits up to <!-- v:full_verify_fits -->31<!-- /v --> signatures and not at <!-- v:full_verify_exceeds -->32<!-- /v --> (measured per N; [BENCHMARKS.md](BENCHMARKS.md), `contracts-evm/snapshots/`).

### 6.3 CometBFT encodings

These encodings follow CometBFT v0.38.21 (S3) and are pinned by fixtures generated with CometBFT's own Go types (`tools/fixturegen`).

**Simple Merkle tree (RFC 6962):**
- `leaf(x) = sha256(0x00 ‖ x)`
- `inner(l, r) = sha256(0x01 ‖ l ‖ r)`
- Over `n` items, split at `k`, the largest power of two smaller than `n`.
- An empty tree hashes to `sha256("")`.

**Header hash:** the Merkle root of 14 leaves, in this order:
1. version
2. `cdcEncode(chain_id)`
3. `cdcEncode(height)`
4. time (protobuf `Timestamp`)
5. last_block_id
6. last_commit_hash
7. data_hash
8. `cdcEncode(validators_hash)`
9. `cdcEncode(next_validators_hash)`
10. consensus_hash
11. `cdcEncode(app_hash)`
12. last_results_hash
13. evidence_hash
14. proposer_address

`cdcEncode` is the protobuf encoding of the gogoproto wrapper type (`StringValue`, `Int64Value`, `BytesValue`): field 1, omitted when zero. The contract computes the six leaves it relies on (2, 3, 4, 8, 9, 11) and uses `otherLeaves` for the rest.

**Validator set hash:** the Merkle root over each validator's `SimpleValidator` protobuf encoding:

```
0x0a 0x22 0x0a 0x20 <pubkey 32 bytes> 0x10 <varint votingPower>
```

**Vote sign-bytes** for signature `i`: the varint-length-prefixed protobuf `CanonicalVote` with these fields:
- `type = 2` (precommit), field 1, varint;
- `height`, field 2, `sfixed64`;
- `round`, field 3, `sfixed64`, omitted when 0;
- `block_id`, field 4: `CanonicalBlockID{hash, part_set_header{total, hash}}`;
- `timestamp`, field 5: the signature's own timestamp;
- `chain_id`, field 6.

Zero-valued scalar fields (`round` 0) are omitted, as in protobuf (S3). `timestamp` and `part_set_header` are non-nullable gogoproto fields, so they are always emitted, even when zero. Vote extensions are not part of these bytes.

### 6.4 Signature challenge

`challengeSignature(bytes32 pendingId, uint64 trustedHeight, HeaderSubmission sub, uint256 index)`

1. The pending header exists, `block.timestamp < deadline`, and `keccak256(abi.encode(trustedHeight, sub)) == submissionHash`.
2. `sub.commit.signatures[index].flag == Commit`.
3. Verify the Ed25519 signature of `validators[index].pubKey` over the vote sign-bytes for `index`, using ZIP-215 rules ([§6.5](#65-ed25519-verification-rule)).
   - **Invalid:** the pending header is deleted. The submitter's locked `minBond` is slashed: `minBond / 2` to `msg.sender`, the rest to the burn address `0x000000000000000000000000000000000000dEaD`. Emits `HeaderRejected(pendingId, index, challenger)`.
   - **Valid:** revert with `SignatureValid(index)`. The challenger loses only gas.

The submission checks do not bound `round` or a vote's `timeSeconds` and `timeNanos`, and step 3 encodes any value of their types. A watcher MUST encode them the same way, including values CometBFT itself refuses, and MUST NOT treat a header it could not check as valid.

### 6.5 Ed25519 verification rule

Verification MUST be exactly ZIP-215, the rule CometBFT uses (S3, `crypto/ed25519/ed25519.go:27-28`):

- `A` and `R` are decoded from 32 bytes, **accepting non-canonical y-coordinates** (y ≥ p), as long as the encoding decodes to a curve point.
- `S` MUST be < ℓ (the group order) after decoding as a little-endian integer.
- `k = SHA-512(R_bytes ‖ A_bytes ‖ M) mod ℓ`, using the encodings as given (not re-encoded).
- Accept if and only if `[8]([S]B − R − [k]A) = O` (the cofactored equation).

A verifier that is stricter would let a challenger slash an honest relayer. One that is looser would let a forged header survive a challenge. Conformance is tested against the ZIP-215 vectors, RFC 8032 and Wycheproof vectors, and by differential fuzzing against `curve25519-voi`.

### 6.6 Finalization and misbehaviour

`finalize(bytes32 pendingId)`: anyone may call it once `block.timestamp ≥ deadline`.
- If the client is frozen, or was recovered after the header was submitted (the pending header's `epoch` is not the current one): the pending header is discarded, the submitter's bond is unlocked, and `HeaderDiscarded(pendingId)` is emitted. Nothing is stored.
- If no consensus state is finalized at `height`: store it, unlock the submitter's bond, and emit `HeaderFinalized(height, appHash)`.
- If a **different** consensus state is already finalized at `height`: set `frozen = true` and emit `Misbehaviour(height)`. A frozen client accepts no submissions or executions until the owner recovers it ([§10](#10-governance-safety-rails-and-upgrades)).
- If an **identical** one exists: just unlock the bond.

Header states: `Pending → Finalized`, `Pending → Rejected`, `Pending → Discarded`, and `Finalized + conflicting Finalized → Frozen`.

A conflict is found only between headers that were pending at the same time: once a height is finalized, `submitHeader` refuses another header for it (check 2). A forged header that outlives its window is therefore stopped by `freeze()` ([§10](#10-governance-safety-rails-and-upgrades)), not by submitting the real one.

### 6.7 ICS23 message proof (verified on Sepolia)

`TesseraInbox.execute(Message m, uint64 height, Ics23.WasmProof proof)`

`Ics23.WasmProof` holds two existence proofs, `iavl` and `multistore`, each `{key, value, leafPrefix, path: InnerOp[]{prefix, suffix}}`. The relayer flattens the protobuf `CommitmentProof`s into this ABI form; the contract recomputes every hash, so a wrong flattening cannot be accepted. The relayer obtains them from `abci_query` at height `height − 1` on path `/store/wasm/key`, with `prove = true` (S1, S2).

**Checks:**

1. The light client is not frozen and has a finalized consensus state at `height`. Call its `appHash` *R*.
2. `iavl.key == iavlKey(messageId(m))` and `iavl.value == 0x01`. The contract computes both; it does not take them from the proof.
3. Compute the store root `r` from `iavl` under **IavlSpec**, mirroring ics23 v0.11.0 `ExistenceProof.Verify` exactly (no stricter, no looser):
   - leaf: hash SHA-256, key not prehashed, value prehashed with SHA-256, length `VAR_PROTO`;
   - `leaf.prefix` starts with `0x00` and encodes height 0, size 1 and a version (validated as `validateIavlOps` does);
   - inner: `childOrder [0, 1]`, `childSize 33`, prefix length between 4 and 12 (plus 33 for a left child); the prefix does not start with `0x00`; the suffix length is a multiple of 33; height, size and version are validated per layer.
4. `multistore.key == "wasm"` and `multistore.value == r`. Compute the root under **TendermintSpec**: leaf prefix starts with `0x00`, value prehashed with SHA-256, length `VAR_PROTO`; inner prefix 1 to 33 bytes, not starting with `0x00`; suffix a multiple of 32 bytes.
5. The computed root equals *R*.
6. `m.version` is 1, the payload is at most 1024 bytes, and `m.dstApp` is an EVM address (top 12 bytes zero). `executed[messageId]` is false. `m.dstDomain` is this chain and `m.srcDomain` is the Neutron domain. The destination app then accepts the call only from the inbox and only for its registered `(srcDomain, srcApp)`.
7. Effects, then interactions: set `executed[messageId] = true`, then call `IApp(dstApp).onMessage(srcDomain, srcApp, payload, msg.sender)` with reentrancy protection.

The relayer and any user can build the proof. The proof binds to state at `height − 1` because a CometBFT header at `H + 1` carries the app hash produced by executing block `H` (S2).

## 7. Sepolia → Neutron

### 7.1 eth-light-client

This contract follows consensus-specs `sync-protocol.md` for the Gloas fork (S4), finalized-update path only.

Light-client objects use the beacon API field names (`/eth/v1/beacon/light_client/*`), with `0x` prefixes removed and slots as decimal strings, so a relayer passes them through unchanged. Constants are Sepolia's (mainnet preset): 32 slots per epoch, 256 epochs per sync-committee period, 12 s per slot, 512 committee members.

**Instantiation** takes:
- `owner`, `genesis_validators_root` and `genesis_time` (to know the current slot);
- the fork schedule (`[{epoch, version}]`, epochs strictly increasing). The bootstrap MUST be in the last fork listed, whose SSZ layout (Gloas) the contract implements;
- `trusted_block_root` (weak-subjectivity checkpoint, recorded in `deployments/<network>.json`) and a bootstrap `{header, current_sync_committee, current_sync_committee_branch}`. `hash_tree_root(header.beacon)` MUST equal `trusted_block_root`; the header's `execution_branch` and the committee's branch (generalized index 2945, against the header's state root) MUST verify.

**`Update { update }`** (anyone) follows `validate_light_client_update` and `apply_light_client_update`, finalized updates only. It checks:
- `sum(sync_committee_bits) ≥ 342`, i.e. ⌈2/3 × 512⌉ (`MIN_SYNC_COMMITTEE_PARTICIPANTS` is 1 in the spec; this contract is deliberately stricter);
- `current_slot ≥ signature_slot > attested slot ≥ finalized slot`, where `current_slot = (block time − genesis_time) / 12`;
- the signature period is the store's period, or the next one when the next committee is known;
- the update advances the finalized slot, or it teaches the next committee (`update_has_next_sync_committee` in the spec); a replay does neither and is rejected;
- the `execution_branch` of both headers at generalized index 2856 against their body roots;
- the `finality_branch` at generalized index 735 against the attested state root;
- when present, the `next_sync_committee_branch` at generalized index 2946, and equality with the already known next committee when the attested period is the store's;
- the BLS aggregate signature, by the committee of the signature period:
  - aggregate the participating public keys (`bls12_381_aggregate_g1`);
  - hash the signing root to G2 (`bls12_381_hash_to_g2`, DST `BLS_SIG_BLS12381G2_XMD:SHA-256_SSWU_RO_POP_`);
  - check `bls12_381_pairing_equality(G1, sig, aggPk, H(m))`;
  - the domain is `DOMAIN_SYNC_COMMITTEE` with the fork version at `signature_slot − 1`.

It then applies the update as the spec does: it learns the next committee, or rotates committees when the finalized header enters the next period, and stores `finalized[slot] = {beacon_root, execution_block_hash}` for a newer finalized header. Committee public keys are stored once (24.6 KB each, current and next), not sent with every update.

A client that falls behind by more than one period catches up period by period with the beacon API's per-period updates (`/light_client/updates`). There is no owner override of the trusted state.

**`ProveExecutionHeader { slot, rlp_header }`** (anyone):
- requires `keccak256(rlp_header) == finalized[slot].execution_block_hash`;
- decodes the RLP list (strict, canonical) and reads field 3 (`stateRoot`), field 8 (`number`) and field 11 (`timestamp`), each a canonical RLP integer of at most 8 bytes;
- stores `execution[number] = {block_hash, state_root, timestamp, slot}`. Proving the same block again is a no-op; a different block at a proven number is rejected.

The contract does not depend on the total field count, which changes with forks (S4). In Gloas the finalized execution hash is the parent of the beacon block's payload bid (the last delivered payload), so a message becomes provable once its block is finalized, about two epochs after inclusion.

**`AddFork { fork }`** (owner): appends a fork version for a future epoch, with the same SSZ layout. A layout change needs a new contract. Ownership transfers in two steps (`ProposeOwner`, `AcceptOwner`).

**Queries:** `StateRoot { block_number }` (the inbox's query), `ExecutionBlock { block_number }`, `Finalized { slot }`, `Store {}`, `Config {}`.

**Measured gas** on the Neutron v11.1.0 devnet with the recorded Sepolia data: [BENCHMARKS.md, Gas on Neutron](BENCHMARKS.md#gas-on-neutron) (`make bench-eth-light-client`). A finality-only update costs <!-- v:neutron_update_finality -->356,063<!-- /v --> gas, and an update that rotates sync committees <!-- v:neutron_update_rotate -->2,457,724<!-- /v -->.

### 7.2 MPT message proof (verified on Neutron)

`inbox.Execute { message, block_number, account_proof: Vec<Binary>, storage_proof: Vec<Binary> }`

The relayer takes the proofs from `eth_getProof(sepoliaOutbox, [slot(id)], block_number)`.

**Checks:**

1. `state_root = eth-light-client.StateRoot(block_number)`; it must exist.
2. Verify `account_proof` as a Merkle-Patricia proof (keccak-256, RLP) of key `keccak256(sepoliaOutbox)` against `state_root`. Decode the account `[nonce, balance, storageRoot, codeHash]`.
3. Verify `storage_proof` of key `keccak256(slot(messageId))` against `storageRoot`. The value is `rlp(1) = 0x01`.
4. Same execution checks as [§6.7](#67-ics23-message-proof-verified-on-sepolia) step 6. Then mark the message executed and dispatch `WasmMsg::Execute { contract: dstApp, msg: OnMessage { src_domain, src_app, payload, executor: info.sender } }`.

The MPT verifier rejects:
- a node that does not hash to the reference held by its parent (inline nodes shorter than 32 bytes are compared by value);
- extra proof nodes after the value is reached;
- a path that diverges or ends before the key does.

Proofs of non-existence are never accepted as existence.

## 8. tUSDC application

### 8.1 Token model (lock and mint)

- tUSDC (`TUSDC.sol`, 18 decimals) is canonical on Sepolia. The Neutron denom uses the same base units. Its public `claim()` faucet remains: <!-- v:claim_amount -->1,000<!-- /v --> tUSDC per address per 24 hours.
- On Neutron, `bridge-mint` creates the Token Factory denom `factory/<bridge-mint>/tusdc` at instantiation. It is the only minter and burner.
- **Sepolia → Neutron:** `BridgeVault.lock` takes tUSDC into the vault. On execution, `bridge-mint` mints the same amount minus the fee.
- **Neutron → Sepolia:** `bridge-mint.Burn` burns the funds sent with it. On execution, `BridgeVault` releases tUSDC.

### 8.2 Payload

128 bytes, the ABI encoding of four static values:

```
abi.encode(uint8 recipientLength, bytes32 recipient, uint256 amount, uint256 fee)
```

- `recipient` holds the destination account's address bytes, left-aligned and zero-padded on the right. `recipientLength` gives the meaningful length:
  - 20 for EVM and Cosmos secp256k1 accounts;
  - 32 for Cosmos contract accounts.
- Source-side checks:
  - `amount > 0`;
  - `amount ≤ 2^128 − 1` (Neutron amounts are `Uint128`);
  - `fee ≤ amount / 100` (1% cap, integer division);
  - `recipientLength ∈ {20, 32}`;
  - for an EVM destination, `recipientLength == 20` and the recipient is not zero.
- Destination-side checks: the same bounds are checked again, defensively. The recipient receives `amount − fee`, and the executor receives `fee`. A fee of 0 is allowed; such a message relies on the user or a volunteer to execute it.

### 8.3 Rate limit

Each destination app has a token bucket with capacity `C` that refills linearly at `C` per hour. An execution whose `amount` exceeds the available capacity reverts with `RateLimited(available)`. The message stays executable later, unless its `amount` is above `C` itself: then it waits until the owner raises `C`. The source app does not know the other chain's `C` and accepts such a transfer, so a sender must check it first. The website refuses it, and relayers leave the message alone. Testnet `C` = <!-- v:rate_limit -->100,000<!-- /v --> tUSDC.

## 9. Roles, economics and parameters

### 9.1 Roles

| Role | Bonded? | Action |
|---|---|---|
| Header relayer | Yes, ETH in `BondManager` | `submitHeader`, `finalize` |
| Watcher | No | Verifies every signature of every pending header off-chain; calls `challengeSignature` on an invalid one. Compares each finalized state with the source chain's block and alerts the guardian on a difference |
| ETH updater | No | `Update`, `ProveExecutionHeader` on Neutron |
| Executor | No | `execute` on either chain; earns the message fee |
| User | No | Can do any of the above for their own message |

An honest header relayer MUST verify every signature off-chain (CometBFT `VerifyCommit` semantics) before submitting. This makes I-7's "any invalid counted signature rejects the header" safe for honest relayers.

### 9.2 Who pays, who is paid

| Party | Pays | Is paid |
|---|---|---|
| User | Source-chain gas; `fee` in tUSDC | — |
| Executor | Destination gas | `fee` |
| Header relayer | Gas for `submitHeader` and `finalize`; capital locked for W | Nothing in-protocol on testnet (see the threat model: liveness is subsidized) |
| Forger | Locked `minBond` | — |
| Successful challenger | Gas for `challengeSignature` | `minBond / 2` |

### 9.3 Bond sizing

- **Mainnet:** the value an attacker could move with one forged header is bounded by the rate limits of every app on the client, summed over the challenge window plus the execution delay. Safe sizing needs `minBond > that bound`; otherwise, forging pays if no watcher is live. This analysis is documented, but mainnet is out of scope.
- **Testnet:** `minBond = 0.01 ETH`. Safety on testnet relies on the 1-honest-watcher assumption, not on the bond exceeding the attack value.

### 9.4 Off-chain index

Relayers keep an index of chain data in Postgres (Supabase in the deployment). It is never part of the trust path: contracts verify every proof, and the website reads safety-critical numbers (bonds, supply, light-client state) from the chains directly.

- **Schema:** `relayer/internal/store/migrations/`, numbered `NNNN_lower_snake.sql` from `0001` with no gaps, embedded in the relayer and applied by `tessera migrate` in order, one transaction per file, under an advisory lock. Applied migrations are immutable: a changed file fails the run by checksum, and a database newer than the binary is refused. After applying, a catalog audit (`store.Audit`) must find no departure from the access model below; `tessera migrate --check` runs the same checks without changing anything.
- **Layout:** tables in schema `tessera`, the write API in `tessera_api`, read-only views in `public`. Tables: `messages`, `message_executions` (separate, because the send and the execution are indexed from different chains in either order), `tm_headers`, `eth_updates`, `eth_execution_headers`, `bond_events`, `relayers` (heartbeat), `cursors` (indexer progress per chain and stream), `benchmark_runs`. The view `public.messages` derives each message's stage (`sent`, `provable`, `executed`) and latency from chain data only. There is no seed data.
- **Writes:** only through `tessera_api` functions: `SECURITY DEFINER`, owned by the no-login role `tessera_writer`, with an empty `search_path` and no dynamic SQL. Every value is checked by a domain or table check. Recording is idempotent; the same key with different data is refused (`TS001`); header resolutions follow §6.6 (`TS002`); cursors only move forward (`TS003`).
- **Times:** columns named `*_block_time` come from block headers and are the only times used for latency. `observed_at`, `updated_at` and `last_seen_at` are the database's clock.
- **Access:** the migrations run with the admin connection. The relayer connects as `tessera_relayer`, which may only execute `tessera_api` functions and has no privilege on any table or view. The website's `anon` and `authenticated` roles may only select the public views, enforced by grants and row-level security; `cursors` and the migration records are not readable.

## 10. Governance, safety rails and upgrades

- **Ownership:** every owned contract uses two-step transfer (`Ownable2Step`; on CosmWasm, `propose_owner` then `accept_owner`).
- **Pause:** a guardian address, separate from the owner, can pause apps (no sends, no executions). Only the owner unpauses.
- **No proxies.** An upgrade means deploying new contracts and re-registering. Message IDs include `srcApp` and `dstApp`, so old messages cannot be replayed into new apps.
- **Light-client freeze:** the Tendermint client has its own guardian, set at deployment and changed only by the owner (`setGuardian`). The guardian or the owner can call `freeze()` at any time. It has the same effect as a conflict (I-8) and emits `Frozen(by)`. The guardian cannot unfreeze the client or choose any state. Freezing answers a forged header that was finalized because no watcher challenged it: that header can name the forger's own key as the next validator set, and the headers built on it are validly signed, so neither a challenge nor a conflict stops them.
- **Light-client recovery:** if the Tendermint client is frozen, or its latest consensus state is past the trusting period, the owner may restart it from one trusted consensus state with `recover(height, consensusState)` (non-zero height and timestamp). It starts a new `epoch`: every consensus state and pending header of earlier epochs is dropped (I-9), `latestHeight` becomes `height` even when that is lower, and `frozen` is cleared. A dropped pending header can still be challenged inside its window; otherwise `finalize` discards it and unlocks the bond. Without a freeze or an expiry, `recover` reverts `RecoveryNotNeeded`. This is a trusted action, documented as such in the threat model. On mainnet it would sit behind a timelock and multisig.
- **Ethereum fork schedule:** the owner may add an entry for a future epoch only. An SSZ layout change needs a new `eth-light-client` and new contracts that use it: CosmWasm contracts are created without an admin, so nobody can replace their code.

## 11. Conformance and test vectors

Shared vectors are generated by `tools/fixturegen` and committed; CI regenerates them and fails on any difference. Fixtures recorded from a chain carry a provenance block (tool version, source, chain ID, height, date). Solidity, Rust and Go tests load the same files.

| File | Content | Used by |
|---|---|---|
| `test-vectors/messages.json` | Domains; messages with their 224-byte preimage and `messageId` (including empty payload, maximum nonce, 1024-byte payload); `slot(id)`, storage-trie key and Neutron store and IAVL keys; tUSDC payload encodings. Generated with no timestamp, so it is byte-stable. | Go (generator), Solidity, Rust |
| `contracts-evm/test/fixtures/ics23/*.json` | Real devnet `abci_query` proofs, flattened and pre-checked with ics23 v0.11.0 | Solidity |
| `contracts-evm/test/fixtures/e2e/neutron-burn.json` | A real `bridge-mint` burn on the devnet, its outbox commitment and ICS23 proof (`scripts/fixtures/neutron-burn-proof.sh`) | Solidity end-to-end and invariant tests |
| `contracts-cosmwasm/packages/mpt/tests/fixtures/*.json` | A go-ethereum synthetic trie (embedded nodes, extension siblings, absent key) and a live Sepolia `eth_getProof` | Rust |
| `contracts-cosmwasm/contracts/bridge-mint/tests/fixtures/anvil-lock.json` | A real `BridgeVault.lock` on anvil and the `eth_getProof` of its commitment (`scripts/fixtures/anvil-lock-proof.sh`) | Rust end-to-end tests |
| `test-vectors/ed25519.json` | 1264 Ed25519 cases: the ZIP-215 set (196), C2SP `ed25519vectors` (768), Wycheproof (145), speccheck (12) and 143 generated edge cases (bit flips, `S + ℓ`, small-order components on `R` and `A`). Each case's expected result is CometBFT's own `VerifySignature`; 653 are valid under ZIP-215 but not under cofactorless RFC 8032. Also 18 SHA-512 cases. | Go (generator), Solidity |
| `contracts-evm/test/fixtures/comet/devnet-*.json` | A real devnet header and commit at the height that commits to the end-to-end burn, as an adjacent and a skipping submission, checked with CometBFT's `VerifyCommitLight` / `VerifyCommitLightTrusting` before being written (`scripts/fixtures/neutron-burn-proof.sh`) | Solidity unit and end-to-end tests |
| `contracts-evm/test/fixtures/comet/synthetic-*.json` | Synthetic commits generated with CometBFT types: N ∈ {4, 10, 25, 50, 100, 150}, a validator-set change, absent and nil votes in round 1, a forged signature, and a ZIP-215-only valid signature (`fixturegen lc-synthetic`) | Solidity |
| `contracts-cosmwasm/contracts/eth-light-client/tests/fixtures/sepolia.json` | Real Sepolia data (`fixturegen ethlc`): genesis and fork schedule, a bootstrap at the period-P checkpoint, the best updates of periods P and P+1 (a committee rotation), the latest finality update, two execution headers re-encoded to RLP and checked against their finalized hashes, and an `eth_getProof` at the latest one checked with go-ethereum's trie | Rust tests and the devnet gas run |

## 12. Requirements index

v2 replaces all v1 requirements. Each requirement is tested by the test named in the conformance column.

| ID | Requirement | Section |
|---|---|---|
| R-MSG-1 | Message ID computed identically on both chains and in the relayer | 4.4 |
| R-MSG-2 | Nonces assigned only by the Outbox | 4.3 |
| R-MSG-3 | Payload ≤ 1024 bytes | 4.3 |
| R-COM-1 | Sepolia commitment at the ERC-7201 slot | 5.1 |
| R-COM-2 | Neutron commitment as a raw `0x01` value | 5.2 |
| R-TLC-1…9 | Header submission checks 1–9 | 6.2 |
| R-TLC-10 | Challenge verifies exactly one signature, ZIP-215 | 6.4, 6.5 |
| R-TLC-11 | 50/50 slash of the locked bond | 6.4 |
| R-TLC-12 | Freeze on conflicting finalization | 6.6 |
| R-TLC-13 | The guardian or the owner can freeze the client; only the owner recovers it | 10 |
| R-TLC-14 | A recovery drops every earlier state and pending header | 6.6, 10 |
| R-ICS-1 | ICS23 IavlSpec + TendermintSpec verification with spec validation | 6.7 |
| R-ELC-1 | Sync-committee update per consensus-specs, ≥ 342 participants | 7.1 |
| R-ELC-2 | Execution header proven by hash, `stateRoot` from field 3 | 7.1 |
| R-MPT-1 | MPT account and storage proof verification | 7.2 |
| R-EXE-1 | Single execution; effects before interactions | 6.7, 7.2 |
| R-EXE-2 | Source binding per app | 6.7 |
| R-APP-1 | Lock-and-mint supply invariant | 8.1 |
| R-APP-2 | Fee ≤ 1% at source; recipient gets `amount − fee` | 8.2 |
| R-APP-3 | Rate limit per destination app | 8.3 |
| R-GOV-1 | Two-step ownership, guardian pause | 10 |
| R-LIVE-1 | Every relayer action is permissionless except header submission, which requires only a bond | 9.1 |

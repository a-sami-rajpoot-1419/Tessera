# Threat model (v2)

Scope: the v2 protocol in [`SPEC.md`](../SPEC.md), deployed on testnets. Method: STRIDE per trust boundary, plus bridge-specific attacks. Each threat lists its mitigation and the **residual risk** that remains.

Status labels:
- **design:** the mitigation is specified but not built or not tested yet.
- **verified:** the mitigation is covered by a passing test or a measurement.

## 1. Assets

| Asset | Where |
|---|---|
| tUSDC locked in `BridgeVault` | Sepolia |
| Wrapped tUSDC supply | Neutron Token Factory denom |
| Relayer bonds | `BondManager` (Sepolia ETH) |
| Light-client state (consensus states, sync committees) | Both chains |
| Owner, guardian and relayer keys | Operators' machines and the relayer VM |
| Indexed data shown on the website | Postgres |

## 2. Trust assumptions

| ID | Assumption | If it fails |
|---|---|---|
| A-1 | Less than 1/3 of Neutron voting power is Byzantine, within the trusting period | Two conflicting headers can both carry valid quorums. The client freezes (I-8), but a forged-yet-validly-signed header can be finalized before the conflict appears. The public testnet, `dorado-1`, had 4 validators on 2026-12-23, so this rests on very few parties there. |
| A-2 | Fewer than 342 of the 512 sync-committee members (2/3) sign a false header | Forged Sepolia → Neutron messages. The same assumption is made by every Ethereum light client. |
| A-3 | At least **one** honest watcher is live and can land a transaction on Sepolia within W | A header with a forged signature finalizes. Forged Neutron → Sepolia messages can then execute, up to the vault's rate limit, until the guardian freezes the light client or pauses the vault. The forger can also name its own key as the next validator set and keep submitting validly signed headers. A freeze stops this, and the owner's recovery drops every state it finalized (SPEC §10). |
| A-4 | The deployment checkpoints (Tendermint consensus state, Ethereum bootstrap root) are correct | Both light clients would follow a fake chain. Each checkpoint's block hash or root is published in `deployments/records/<network>.json` so anyone can check it. |
| A-5 | Owner and guardian keys are not compromised | The owner can recover the client to an arbitrary state, which is effectively a trusted reset. A guardian can only stop the client and the vault, and the owner can replace it. Testnet only; mainnet would need a timelock and multisig. |
| A-6 | The Ed25519 verifier is exactly ZIP-215 | If it is stricter, honest relayers can be slashed; if looser, forgeries survive a challenge (SPEC §6.5). |
| A-7 | Sepolia and Neutron are live and do not reorganize finalized blocks | Standard finality assumption. Neither light client ever accepts non-final state. |

## 3. Trust boundaries

<!-- diagram: docs/diagrams/trust-boundaries.mmd -->
```mermaid
flowchart TB
  subgraph Users[Untrusted: users and the public]
    U[Wallet]
    V[Website visitor]
  end
  subgraph Off[Untrusted for safety: off-chain operators]
    R[Relayers: header-relay, watcher, eth-updater, executor]
    IDX[Indexer + Postgres]
    ADV[Adversary demo service]
  end
  subgraph Eth[Trusted: Sepolia consensus]
    SC[Sepolia contracts]
  end
  subgraph Neu[Trusted: Neutron consensus]
    NC[Neutron contracts]
  end
  RPC[Untrusted: RPC providers, beacon API]
  U --> SC
  U --> NC
  R --> SC
  R --> NC
  RPC --> R
  IDX --> V
  ADV --> SC
```

Everything outside the two chains' consensus is untrusted for **safety**. Relayers, RPC providers and the indexer can only affect **liveness** and what the website **displays**.

## 4. STRIDE by component

| Component | Threat (STRIDE) | Mitigation | Residual risk |
|---|---|---|---|
| TendermintLightClient | **S**poofing: a forged header with fake signatures | Bonded submission; single-signature challenge within W (SPEC §6.4) | A-3 |
| TendermintLightClient | **T**ampering: a header hash that does not match its fields | Header hash recomputed on-chain from fields (SPEC §6.2 check 4) | — |
| TendermintLightClient | **T**ampering: a validator set swapped for one the attacker controls | Validator-set hash checked against the header and the trusted `nextValidatorsHash`; 1/3 overlap rule for skipping (checks 5–7) | A-1 |
| TendermintLightClient | **R**epudiation: the submitter denies the submission | `submitter` stored with the pending header; events emitted | — |
| TendermintLightClient | **D**enial of service: spam submissions | Each pending header locks `minBond`; submissions are capped by bond / minBond | Costs only capital that is locked for W |
| TendermintLightClient | **D**oS: a frivolous challenge | The challenge reverts unless the signature is invalid; the challenger pays gas | — |
| TendermintLightClient | **E**levation of privilege: a forged state that outlived its window vouches for further forged headers | The watcher compares finalized states with Neutron and alerts; the guardian or the owner calls `freeze()`; `recover` drops every earlier state and pending header | Loss up to the rate limit until the freeze |
| TendermintLightClient | **D**oS: a compromised guardian freezes the client | Only the owner recovers it, and can replace the guardian first | Neutron → Sepolia delivery stops until then |
| TendermintLightClient | **E**levation of privilege: the owner's `recover` | Owner-only; documented trusted action | A-5 |
| TesseraInbox (both chains) | **S**poofing: a forged message proof | ICS23 or MPT verification against a finalized root; key and value computed on-chain (SPEC §6.7, §7.2) | — |
| TesseraInbox | **T**ampering: replay of an executed message | `executed[id]` set before dispatch (I-2) | — |
| TesseraInbox | **E**levation: reentrancy through the destination app | Checks-effects-interactions plus a reentrancy guard | — |
| TesseraInbox | **S**poofing: a message from an unregistered app | Source binding per destination app (I-4) | — |
| eth-light-client | **S**poofing: a forged sync aggregate | BLS verification through host functions, with ≥ 342 participants (SPEC §7.1) | A-2 |
| eth-light-client | **T**ampering: a wrong execution header | `keccak(rlp) == execution_block_hash` proven via `execution_branch` | — |
| eth-light-client | **D**oS: a fork with an unknown version | Owner adds future fork versions; updates stop, they are not misverified | Liveness only, until the owner acts |
| eth-light-client | **D**oS: no updates for more than one sync-committee period | Anyone can catch up period by period with the beacon API's per-period updates; the client keeps no owner override | Liveness only; past the beacon nodes' update retention a new deployment and checkpoint are needed |
| BridgeVault / bridge-mint | **T**ampering: fee above the cap | Checked at source and again at destination | — |
| BridgeVault / bridge-mint | **E**levation: draining through a forged message | Rate limit bounds the loss per hour; guardian pause | Up to C per hour plus W if A-3 fails |
| Relayer | **S**poofing: an RPC provider lies | The relayer verifies headers locally with CometBFT `light` and BLS before acting; on-chain verification is authoritative | Liveness only |
| Relayer | **I**nformation disclosure: key leak | Keys only in `.env` or VM secret files (mode 600); separate keys per role and operator; gitleaks in CI | Operator hygiene |
| Indexer / website | **T**ampering: wrong numbers displayed | Critical numbers read directly from chain; live figures name their source in a `data-source` attribute; no fallback values | Display only |
| Attack demo | **D**oS / abuse: draining the attacker's test ETH, or using it against the bridge | Turnstile checked on the server. The database, not the website, allows one attack per 10 minutes and 5 a day in total. The website only queues a request: it holds no key and the service has no open port. The service forges one signature of a genuine header, never its content. | A visitor can use up the day's attacks for everyone. If all watchers are down, the header finalizes, but the state it carries is true. |

## 5. Bridge-specific attacks

| Attack | Mitigation | Status |
|---|---|---|
| Forged header, single bad signature | Challenge → reject, 50/50 slash | verified: `test_forgedSignatureIsSlashed`, and E3 in the end-to-end run |
| Forged header with vote values no validator can sign (a time past the year 9999, a round above 2^31−1) | Watchers encode every value as the contract does | verified: `TestWatcherChallengesVotesCometBFTCannotEncode`, and E3 in the end-to-end run |
| Forged header too large for a challenge to carry | Submission size bounded below the node limit | verified: `test_rejectsAHeaderTooLargeToChallenge`, `test_rejectsAnAdjacentHeaderPaddedWithUnusedLists`, `test_largestSubmissionCanBeChallenged` |
| Several forged headers at once, to outlast the window | Watchers challenge side by side; each forged header costs a bond | verified for one watcher and 6 headers: `TestWatcherChallengesAFloodTogether`. Residual: a flood larger than all watchers can send in W |
| Header that does not reach quorum | Power checked at submission | verified: `test_rejectsBadFlagsAndQuorum` |
| Equivocation (two valid headers at one height) | Freeze (I-8) | verified: `test_conflictingHeadersFreezeAndOwnerRecovers` |
| Takeover after a missed window (A-3 broken): the forged header names the attacker's key as the next validator set, and later headers sit at heights Neutron has not reached | Detected by comparison with Neutron; `freeze()`, then a recovery that starts a new epoch | verified: `test_missedForgeryIsFrozenAndRecovered`; live on the devnet in `scripts/devnet/e2e.sh` (E12) |
| Long-range attack with old validator keys | Trusting period < unbonding period; expired client refuses updates | verified: `test_rejectsUnknownOrExpiredTrustedState` |
| Hiding the submission (a contract or EIP-7702 account calls `submitHeader` internally, so calldata does not contain it) | `SubmissionPublished` logs the exact submission; watchers read it from logs, never from calldata | verified: `test_watcherRecoversAHiddenSubmissionFromLogs` |
| Challenge censorship (the attacker fills blocks during W) | W ≥ 5 slots; two independent watchers; W can be raised per deployment | Residual: A-3 |
| Front-running the executor | The fee goes to whoever executes; the recipient is unaffected | Accepted |
| Fee griefing (fee = 0) | The user can self-execute | Accepted |
| Message for a non-existent recipient | The source validates the recipient's length and that it is non-zero; Cosmos addresses are not further checked | Accepted: funds go to that address |
| Light client expires (no headers for the trusting period) | Header relayer refreshes before expiry; owner recovery | Liveness |
| Proof for a non-existent key presented as membership | Value fixed at `0x01`; key computed on-chain; non-existence proofs not accepted | verified: `test_wrongKey`, `test_wrongValue`, `absent_key_is_an_error` |
| ICS23 leaf/inner confusion (second preimage) | Leaf prefix `0x00` and inner prefixes validated as in ics23 `validateIavlOps` | verified: `test_leafPrefixMustStartWithZero`, `test_innerPrefixStartsWithLeafPrefix` |
| MPT inline-node confusion | Nodes shorter than 32 bytes compared by value; exact path consumption | verified: `synthetic_trie_contains_embedded_nodes`, `wrong_root_key_and_tampering` |
| Rate-limit bypass by splitting into many messages | The bucket is per app and counts amounts, not messages | verified: `invariant_rateLimitBoundsReleases` |

## 6. Out of scope

Mainnet economic security (see SPEC §9.3), MEV beyond front-running the executor, compromise of the chains' consensus beyond A-1 and A-2, and browser-wallet compromise.

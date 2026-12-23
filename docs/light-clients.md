# Light clients

A light client follows another chain's consensus without running a full node. Tessera has one on each chain. They work differently because the two chains sign blocks differently, and because each host chain is good at checking different signatures.

| | On Neutron, following Ethereum | On Sepolia, following Neutron |
|---|---|---|
| Who signs | A sync committee of 512 validators | The CometBFT validator set |
| Signature | One BLS signature for the whole committee | One Ed25519 signature per validator |
| Host chain support | Built-in BLS functions | None |
| How it is checked | Directly, in the update transaction | Optimistically, one signature on challenge |
| Added waiting time | None beyond Ethereum finality | The challenge window |

## Following Ethereum on Neutron

Every update carries a finalized header, the committee's combined signature and Merkle branches. The contract:

1. checks that at least <!-- v:min_participants -->342<!-- /v --> of the 512 members signed;
2. adds up the signers' public keys and verifies the BLS signature with CosmWasm's host functions;
3. follows the branches from the signed header to the finalized header and its execution block hash;
4. replaces the committee when a new period starts, about every 27 hours.

Someone then submits the matching execution header. Its hash must equal the finalized one, which gives the contract a trusted state root. Messages are proven against that root.

An update that only advances finality used <!-- v:neutron_update_finality -->356,063<!-- /v --> gas on the local Neutron network. One that rotates committees used <!-- v:neutron_update_rotate -->2,457,724<!-- /v -->.

## Following Neutron on Sepolia

A CometBFT block is final when validators with more than two thirds of the voting power have signed it. Checking those signatures in Solidity is the expensive part, so the contract splits the work.

**At once, when a header is submitted.** The contract rebuilds the header hash and validator set hash. It checks that the claimed signers hold enough power. If the header skips ahead, it also checks that more than one third of the previously trusted set signed. All of this is hashing and arithmetic.

**Only on challenge.** The signatures are assumed valid for the length of the window. During that time anyone can name one signature and have the contract verify it.

<!-- diagram: docs/diagrams/header-states.mmd -->
```mermaid
stateDiagram-v2
  [*] --> Pending: submitHeader (cheap checks pass, bond locked)
  Pending --> Rejected: challengeSignature finds an invalid signature (bond slashed 50/50)
  Pending --> Finalized: finalize after deadline (bond unlocked)
  Pending --> Discarded: finalize while frozen or after a recovery (bond unlocked)
  Finalized --> Frozen: a conflicting header finalizes, or the guardian or owner freezes
  Rejected --> [*]
  Discarded --> [*]
  Frozen --> Recovered: owner recover (trusted action, new epoch)
  Recovered --> Pending: submitHeader against the recovered state only
```

### Why one signature is enough

A header is honest only if every signature counted towards its quorum is valid. Finding one bad signature is therefore enough to reject it. The challenger does this off chain, where it is cheap, and the contract repeats a single check. The cost of a challenge stays far below the transaction limit however many validators there are.

<!-- diagram: docs/diagrams/fraud-proof.mmd -->
```mermaid
sequenceDiagram
  autonumber
  participant A as Adversary (bonded)
  participant T as TendermintLightClient
  participant B as BondManager
  participant W as Watcher
  A->>T: submitHeader(header with one forged signature)
  T->>B: lock minBond
  T-->>W: SubmissionPublished log with the exact submission
  W-->>W: verify all signatures, signature k is invalid
  W->>T: challengeSignature(pendingId, submission, k)
  T-->>T: rebuild sign-bytes for k, Ed25519 ZIP-215 verify fails
  T->>B: slash(adversary): minBond/2 to watcher, minBond/2 to 0x…dEaD
  T-->>T: delete pending header, emit HeaderRejected
```

The contract publishes each submission in an event log. A watcher can always rebuild it from there, even if the submitter hid the call inside another contract.

### Matching CometBFT exactly

Ed25519 has edge cases where two correct-looking libraries disagree. If the contract were stricter than CometBFT, an honest relayer could be slashed for a signature Neutron accepted. If it were looser, a forgery could survive. The contract therefore implements ZIP-215, the same rule CometBFT uses. It is tested on <!-- v:ed25519_cases -->1,264<!-- /v --> cases whose expected results come from CometBFT's own code.

### When validators sign two blocks

If two different headers become final at one height, the client freezes. No message can be executed until the owner recovers it. A challenge cannot catch this case, because every signature is genuine.

The guardian or the owner can also freeze the client directly. This is the answer to a forged header that became final because no watcher was awake. Such a header can name the forger's own key as the next validator set. The headers built on it are then validly signed, so challenges fail. Watchers compare every finalized state with Neutron's own block and raise an alert when they differ.

Recovery starts the client again from one state that the owner chooses. Every state and pending header from before it is dropped, so nothing forged stays usable.

### Trust expires

Old validators can leave the network, take back their stake and later sign a false history at no cost. The client therefore refuses to build on a header older than the trusting period, which must be shorter than Neutron's unbonding period. The header relay submits a fresh header once half of that period has passed.

## Prior work

The optimistic part follows an idea already used in production: NEAR's Rainbow Bridge accepts NEAR headers on Ethereum and lets anyone challenge one Ed25519 signature. The [research note](research/optimistic-signature-verification.md) compares the two designs and lists the other sources.

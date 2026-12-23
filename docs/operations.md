# Operations

Procedures for whoever runs a deployment. For running a single relayer, see [Run a relayer](run-a-relayer.md).

The recovery steps below follow the contracts and their unit tests. The end-to-end run also freezes and recovers a client on the local devnet. They have not been rehearsed on a public testnet.

## Alerts

Each alert is a label on `tessera_role_alerts_total`.

| Alert | Role | Meaning | What to do |
|---|---|---|---|
| `challenge_missed` | watcher | A forged header outlived its window | **Freeze the light client and pause both applications now.** Then recover the client. |
| `state_mismatch` | watcher | The light client finalized a state that is not Neutron's | **Freeze the light client and pause both applications now.** Then recover the client. |
| `equivocation` | watcher | A header is validly signed but is not the block Neutron committed | Pause both applications. Find out which chain is right before resuming. |
| `verifier_disagreement` | watcher | The contract accepts a signature that CometBFT rejects | Pause both applications. This is a bug in the verifier. |
| `client_frozen` | header-relay, executor | Two conflicting headers became final, or the guardian or owner froze the client | Recover the light client |
| `trust_expired` | header-relay | No header was finalized within the trusting period | Recover the light client |
| `bond_insufficient` | header-relay | Not enough unlocked bond to submit | Deposit more |
| `submission_mismatch` | watcher | The RPC returned a log that does not match the chain | Switch RPC provider |
| `undecodable_log` | watcher | A submission could not be decoded | Check that the relayer's version matches the contracts |

## Pause and resume

The guardian or the owner can pause. Only the owner can resume. Pausing stops new transfers and deliveries, and nothing in flight is lost.

On Sepolia:

```bash
cast send "$VAULT" "pause()" --rpc-url "$SEPOLIA_RPC_URL" --interactive
```

On Neutron, send `{"pause":{}}` to `bridge-mint`. Use `unpause()` and `{"unpause":{}}` to resume.

## Recover the Neutron light client

If a forged header became final, freeze the client first, from the guardian or the owner account. This stops every Neutron → Sepolia delivery and every new header:

```bash
cast send "$LIGHT_CLIENT" "freeze()" --rpc-url "$SEPOLIA_RPC_URL" --interactive
```

`recover` works only when the client is frozen or its newest trusted state has expired. It is a trusted action: whatever state the owner installs is believed. It drops every state and pending header from before it. Transfers in flight are not lost: they wait for a new header.

1. Pause both applications.
2. Choose a recent Neutron height. Read its header from at least two independent RPC providers and compare them.
3. Install it. The state is the app hash, the validators hash, the next validators hash, and the header time in Unix nanoseconds:

   ```bash
   cast send "$LIGHT_CLIENT" "recover(uint64,(bytes32,bytes32,bytes32,uint64))" "$HEIGHT" "($APP_HASH,$VALIDATORS_HASH,$NEXT_VALIDATORS_HASH,$TIME_NS)" --rpc-url "$SEPOLIA_RPC_URL" --interactive
   ```

4. Check that `frozen()` is false, `latestHeight()` is the height you installed, and `epoch()` went up by one. Header relayers continue from there on their own.
5. Resume the applications.

If a forged header became final, find out what was executed against it before you resume. Recovery does not undo a release.

## The Ethereum light client has fallen behind

Start an `eth-updater`. It catches up one sync-committee period at a time, and anyone can run it. If the gap is longer than beacon nodes keep their updates, the contract has to be replaced.

## Before an Ethereum upgrade

1. Check whether the new fork changes the light-client data layout.
2. If it does not, the owner sends `add_fork` with the new version and its epoch before the fork activates.
3. If it does, deploy a new `eth-light-client` and new contracts that use it.

If nobody acts, updates stop. They are not misread.

## Replace contracts

There are no upgradeable proxies. A new version is a new deployment with its own addresses. A vault's remote application can be set only once.

## Change the rate limit

The owner calls `setRateLimit` on the vault, or sends `set_rate_limit` to `bridge-mint`. Lowering it takes effect at once. Raising it does not refill the allowance immediately.

## Hand over ownership

Ownership moves in two steps, so a mistyped address cannot take it. The current owner proposes, and the new owner accepts: `transferOwnership` then `acceptOwnership` on Sepolia, `propose_owner` then `accept_owner` on Neutron.

## Database

- `tessera migrate` applies new migrations and checks access rights. `tessera migrate --check` checks without changing anything.
- The index can be rebuilt from the chains, so losing it causes delay and no loss of funds. Keep one indexer running.

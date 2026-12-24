# Economics

This page covers who pays, who is paid, and what an attack costs. The rules are in the [specification](../SPEC.md#9-roles-economics-and-parameters).

## Parameters

These are the values used on the local devnet. A testnet deployment keeps them, except for the trusting period, which depends on the source chain.

<!-- generated:parameters -->
| Parameter | Value | Set in |
|---|---|---|
| Challenge window | 1 minute | `TendermintLightClient` |
| Minimum bond, locked by each pending header | 0.01 ETH | `BondManager` |
| Split of a slashed bond | Half to the challenger, half burned | `BondManager` |
| Bond withdrawal delay | 1 hour | `BondManager` |
| Trusting period | 20 minutes (devnet) | `TendermintLightClient` |
| Maximum clock drift | 10 seconds | `TendermintLightClient` |
| Highest fee | 1% of the amount | `BridgeVault`, `bridge-mint` |
| Rate limit, on each chain | 100,000 tUSDC per hour | `BridgeVault`, `bridge-mint` |
<!-- /generated:parameters -->

## Who pays and who is paid

| Party | Pays | Receives |
|---|---|---|
| User | Gas on the source chain, and an optional fee in tUSDC | The amount minus the fee |
| Executor | Gas on the destination chain | The fee |
| Header relayer | Gas to submit and finalize, and a bond locked during the window | Nothing from the protocol |
| ETH updater | Gas on Neutron | Nothing from the protocol |
| Watcher | Gas for a challenge | Half of the forger's locked bond |

Header relayers and ETH updaters are not paid. On a testnet the project runs them itself. A mainnet version would need a reward for them.

The user chooses the fee. It cannot exceed 1% of the amount, and it can be zero, in which case someone has to deliver the message for free or the user delivers it.

## What a transfer costs

<!-- generated:transfer_cost -->
| Direction | What is counted | Sepolia gas | Sepolia ETH |
|---|---|---:|---:|
| Neutron → Sepolia | Submit header, finalize, execute | 750,929 | 0.00075093 |
| Sepolia → Neutron | Approve and lock | 132,282 | 0.00013228 |

These are local figures under Ethereum's Osaka rules. On Sepolia today, the first row takes a median of 2,078,304 gas and a lock takes 202,199.

At 1 gwei, the median Sepolia price on 2026-12-22. The burn on Neutron used 350,946 gas. On `dorado-1`, proving a Sepolia block and delivering a transfer used 602,349. Details are in [Benchmarks](../BENCHMARKS.md#cost-per-transfer).
<!-- /generated:transfer_cost -->

One header can cover many messages, so the header's share falls as traffic grows. These figures assume one header per transfer. Sepolia ETH has no market value, so no dollar amount is given.

## What a forged header costs

Each pending header locks one minimum bond. When a challenge succeeds, half goes to the challenger and half is burned. Burning matters because a forger can also be the challenger: they could get their own half back, but never the rest.

A challenge that fails costs the challenger only gas. The submitter loses nothing.

## What a forged header could gain

The bond alone does not make forging unprofitable. If no watcher is awake, a forged header becomes final, and the attacker can release tUSDC from the vault. The vault's rate limit bounds the loss: at most the full allowance at once, plus what refills each hour until the guardian pauses the vault or freezes the light client.

- **On testnet**, that amount is worth nothing, and safety rests on having one honest watcher.
- **On mainnet**, the bond would have to exceed what the rate limits allow an attacker to take before someone reacts. [SPEC §9.3](../SPEC.md#93-bond-sizing) describes that calculation. No mainnet values are proposed.

## Choosing the challenge window

A longer window gives watchers more time to react and to get past congestion or censorship. It delays every honest transfer by the same amount. In local tests, total time was <!-- v:model_intercept -->11.1<!-- /v --> s plus <!-- v:model_slope -->1.00<!-- /v --> times the window. The testnet value suits a demonstration, not production.

## Taking a bond out

A withdrawal is requested first and paid after a delay of twice the window or one hour, whichever is longer. ETH locked behind a pending header cannot be withdrawn.

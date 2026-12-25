# Limitations and roadmap

## Limits of the design

| Limit | What it means |
|---|---|
| One honest watcher is required | If no watcher acts during the window, a forged Neutron header becomes final. The rate limit bounds the loss but does not prevent it. The guardian must then freeze the light client, and the owner recover it, before deliveries can resume. |
| The window delays every transfer | Neutron → Sepolia always waits for the full window, even when nobody suspects fraud. |
| The owner is trusted | The owner can freeze the light client and restart it from a state it chooses, unpause, and change the rate limit. On mainnet this would need a multisig and a timelock. |
| Starting checkpoints are trusted | Each light client begins from a header the deployer chose. Anyone can check it, but the contract cannot. |
| Sync committees are a smaller guarantee than full consensus | The committee has 512 members, and Ethereum has no slashing for a committee that signs a false header. |
| Relaying headers is unpaid | Someone has to run the header relay and ETH updater at their own cost. |
| Ethereum upgrades need attention | A new fork must be added before it activates. If it changes the light-client data layout, a new contract is needed. |

## Limits of this implementation

- **Test networks only.** The bond, window and rate limit are demonstration values.
- **No external audit.** The project's own [security review](security-review.md) lists the tools, findings and accepted risks.
- **One token and one pair of chains** per deployment.
- **Neutron validators must use Ed25519 keys.** Any other key type cannot be represented in a header submission.
- **A small testnet.** The public deployment uses `dorado-1`, which had 4 validators and one listed public RPC provider on 2026-12-23. If that provider is down, deliveries wait.
- **Large transfers.** The contracts accept a transfer larger than the destination's hourly limit, but it cannot be delivered until the owner raises that limit. The website refuses one; a direct contract call does not.
- **Addresses.** The bridge checks a recipient's length, not whether anyone controls it.

## Not verified yet

| Item | Why |
|---|---|
| Latency with many transfers at once | The [testnet campaign](../BENCHMARKS.md#latency-and-gas-on-the-public-testnets) sent them one at a time or minutes apart |
| Freeze and recovery on the live deployment | Tested on local chains only |
| Gas under Sepolia's current Amsterdam rules | Local tools price it differently from each other, so the published benchmarks use the previous rules, Osaka. Live transactions [cost more](demo-evidence.md#gas-on-sepolia). |
| The per-transaction gas cap on Sepolia | Inferred from the client release. It does not bound total gas: one deployment transaction used 35.75 million. That it still bounds computation is not observed. |

## Roadmap

The website, the relayers and the [attack demonstration](operations.md#run-the-attack-demonstration) run on public hosts, and the [final review](security-review.md#8-final-review-phase-11) is done.

Ideas for what comes next, none of them started, are in the [research note](research/optimistic-signature-verification.md#open-questions).

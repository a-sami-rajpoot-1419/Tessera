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
- **A small testnet.** The public deployment targets `dorado-1`, which had 4 validators and one listed public RPC provider on 2026-12-23. If that provider is down, deliveries wait.
- **Addresses.** The bridge checks a recipient's length, not whether anyone controls it.

## Not verified yet

| Item | Why |
|---|---|
| A full Sepolia → Neutron transfer | The local network has no beacon chain. Each step is tested with recorded Sepolia data. |
| Sepolia → Neutron latency and delivery gas | Same reason |
| Any latency on public testnets | v2 is not deployed yet |
| Gas under Sepolia's current Amsterdam rules | Local tools price it differently from each other. The published figures use the previous rules, Osaka. |
| The per-transaction gas cap on Sepolia | Inferred from the client release; not observed with a real transaction |
| Deployment on `dorado-1` itself | Uploads and the token creation were simulated there. The full deployment was rehearsed on a fork of Sepolia and the local Neutron chain. |

## Roadmap

1. Deploy to the public testnets and record real transfers in both directions.
2. Measure latency and gas there.
3. Run an attack demonstration that visitors can start.
4. Complete the final security review.

Ideas beyond that, none of them started, are in the [research note](research/optimistic-signature-verification.md#open-questions).

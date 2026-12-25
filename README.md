# Tessera

A relayer network for messages between chains that cannot read each other's state. Each chain verifies the other's consensus itself, so nothing in between has to be trusted to vouch for a message. The first deployment connects Ethereum Sepolia and a Cosmos chain, and its first application moves a test token, tUSDC.

The [technical brief](docs/whitepaper.md) explains why it exists and where it could go.

> **Testnet only.** Tessera holds no real funds and has had no external audit. v2, described here, runs end to end on Sepolia and Fetch.ai's testnet ([evidence](docs/demo-evidence.md)). Try it at **[tessera-bridge.vercel.app](https://tessera-bridge.vercel.app)**. The v1 prototype's deployment is retired ([addresses](deployments/v1.json)).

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

## How it works

- **Sepolia → Neutron.** A CosmWasm contract verifies the signature of Ethereum's sync committee, then a storage proof of the message.
- **Neutron → Sepolia.** Ethereum has no built-in check for the Ed25519 signatures Neutron's validators use. One costs <!-- v:ed25519_gas -->530,814<!-- /v --> gas in Solidity, so checking a full block's signatures stops fitting in one transaction at <!-- v:full_verify_exceeds -->32<!-- /v --> validators. Tessera checks everything else at once and accepts the signatures after a challenge window. During that window, anyone can have the contract verify any single signature. An invalid one rejects the header and costs its submitter their bond.

Anyone can relay, challenge or deliver a message, including the user who sent it.

NEAR's Rainbow Bridge used single-signature challenges first. The [research note](docs/research/optimistic-signature-verification.md) compares the two designs and explains what differs for CometBFT chains.

## What you have to trust

1. Less than one third of Neutron's voting power is dishonest.
2. Fewer than two thirds of Ethereum's sync committee collude.
3. At least one honest watcher is online during each challenge window.
4. The starting checkpoints are correct, and the owner's keys are safe.
5. Relayers, RPC providers, the database and the website are not trusted. They can cause delay or show a wrong number, but they cannot forge a message.

The [threat model](docs/threat-model.md) covers what happens if each one fails.

## Economics

| Question | Answer |
|---|---|
| What does a forged header cost? | The bond locked behind it. Half goes to the challenger, and half is burned. |
| What could one gain? | If no watcher acts, up to the vault's rate limit, plus what refills until the guardian pauses it or freezes the light client. The testnet bond does not cover that; safety there rests on the watcher. |
| Who pays? | Users pay gas and an optional fee of at most 1%. |
| Who is paid? | Whoever delivers a message earns its fee. A successful challenger earns half the bond. Header relayers are not paid. |

[Economics](docs/economics.md) has the parameters and costs.

## Measured results

On the public testnets, Sepolia and Fetch.ai's `dorado-1`:

| Measurement | Result |
|---|---:|
| `dorado-1` → Sepolia, median time (<!-- v:live_samples -->30<!-- /v --> transfers) | <!-- v:live_n2s -->125<!-- /v --> s |
| Sepolia → `dorado-1`, median time (<!-- v:live_samples -->30<!-- /v --> transfers), mostly Ethereum finality | <!-- v:live_s2n_min -->17<!-- /v --> min |
| Sepolia gas per `dorado-1` → Sepolia transfer | <!-- v:live_n2s_gas -->2,078,304<!-- /v --> |

On local chains, which use Sepolia's previous gas rules:

| Measurement | Result |
|---|---:|
| Submit and finalize a header, 150 validators | <!-- v:optimistic_150 -->2,409,052<!-- /v --> gas |
| Challenge one signature, 150 validators | <!-- v:challenge_150 -->1,124,849<!-- /v --> gas |
| Check every signature, 150 validators | <!-- v:full_150 -->84,513,236<!-- /v --> gas |
| Neutron → Sepolia transfer, median time with a <!-- v:w60 -->60<!-- /v --> s window (<!-- v:n2s_samples_w60 -->30<!-- /v --> transfers) | <!-- v:n2s_total_w60 -->71.5<!-- /v --> s |
| Ethereum gas per Neutron → Sepolia transfer | <!-- v:n2s_gas -->750,929<!-- /v --> |

[Benchmarks](BENCHMARKS.md) has the method, raw data and everything not measured yet.

## Try it locally

You need Foundry, Rust, Go, Node.js, pnpm and Docker. [Getting started](docs/getting-started.md) lists the versions.

```bash
git clone --recurse-submodules https://github.com/a-sami-rajpoot-1419/Tessera.git
```

```bash
cd Tessera && make setup && make devnet-up && make e2e
```

This starts a four-validator Neutron network and a local Ethereum chain, deploys the contracts and runs two relayer operators. It then moves tokens, forges a header to show it being caught, and restarts a relayer halfway through a transfer.

## What is verified

| Claim | Status |
|---|---|
| Neutron → Sepolia transfer, forged-header slashing, relayer restart, self-delivery | **Verified** end to end on local chains |
| Ethereum light client on Neutron | **Verified** with recorded Sepolia data, and on the live deployment, including a committee change ([transaction](docs/demo-evidence.md#the-hosted-deployment)) |
| Signature rule matches CometBFT | **Verified** on <!-- v:ed25519_cases -->1,264<!-- /v --> cases judged by CometBFT's own code |
| Full transfer in both directions, forged-header slashing and self-delivery on public testnets | **Verified** on 2026-12-23 ([transactions](docs/demo-evidence.md)) |
| Testnet deployment command | **Verified** on a fork of Sepolia and a local Cosmos chain |
| Latency on public testnets, both directions | **Measured** ([benchmarks](BENCHMARKS.md#latency-and-gas-on-the-public-testnets)) |
| A second application on the same message layer | **By design.** Only tUSDC has been built. |

More in [Limitations](docs/limitations.md).

## Documentation

- **Understand:** [Technical brief](docs/whitepaper.md), [Overview](docs/overview.md), [Architecture](docs/architecture.md), [Light clients](docs/light-clients.md), [Case study](docs/case-study.md)
- **Use:** [Bridge tUSDC](docs/bridge-tusdc.md), [Run a relayer](docs/run-a-relayer.md), [Operations](docs/operations.md)
- **Look up:** [Specification](SPEC.md), [HTTP API](docs/http-api.md), [Glossary](docs/glossary.md)
- **Contribute:** [Development](docs/development.md), [Contributing](CONTRIBUTING.md)

The [full index](docs/README.md) lists the rest.

## Security

Report vulnerabilities privately, as described in the [security policy](SECURITY.md). The project's own [security review](docs/security-review.md) lists the tools used, every finding and the accepted risks.

## Author

Designed and built by [Abdul Sami Rajpoot](https://abdulsamibinanwar.vercel.app) ([GitHub](https://github.com/a-sami-rajpoot-1419), [LinkedIn](https://www.linkedin.com/in/abdul-sami-x1419), [X](https://x.com/AbdulSamiRajpo3)).

## License

[Apache-2.0](LICENSE). You may use, change and sell work built on Tessera. If you distribute it, keep the credit in [NOTICE](NOTICE). [Using and crediting Tessera](docs/licensing.md) explains this in plain language, and [third-party notices](THIRD_PARTY_NOTICES.md) list what is not ours.

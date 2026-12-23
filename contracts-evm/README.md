# Sepolia contracts

Solidity contracts for the Ethereum side of Tessera, built with [Foundry](https://getfoundry.sh/). What each one does is in [Architecture](../docs/architecture.md), and the exact rules are in the [specification](../SPEC.md).

```bash
forge build
```

```bash
FORGE_SNAPSHOT_CHECK=true forge test
```

| Folder | Contents |
|---|---|
| `src/` | Contracts, interfaces and libraries |
| `test/unit`, `test/e2e` | Unit tests, and tests with real Neutron headers and proofs |
| `test/invariant`, `test/fuzz`, `test/symbolic` | Invariants, echidna and medusa targets, and halmos properties |
| `test/bench` | Gas measurements, recorded in `snapshots/` |
| `script/Deploy.s.sol` | Deployment. All parameters come from the environment. |

After a deliberate gas change, run `forge test` and `forge snapshot`, then commit the updated files.

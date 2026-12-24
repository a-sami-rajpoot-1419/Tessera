# Run a relayer

Anyone can run a relayer. It is one program, `tessera`, with five roles. You choose which ones to run. The website's console, at `/network/onboard`, walks through the same steps and writes the configuration file for you.

A second independent watcher is the most useful thing to add: the bridge is safe as long as one honest watcher is awake.

## Choose roles

| Role | What it does | Needs |
|---|---|---|
| `watcher` | Checks every signature of every submitted Neutron header, and challenges a forged one | Sepolia key |
| `executor` | Proves and delivers waiting messages in both directions, and earns their fees | Sepolia key, Neutron key |
| `header-relay` | Submits Neutron headers when a message needs one or trust is about to expire, and finalizes them | Sepolia key, bond |
| `eth-updater` | Keeps the Ethereum light client on Neutron up to date | Neutron key, beacon API |
| `indexer` | Copies both chains' events into the database | Nothing extra |

`header-relay`, `executor` and `eth-updater` read pending work from the database, so an indexer must be filling the same database. The watcher reads the chains directly.

## Set up

1. **Build it.**

   ```bash
   cd relayer && go build -o tessera ./cmd/tessera
   ```

2. **Prepare a Postgres database.** Apply the schema with an administrator connection:

   ```bash
   TESSERA_DATABASE_ADMIN_URL='postgresql://…' ./tessera migrate
   ```

   Then give the `tessera_relayer` role a password. The relayer logs in with that role, which can only call the write functions.

3. **Write the configuration.** Start from [`.env.example`](../.env.example), save it as `relayer.env`, and restrict it with `chmod 600`.

4. **Bond**, if you run `header-relay` or want the website to list you. Amounts are in wei:

   ```bash
   ./tessera bond deposit --wei 10000000000000000
   ```

   `./tessera bond status` shows the minimum bond and what you have available. Each header waiting in its window locks one minimum bond.

5. **Start it.**

   ```bash
   ./tessera run --roles watcher,executor
   ```

It checks its whole configuration first. If anything is missing or malformed, it stops and lists every problem.

## Configuration

| Variable | Required | Meaning |
|---|---|---|
| `TESSERA_ENV` | Always | `devnet` or `testnet`. A testnet refuses plain HTTP and local endpoints. |
| `TESSERA_NETWORK` | Always | Name of the deployment file to read |
| `TESSERA_DEPLOYMENTS_DIR` | Always | Folder holding `<network>.json` |
| `TESSERA_OPERATOR` | Always | Your public name: lower-case letters, digits and dashes |
| `TESSERA_HTTP_ADDR` | Always | Address for health checks and metrics. Keep it private. |
| `TESSERA_POLL_INTERVAL` | Always | How often each role runs, from `1s` to `5m` |
| `TESSERA_MIN_FEE` | Never | Smallest fee the executor delivers for, in tUSDC base units. Unset, it delivers every message, also at a loss. |
| `SEPOLIA_RPC_URL` | Always | Ethereum RPC. The executor needs `eth_getProof` for recent blocks. |
| `NEUTRON_RPC_URL` | Always | CometBFT RPC of the chain that hosts the Neutron side |
| `TESSERA_DATABASE_URL` | Always | Connection as `tessera_relayer` |
| `RELAYER_EVM_PRIVATE_KEY` | `header-relay`, `watcher`, `executor`, or reports | Sends Sepolia transactions |
| `RELAYER_NEUTRON_MNEMONIC` | `executor`, `eth-updater` | Sends that chain's transactions. The address prefix and gas price come from the deployment file. |
| `SEPOLIA_BEACON_URL` | `eth-updater` | Beacon API with the light-client endpoints |
| `TESSERA_REPORT_URL` | Never | Website that should list this relayer. Reports are signed with the Sepolia key. |

Poll at least several times per challenge window. A watcher that polls more slowly than the window can miss a forgery.

## Run it in Docker

```bash
docker build -t tessera-relayer relayer/
```

The header of [`relayer/Dockerfile`](../relayer/Dockerfile) shows the full `docker run` command. The image holds no keys or endpoints.

## Watch its health

| Path | Meaning |
|---|---|
| `/healthz` | The process is up |
| `/readyz` | Every role has completed a step recently. The body names any that has not. |
| `/metrics` | Prometheus metrics |

Alert on `tessera_role_alerts_total`. [Operations](operations.md#alerts) lists each alert and what to do about it.

## Keep keys apart

- Use a separate key for each operator and each machine. Two processes sending from one key will fight over nonces.
- Fund each key with only what it needs for gas and bonds.
- Never put keys in the repository, a command line or a chat.

## Stop cleanly

Send `SIGTERM` or press Ctrl+C. Pending work is rebuilt from the chains and the database at the next start. To take your bond out, run `bond request-withdrawal`, wait for the delay, then run `bond withdraw`.

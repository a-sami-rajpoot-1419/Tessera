# Operations

Procedures for whoever runs a deployment. For running a single relayer, see [Run a relayer](run-a-relayer.md).

The recovery steps below follow the contracts and their unit tests. The end-to-end run also freezes and recovers a client on the local devnet. They have not been rehearsed on a public testnet.

## Deploy to testnets

`tessera-deploy` creates both sides of a deployment from [`deployments/config/testnet.json`](../deployments/config/testnet.json).

1. **Rehearse.** This runs the same command on a fork of Sepolia and the local Neutron chain, and spends nothing:

   ```bash
   make devnet-up wasm
   scripts/testnet/rehearse.sh
   ```

2. **Create the keys**, once. This writes one private file per role to `.secrets/`, which Git ignores, and prints only the addresses to fund:

   ```bash
   cd relayer
   go run ./cmd/tessera-keys testnet
   ```

3. **Set the environment** in the same terminal:

   ```bash
   set -a; . ../.secrets/testnet-deployer.env; set +a
   export SEPOLIA_RPC_URL=https://ethereum-sepolia-rpc.publicnode.com
   export SEPOLIA_BEACON_URL=https://ethereum-sepolia-beacon-api.publicnode.com
   export NEUTRON_RPC_URL=https://rpc-dorado.fetch.ai:443
   ```

4. **Check** the endpoints and balances without sending anything, then deploy:

   ```bash
   go run ./cmd/tessera-deploy -check testnet
   go run ./cmd/tessera-deploy testnet
   ```

The command:

- refuses to start with uncommitted contract sources, too little balance, or a trusting period above 2/3 of the chain's unbonding period;
- starts each light client from a fresh checkpoint: a Tendermint header whose signatures it verified, and the latest finalized Ethereum block;
- writes every step to `deployments/records/testnet.json`. After an interruption, run it again and it continues. The Sepolia contracts are one step, so they are deployed again if that step was cut short;
- reads every contract back and compares how they are connected. Only then does it write `deployments/testnet.json`, which the relayer and website use.

Before trusting the result, compare the two checkpoints in the record with a block explorer or another node. Commit the record and the manifest.

## Publish the contract source

With `ETHERSCAN_API_KEY` and `SEPOLIA_RPC_URL` set, `scripts/testnet/verify.sh` verifies every Sepolia contract of the deployment. It stops if the local build differs from what was deployed.

## Run the relayers on a server

[`deploy/relayers/compose.yml`](../deploy/relayers/compose.yml) runs both operators in containers that restart after a crash or a reboot. It needs Docker with the Compose plugin and about 1 GB of memory.

1. **Copy the settings.** Next to `compose.yml`, copy `network.env.example` to `network.env` and fill in the database login. Add `testnet-operator-a.env` and `testnet-operator-b.env` from `.secrets/`. Run `chmod 600` on all three. The deployer's key stays off the server, and so does the adversary's unless you run the [attack demonstration](#run-the-attack-demonstration).

2. **Bond** each operator, once. See [Run a relayer](run-a-relayer.md).

3. **Start:**

   ```bash
   docker compose -f deploy/relayers/compose.yml up -d --build
   ```

4. **Check** that both report healthy:

   ```bash
   docker compose -f deploy/relayers/compose.yml ps
   ```

Health and metrics listen on the server's own loopback address only, so the firewall needs no open port except SSH. The images build for x86-64 and ARM64.

**Two copies never send at once.** Each relayer claims its accounts in the database, and a second process with the same keys waits, healthy but not ready, until the first one stops. This covers processes that share a database; relayers with separate databases must not share keys.

A new version may need a newer database. Run `tessera migrate` first: running relayers accept a newer schema, but a relayer refuses to start on an older one.

## Publish the website

The site in `frontend/` runs on Vercel, or in the container from [`frontend/Dockerfile`](../frontend/Dockerfile).

1. **Create the project** with `frontend` as its root directory. The framework and the Node.js version are detected.
2. **Set the variables** of the website section in [`.env.example`](../.env.example), with `TESSERA_ENV` and `TESSERA_NETWORK` set to `testnet`. On Vercel, `TESSERA_CLIENT_IP_HEADER` is `x-real-ip`. Leave `TESSERA_DEPLOYMENTS_DIR` unset: the build carries the public deployment. `TESSERA_SITE_URL` is the site's public address; Vercel provides it, so set it there only for a custom domain.
3. **Deploy and check** that `/api/v1/health` answers `"ok": true`.
4. **List the operators:** set `TESSERA_REPORT_URL` to the site's address in `network.env` and restart the relayers.
5. **Tell search engines:** add the site to Google Search Console and Bing Webmaster Tools, and submit `/sitemap.xml`.

The site describes itself to machines at `/robots.txt`, `/sitemap.xml`, `/llms.txt` and `/llms-full.txt`, and serves each documentation page as Markdown at `/docs/<page>.md`. Search and AI crawlers are welcome everywhere except `/api`. A devnet asks not to be indexed.

A missing or invalid variable stops the server at start, and its log names the variable.

## Deploy automatically

A push to `main` runs the tests and then deploys what it changed: the website, the relayers, both or neither. A change to one side never redeploys the other. Both deployments are off until you switch them on, and either can be off while the other is on.

| | Website | Relayers |
|---|---|---|
| Runs when | `frontend/` changed | `relayer/` or `deployments/testnet.json` changed |
| Steps | Build, deploy without the public address, check, make live, check again | Upload the committed source to Railway, which builds it and replaces one service at a time, the watching operator first |
| On failure | The live site is untouched, unless only the last check fails: then [go back by hand](#deploy-automatically) | A version that cannot start never replaces the running one, and the roll-out stops there |
| Script | [`site.sh`](../scripts/deploy/site.sh) | [`relayers.sh`](../scripts/deploy/relayers.sh) |

GitHub emails whoever pushed when a run fails. Only the newest commit on `main` is deployed: an older run that finishes later stops.

**Set up the website, once:**

1. Create a Vercel token and save it to `.secrets/deploy/vercel-token` with `chmod 600`.
2. Run `scripts/deploy/site-setup.py --check`, then without `--check`. It creates the project and its variables, and deploys nothing.
3. Run `scripts/deploy/github-setup.sh site`.

**Set up the relayers, once.** They run as three services on [Railway](https://railway.com): both operators and the [attack demonstration](#run-the-attack-demonstration).

1. Create a Railway project with three empty services named `operator-a`, `operator-b` and `adversary`. Give all three a draining time of 30 seconds and the restart policy "On Failure". Give the two operators the health check path `/healthz`.
2. Fill in the settings files described in [Run the relayers on a server](#run-the-relayers-on-a-server), and add `testnet-adversary.env`.
3. In the project's settings, create a project token. Run `scripts/deploy/relayers-setup.py`, which asks for the token and copies each service its own settings and keys. It starts nothing.
4. Run `scripts/deploy/github-setup.sh relayers`.
5. **Stop every other copy of these operators.** A new copy waits until the old one has stopped.

What each service runs is in `relayers.sh`. On Railway's Free plan, usage beyond the monthly credit stops the services until the next month; nothing is charged. A stopped watcher cannot challenge a forged header, so watch the usage page.

**Switch on or off:** `scripts/deploy/github-setup.sh on site`, or `off`, and the same for `relayers`. To deploy without a change, start the CI workflow by hand and choose what to deploy.

**Regular check:** switching the website on also starts [`live.yml`](../.github/workflows/live.yml). GitHub is asked to run it every hour, but starts it late or skips it when busy. It checks the pages, that both chains are indexed up to date, that a relayer is online and that the light client is not frozen. GitHub emails you when it fails. It is not a pager: a forged header must be caught by a watcher within its window.

**Go back by hand:**

- Website: in Vercel, open the previous deployment and choose Instant Rollback. The free plan keeps only that one.
- Relayers: revert the commit and push. For a day after a deployment, Railway's Free plan also keeps the previous one, with a Rollback button.

**What the pipeline refuses to do:**

- It never migrates the database. Run `tessera migrate` first when a release adds a migration, or the new relayer will not start and Railway will keep the old one.
- It never changes settings or keys. After changing a file in `deploy/relayers/`, run `relayers-setup.py` again, then deploy.

## Run the attack demonstration

Visitors of `/network/attack` can have a header forged. The website queues the request in the database and a separate service, `tessera-adversary -serve`, submits the header with its own key and bond. The service needs no open port, and the website holds no key.

1. Create a Turnstile widget for the site's host name in the Cloudflare dashboard. Set `TESSERA_TURNSTILE_SITE_KEY` and `TESSERA_TURNSTILE_SECRET` on the website.
2. Copy `.secrets/testnet-adversary.env` next to `compose.yml` and run `chmod 600` on it.
3. Start it with the operators:

   ```bash
   docker compose -f deploy/relayers/compose.yml --profile demo up -d --build
   ```

**It costs test ETH.** Each attack loses one minimum bond: half is burned and half goes to the watcher that caught it. The database allows one attack every 10 minutes and 5 a day, for all visitors together. When the attacker cannot pay for another bond, the page says so and accepts no request.

**It cannot harm the bridge.** The header is the chain's own, with one signature broken. If every watcher were down, it would finalize a true state.

## Alerts

Each alert is a label on `tessera_role_alerts_total`.

| Alert | Role | Meaning | What to do |
|---|---|---|---|
| `challenge_missed` | watcher | A forged header outlived its window | **Freeze the light client and pause both applications now.** Then recover the client. |
| `challenge_failed` | watcher | A forged header was found, but the challenge did not go through. The watcher keeps trying until the window closes. | Check the watcher's test ETH and its RPC provider at once. If another watcher has not rejected the header, **freeze the light client before the window closes**: a frozen client discards it. |
| `check_failed` | watcher | A submitted header could not be checked. The watcher keeps trying and never treats it as good. | Treat the header as forged until you know why: read the error in the log, and freeze the light client if its window is about to close |
| `state_mismatch` | watcher | The light client finalized a state that is not Neutron's | **Freeze the light client and pause both applications now.** Then recover the client. |
| `equivocation` | watcher | A header is validly signed but is not the block Neutron committed | Pause both applications. Find out which chain is right before resuming. |
| `verifier_disagreement` | watcher | The contract accepts a signature that CometBFT rejects | Pause both applications. This is a bug in the verifier. |
| `client_frozen` | header-relay, executor | Two conflicting headers became final, or the guardian or owner froze the client | Recover the light client |
| `trust_expired` | header-relay | No header was finalized within the trusting period | Recover the light client |
| `bond_insufficient` | header-relay | Not enough unlocked bond to submit | Deposit more |
| `low_balance` | header-relay, executor | The Sepolia key also pays for the watcher's challenges, and holds less than five of them cost. Only the watcher still sends | Top up the account |
| `above_capacity` | executor | A transfer is larger than its destination's hourly limit, so it cannot be delivered (SPEC §8.3) | Raise the limit, or leave it |
| `fee_too_low` | executor | A message pays less than `TESSERA_MIN_FEE` | None: another executor, or the sender, can deliver it |
| `submission_mismatch` | watcher | The RPC returned a log that does not match the chain, or the chain reorganized | Switch RPC provider |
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

# Demo video script

A two-minute recording for the README and portfolio. Record it after the testnet deployment, so every page shows live data. For a rehearsal, use a local run with `E2E_HOLD_SECONDS=900 make e2e`.

**Before recording:** fund both wallets, start two watchers, and complete one transfer, so the history is not empty. Use a 1080p window at 100% zoom. Hide bookmarks and other tabs, and keep keys and terminals with secrets off screen.

| Time | On screen | Say |
|---|---|---|
| 0:00–0:12 | Landing page | "Tessera moves messages between Ethereum and Neutron. Each chain checks the other's consensus itself, so no relayer can forge a transfer." |
| 0:12–0:35 | tUSDC app: enter an amount, burn on Neutron, sign in Keplr | "I'm burning wrapped tokens on Neutron. The same amount is locked on Sepolia." |
| 0:35–0:55 | Transfer page, then the Headers page with the countdown | "A relayer has submitted a Neutron header. Checking all its signatures on Ethereum is too expensive, so there is a window in which anyone can challenge one." |
| 0:55–1:25 | Console, Attack demo: press "Forge a header" and wait for the catch. Then the Bonds page. | "Anyone can try an attack. This header has one fake signature. An independent watcher finds it, proves it on-chain, and the attacker's bond is slashed." |
| 1:25–1:40 | Back to the transfer, now executed. Open it in the explorer. | "The honest header became final, the message was proven, and the tokens were released." |
| 1:40–1:52 | Benchmarks page, gas by validator count | "This chart is why it's optimistic. Checking every signature stops fitting in one transaction. One challenge always fits." |
| 1:52–2:00 | GitHub README | "It's testnet only, and the code, tests and data are public." |

**Editing:** cut the waiting time during the window, and show a caption such as "60 seconds later" when you do.

**Check before publishing:** every number spoken or captioned matches the site on the day of recording, and the video says that this is a testnet project.

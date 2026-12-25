# Bridge tUSDC

This guide shows how to get test tokens and move them in either direction with the website. tUSDC is a test token with no value.

The contracts are live on Sepolia and Fetch.ai's testnet, and the app is at [tessera-bridge.vercel.app/tusdc](https://tessera-bridge.vercel.app/tusdc). You can also follow this guide on a [local run](getting-started.md). On the public deployment, the chain this guide calls Neutron is Fetch.ai's `dorado-1`.

## Before you start

| To send from | You need |
|---|---|
| Sepolia | An Ethereum wallet with a little Sepolia ETH for gas |
| Neutron | The Keplr wallet with a little of the chain's test token for gas: NTRN locally, TESTFET on `dorado-1` |

## Get tUSDC

1. Open the app's **Faucet** page and connect your Ethereum wallet.
2. Claim. Each address can claim <!-- v:claim_amount -->1,000<!-- /v --> tUSDC every <!-- v:claim_cooldown_h -->24<!-- /v --> hours.

tUSDC is created only on Sepolia. The Neutron version is a wrapped token that exists only while the same amount is locked on Sepolia.

## Sepolia → Neutron

1. Enter the amount and the Neutron address that should receive it.
2. Approve the vault to take that amount. This is a separate transaction.
3. Confirm the lock.

The transfer then waits for Ethereum to finalize the block, about two epochs. A relayer proves it on Neutron, and the wrapped tokens arrive.

## Neutron → Sepolia

1. Enter the amount and the Ethereum address that should receive it.
2. Confirm the burn in Keplr.

A relayer submits a Neutron header that covers your transfer. After the challenge window closes, the transfer is proven and the vault pays out.

## Follow a transfer

Each transfer has its own page, which anyone can open without a wallet.

| Stage | Meaning |
|---|---|
| In flight | Sent, and waiting for the destination chain to accept a header that covers it |
| Provable | The header is final. Anyone can now deliver the transfer. |
| Executed | Delivered. The page shows who delivered it and the transaction. |

Steps on Sepolia show up within seconds. Until Ethereum finalizes the lock or the delivery, the page says so, because a reorganization could still undo it.

## Deliver it yourself

If a Neutron → Sepolia transfer stays at **Provable**, use **Deliver it yourself** on its page. The website builds the proof, and your wallet simulates the call and sends it. You pay the gas and receive the fee.

You do not have to trust the website for this. The contract checks the whole proof, and a wrong one reverts.

## Fees

The app offers the maximum fee, 1% of the amount, to whoever delivers the transfer. The recipient gets the rest. Contracts accept any fee from zero up to that cap.

## If something looks wrong

| What you see | Why | What to do |
|---|---|---|
| "The Neutron light client is frozen" | Two conflicting headers became final, or its guardian stopped it | Wait for the operator. Transfers resume after recovery. |
| "Not provable yet" | No final header covers the transfer | Wait for the challenge window to end |
| Delivery reverts with `RateLimited` | The hourly limit is used up | Try again later. The transfer does not expire. One larger than the whole hourly limit waits until the owner raises it; the website does not let you send one. |
| Delivery reverts with `AlreadyExecuted` | Someone else delivered it | Nothing. The recipient has been paid. |

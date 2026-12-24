# Frequently asked questions

## What is Tessera?

Tessera is an open-source relayer network that carries messages between blockchains that cannot read each other's state. Each chain checks the other's consensus with a light client, so nobody in between has to be trusted to tell the truth. It connects an Ethereum testnet, Sepolia, and a Cosmos testnet.

## Is Tessera a token bridge?

No. A token bridge is the first application built on it. That application, tUSDC, locks a test token on Sepolia and mints a wrapped one on the Cosmos chain. The project is the layer beneath: light clients, message contracts and relayers.

## Can I use it with real money?

No. Tessera runs on test networks only, and tUSDC has no value. It has had no external audit. The [limitations](limitations.md) list what has not been verified.

## Who do I have to trust?

You trust the validators of both chains, as every user of those chains does. You also trust that at least one honest watcher is online while each header can be challenged, and that the contract owner acts honestly. You do not trust relayers to be truthful. The [threat model](threat-model.md) has every assumption.

## What stops a relayer from forging a message?

A message runs only with a proof that it is in a finalized block of the source chain. To forge one, a relayer would need a forged header. Submitting a header locks a bond, and anyone can challenge a false signature on-chain. A successful challenge rejects the header and takes the bond: half goes to the challenger and half is burned.

## Why not check every signature on Ethereum?

It costs too much. Cosmos validators sign with Ed25519, which Ethereum has no built-in way to check. In our measurements one signature costs <!-- v:ed25519_gas -->530,814<!-- /v --> gas in Solidity. Checking a whole block stops fitting in one transaction at <!-- v:full_verify_exceeds -->32<!-- /v --> validators.

## How is Tessera different from IBC?

IBC is the standard way for Cosmos chains to verify each other, and it works well where checking the other chain is cheap. Tessera uses the same principle for a pair where one side cannot afford the check, by accepting a header with a bond and letting anyone dispute it. Tessera is not an implementation of IBC.

## How long does a transfer take?

On the public testnets the median was <!-- v:live_n2s -->127<!-- /v --> seconds from the Cosmos chain to Sepolia, and <!-- v:live_s2n_min -->17<!-- /v --> minutes the other way. The slower direction waits for Ethereum to finalize the block. [Benchmarks](../BENCHMARKS.md) has the method and data.

## What if no relayer delivers my message?

You can deliver it yourself. Delivery needs no permission. The website can do it from your wallet for transfers to Sepolia, and the relayer program covers both directions.

## Can anyone run a relayer?

Yes. Submitting headers needs a bond, and the other roles need only gas. [Run a relayer](run-a-relayer.md) has the steps.

## Can it connect other chains?

The message format does not depend on a chain, but each new kind of chain needs its own light client, proof verifier, contracts and relayer code. Only one pair is supported today, and a third kind of chain has not been attempted. The [technical brief](whitepaper.md#adding-another-chain) explains what an adapter involves.

## Who built it, and may I use it?

Abdul Sami Rajpoot built Tessera to research and learn how chains prove their state to each other. The code is open source under Apache-2.0. You may use it, and you must pass on the credit when you distribute it. [Using and crediting Tessera](licensing.md) explains how.

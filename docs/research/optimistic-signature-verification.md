# Optimistic signature verification for a CometBFT light client on Ethereum

*Research note. Measurements are from this repository, and each links to its data. Statements about other systems cite their source.*

## Summary

Ethereum has no built-in way to check Ed25519 signatures, and CometBFT chains sign their blocks with them. Checking a whole commit in Solidity stops fitting in one transaction at <!-- v:full_verify_exceeds -->32<!-- /v --> validators in our measurements. Tessera's client instead accepts a bonded header after checking everything except the signatures, and lets anyone prove a single signature invalid during a challenge window.

The basic idea is not new. NEAR's Rainbow Bridge has used it for NEAR headers [1]. This note covers applying it to CometBFT, whose light client can skip heights and whose signature rule has to be matched exactly. It also measures the cost.

## The problem

A light client is convinced of a CometBFT header by signatures from more than two thirds of the voting power [2]. On Ethereum:

- An Ed25519 precompile was proposed in 2018 and is marked Stagnant [3].
- EIP-7825 caps a transaction at <!-- v:tx_gas_cap -->16,777,216<!-- /v --> gas [4].
- One verification with our Solidity library costs <!-- v:ed25519_gas -->530,814<!-- /v --> gas.

So the cost of checking every signature grows with the validator count until it no longer fits.

## The construction

1. **Submit.** A relayer locks a bond and submits a header, its validator set and its signatures. The contract checks the header hash, the validator set hash, the claimed voting power, and the link to a header it already trusts. It does not check the signatures. It stores a hash of the submission and publishes the full submission in an event log.
2. **Challenge.** Until the window *W* closes, anyone may present the submission and the index of one signature. The contract rebuilds the signed message and verifies that signature. If it is invalid, the header is deleted and the bond is slashed. If it is valid, the call reverts.
3. **Finalize.** After *W*, anyone may finalize the header.

If two different headers are finalized at one height, the client freezes. A guardian can also freeze it. This matters because one missed window can hand control of the client to the forger: the forged header can name the forger's key as the next validator set, and the headers built on it carry valid signatures. Recovery therefore drops every state finalized before it.

The full rules are in [SPEC §6](../../SPEC.md#6-neutron--sepolia).

## Security argument

This is an informal argument, not a machine-checked proof.

**Assumptions.**

- **(a)** In every validator set the client relies on, less than one third of the voting power is Byzantine during the trusting period.
- **(b)** At least one honest watcher reads each submission and gets a challenge included before its deadline.
- **(c)** The contract's verifier accepts exactly the signatures CometBFT accepts.
- **(d)** Hashes are collision-resistant, and signatures cannot be forged.

**Claim 1: a finalized header was signed by the quorum it claims.** Suppose one counted signature is invalid. By (c), an honest watcher checking off chain sees the same result as the contract. The watcher can obtain the submission, because the contract itself emitted it. By (b), the challenge lands in time and the header is deleted. So every counted signature in a finalized header is valid. By (d), those validators really signed it.

**Claim 2: a finalized header belongs to the source chain.** This follows from Claim 1 and the standard light-client argument [2]. For the next height, the validator set was fixed by a trusted header. For a skipped height, more than one third of a trusted set signed, so by (a) at least one signer is honest.

**Claim 3: an honest relayer is not slashed.** An honest relayer verifies every signature with CometBFT's rule before submitting. By (c), the contract agrees, so every challenge reverts.

**Where each assumption matters.** If (b) fails, a forgery becomes final. If (c) fails in the strict direction, Claim 3 breaks. If it fails in the loose direction, Claim 1 breaks.

### Why the exact signature rule matters

RFC 8032 permits two verification equations, with and without a cofactor [5]. A signature can pass one and fail the other. ZIP-215 fixes the cofactored equation and accepts non-canonical point encodings [6], and CometBFT v0.38 verifies with those rules ([spike S3](spikes.md#s3-cometbft-vote-signatures-verified)).

For most uses the difference is harmless. Here it decides who loses money. With a cofactorless verifier in the contract, a malicious validator could sign a real block with a signature that Neutron accepts and the contract rejects. Someone could then slash the honest relayer who carried it.

The library is tested on <!-- v:ed25519_cases -->1,264<!-- /v --> cases with expected results from CometBFT's own code. Of these, <!-- v:ed25519_zip215_only -->653<!-- /v --> are valid under ZIP-215 and invalid without the cofactor.

## Measurements

Gas is for whole transactions under the Osaka rules, on synthetic commits in which every validator signs. The method, data and limits are in [BENCHMARKS.md](../../BENCHMARKS.md).

<!-- generated:validators -->
| Validators | Submit + finalize | Challenge one signature | Check every signature | Fits in one transaction |
|---:|---:|---:|---:|---|
| 4 | 474,052 | 583,465 | 2,155,222 | Yes |
| 10 | 551,443 | 609,402 | 5,339,358 | Yes |
| 25 | 745,571 | 658,393 | 13,409,762 | Yes |
| 31 | 823,192 | 684,880 | 16,613,838 | Yes |
| 32 | 835,929 | 681,645 | 17,204,383 | **No** |
| 50 | 1,071,274 | 745,678 | 27,043,762 | **No** |
| 100 | 1,731,031 | 946,141 | 55,329,109 | **No** |
| 150 | 2,409,052 | 1,124,849 | 84,513,236 | **No** |
<!-- /generated:validators -->

- Submitting and finalizing costs less than checking every signature at every size measured.
- The cost of a challenge grows slowly, with calldata and hashing, and stays far below the cap.
- The price is latency. On local chains, total time was <!-- v:model_intercept -->11.1<!-- /v --> s plus <!-- v:model_slope -->1.00<!-- /v --> × *W*, fitted over <!-- v:model_samples -->45<!-- /v --> transfers.

The comparison assumes one transaction for the full check. Splitting it across several transactions would avoid the cap at the cost of more state and more gas. We did not measure that.

## Related work

**Rainbow Bridge (NEAR).** The closest prior system. Its Ethereum contract accepts a NEAR block from a bonded submitter without checking signatures, and `challenge` verifies one Ed25519 signature by index [1]. In August 2022 its developers reported that a fabricated block was submitted with a 5 ETH deposit, and that automated watchdogs challenged it within 31 seconds [7].

Reading that contract next to ours shows these differences:

| | Rainbow Bridge `NearBridge.sol` [1] | Tessera |
|---|---|---|
| Source consensus | NEAR, one epoch at a time | CometBFT, with skipping between heights |
| Pending headers | One at a time. A sufficiently newer block may replace it. | Many at once, each with its own bond |
| Signatures | Written to contract storage | Kept as a hash, with the submission in an event log |
| Conflicting headers | Heights only move forward | Client freezes; recovery drops all earlier states |
| Forger's lost deposit | Half to the challenger, the rest kept in the contract | Half to the challenger, half burned |

We have not compared the two signature verifiers or measured that contract's gas.

NEAR's documentation gives a four-hour challenge period and a total of four to eight hours from NEAR to Ethereum. It names that delay as one reason its newer Omni Bridge uses threshold signatures instead [8]. That is a real cost of optimistic designs. Tessera's short window suits a testnet demonstration and says nothing about what is safe in production.

**Zero-knowledge light clients.** zkBridge proves Cosmos consensus to Ethereum with succinct proofs [9]. The IBC contracts for Ethereum use a Tendermint light client built on the SP1 prover [10]. These need no challenge window and no watcher. They need proving infrastructure and trust in the proof system.

**Random sampling.** Bhatt and others describe bridges whose light client checks a random sample of signatures [11].

**Fraud proofs.** Al-Bassam, Sonnino and Buterin use fraud proofs to protect light clients from invalid state transitions [12]. Here the proven fault is much smaller: one signature.

**The other direction.** The client on Neutron follows Ethereum's sync-committee protocol [13], with a higher participation threshold.

## What we think is useful here

1. A working optimistic client for CometBFT, including skipping verification and concurrent pending headers.
2. The slashing risk that comes from Ed25519 rule differences, with a test set that separates the rules.
3. Publishing the submission from the contract, so that a submitter cannot hide it behind another contract.
4. Reproducible gas and latency measurements across validator counts and window lengths.

We have not done an exhaustive literature search, so we do not claim that any of these is the first of its kind.

## Open questions

- **How long should the window be?** It has to cover congestion and censorship, not only reaction time. We have not modelled censorship cost.
- **Who pays watchers?** A watcher earns only when someone attacks, so in quiet times it works for nothing.
- **Can the bond track the value at risk?** A bond tied to the rate limits would make forgery unprofitable without relying on a watcher being awake.
- **Could a client combine both approaches?** A header could finalize early if someone supplies a full signature check or a zero-knowledge proof.
- **What changes with a precompile?** Cheap Ed25519 on Ethereum would remove the need for the optimistic step.

## References

1. Near One, *Rainbow Bridge*, [`NearBridge.sol` at commit `2980cdf`](https://github.com/Near-One/rainbow-bridge/blob/2980cdf1e3704b2f4a6d7795563ab95f257e660b/contracts/eth/nearbridge/contracts/NearBridge.sol).
2. S. Braithwaite et al., *A Tendermint Light Client*, 2020, [arXiv:2010.07031](https://arxiv.org/abs/2010.07031).
3. T. Oberstein, [*EIP-665: Add precompiled contract for Ed25519 signature verification*](https://eips.ethereum.org/EIPS/eip-665), 2018, status Stagnant.
4. G. Rebuffo and T. Wahrstätter, [*EIP-7825: Transaction Gas Limit Cap*](https://eips.ethereum.org/EIPS/eip-7825), 2024.
5. S. Josefsson and I. Liusvaara, [*RFC 8032: Edwards-Curve Digital Signature Algorithm (EdDSA)*](https://www.rfc-editor.org/rfc/rfc8032), 2017, section 5.1.7.
6. [*ZIP 215: Explicitly Defining and Modifying Ed25519 Validation Rules*](https://zips.z.cash/zip-0215).
7. A. Shevchenko, [*Rainbow Bridge resisted another attack*](https://typefully.com/AlexAuroraDev/rainbow-ridge-resisted-another-attack-llbgC58), 2022.
8. NEAR documentation, [*Omni Bridge: How it works*](https://docs.near.org/chain-abstraction/omnibridge/how-it-works), read 2026-12-23.
9. T. Xie et al., *zkBridge: Trustless Cross-chain Bridges Made Practical*, 2022, [arXiv:2210.00264](https://arxiv.org/abs/2210.00264).
10. [*IBC Contracts*, README at commit `76a9199`](https://github.com/lfdt-ibc/ibc-contracts/blob/76a91999cc8256e0766d16737c98298e86970013/README.md).
11. B. N. Bhatt, F. Shirazi and A. Stewart, *Trustless Bridges via Random Sampling Light Clients*, 2025, [IACR ePrint 2025/057](https://eprint.iacr.org/2025/057).
12. M. Al-Bassam, A. Sonnino and V. Buterin, *Fraud and Data Availability Proofs*, 2018, [arXiv:1809.09044](https://arxiv.org/abs/1809.09044).
13. Ethereum consensus specifications, [*Altair light client: sync protocol*](https://github.com/ethereum/consensus-specs/blob/b0ed6f5e2ab2394043b97d2c45f70fc1d4f79dc5/specs/altair/light-client/sync-protocol.md).

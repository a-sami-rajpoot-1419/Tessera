# Using and crediting Tessera

Tessera is open source under the [Apache License 2.0](../LICENSE). You may use, change, share and sell work built on it, including in closed-source products. In return, the author must stay credited.

This page is a plain-language guide. If it differs from the license, the license applies.

## What you must do

If you distribute Tessera, or something built from it, in source or compiled form:

1. **Include the license.** Pass on a copy of [`LICENSE`](../LICENSE).
2. **Keep the credit.** Pass on the attribution in [`NOTICE`](../NOTICE), and leave existing copyright notices in place.
3. **Mark your changes.** Say which files you modified.

You may not use the author's name or the Tessera name to suggest endorsement. The software comes with no warranty.

## What is asked of you

The license covers distribution. If you only run Tessera as a service, or draw on its design or measurements, it does not oblige you to show a credit. You are asked to show one anyway:

```text
Built with Tessera by Abdul Sami Rajpoot
https://github.com/a-sami-rajpoot-1419/Tessera
```

To cite it in a paper or article, use [`CITATION.cff`](../CITATION.cff). GitHub turns it into a reference under **Cite this repository**.

## What is original here

These parts were written for Tessera and are covered by its license:

| Part | Where |
|---|---|
| Sepolia contracts, including the light client and the Ed25519, SHA-512 and ICS23 libraries | `contracts-evm/src` |
| CosmWasm contracts, including the Ethereum light client and the Merkle Patricia trie verifier | `contracts-cosmwasm` |
| Relayer, deployment tools and attack demonstration | `relayer` |
| Website and its API | `frontend` |
| Specification, documents, diagrams, benchmarks and scripts | `SPEC.md`, `docs`, `benchmarks`, `scripts` |

## What is not

- **Libraries.** Tessera depends on work such as OpenZeppelin Contracts, CosmWasm, CometBFT, go-ethereum and Next.js. Each keeps its own license.
- **Test cases.** Part of the Ed25519 test set comes from public collections.
- **Standards.** Ed25519, ZIP-215, ICS23, IBC and Ethereum's light-client protocol belong to their authors. The code here implements them.
- **The core idea of single-signature challenges.** NEAR's Rainbow Bridge used it first. The [research note](research/optimistic-signature-verification.md#related-work) says what differs here.

[`THIRD_PARTY_NOTICES.md`](../THIRD_PARTY_NOTICES.md) lists the components and their licenses.

## Questions

For a use this page does not cover, contact [the author](https://github.com/a-sami-rajpoot-1419) or open an issue.

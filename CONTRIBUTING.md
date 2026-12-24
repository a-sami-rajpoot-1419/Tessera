# Contributing

Thanks for your interest. Issues and pull requests are welcome.

## Before you start

- For a bug, open an issue with steps to reproduce it.
- For a larger change, open an issue first so we can agree on the approach.
- For a vulnerability, follow the [security policy](SECURITY.md) instead.

## Making a change

1. Set up the project with [Getting started](docs/getting-started.md). [Development](docs/development.md) describes the code and commands.
2. Work on a branch named `feat/…`, `fix/…`, `docs/…` or `chore/…`.
3. Add tests. A test for a bug should fail before the fix.
4. Run `make lint` and `make test`. Run `make e2e` if you changed contracts, the relayer or the API.
5. Run `make audit` if you changed a contract, and record new findings in the [security review](docs/security-review.md).
6. Use [Conventional Commits](https://www.conventionalcommits.org/) for commit messages.

## House rules

- **The specification comes first.** A change to a format or rule updates [SPEC.md](SPEC.md) in the same pull request.
- **Numbers come from data.** Do not type a measured figure into a document. See [Changing these documents](docs/development.md#changing-these-documents).
- **No secrets.** Keys, mnemonics and RPC URLs with embedded keys never belong in the repository.
- **Testnet only.**

By contributing, you agree that your work is licensed under [Apache-2.0](LICENSE). Add any code or data you bring from elsewhere to the [third-party notices](THIRD_PARTY_NOTICES.md).

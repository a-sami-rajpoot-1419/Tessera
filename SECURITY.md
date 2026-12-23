# Security policy

Tessera runs on test networks only. It has had no external audit and must not be used with real funds.

## Reporting a vulnerability

Please report it privately through GitHub: open the repository's **Security** tab and choose **Report a vulnerability**. Do not open a public issue.

Include what you found, how to reproduce it and what an attacker could do. This is a personal project with no bug bounty and no guaranteed response time.

## What is in scope

- The contracts in `contracts-evm/src` and `contracts-cosmwasm`
- The relayer
- The website and its API

Useful starting points are the [threat model](docs/threat-model.md), which lists the assumptions, and the [security review](docs/security-review.md), which lists known findings and accepted risks.

## Not vulnerabilities

- Consequences of an assumption the threat model already states, such as no watcher being online
- The low bond, window and rate-limit values, which are chosen for a testnet
- The published development keys of local test chains

## Supported versions

Only the `main` branch is supported. The v1 deployment is retired.

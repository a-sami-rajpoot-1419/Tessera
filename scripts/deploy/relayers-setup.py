#!/usr/bin/env python3
"""Copies the relayers' settings and keys to their Railway services. Safe to repeat. It starts
nothing: the next deployment uses them.

  scripts/deploy/relayers-setup.py --check   say what is missing locally, contact nobody
  scripts/deploy/relayers-setup.py           copy them

Asks once for a Railway project token and keeps it in .secrets/deploy/railway-token. Reads
network.env and the three testnet-*.env files in deploy/relayers/. Prints names, never values.
Standard library only.
"""

from __future__ import annotations

import getpass
import json
import os
import sys
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent.parent
TOKEN = ROOT / ".secrets" / "deploy" / "railway-token"
RELAYERS = ROOT / "deploy" / "relayers"
API = "https://backboard.railway.com/graphql/v2"
OPERATOR_KEYS = ("RELAYER_EVM_PRIVATE_KEY", "RELAYER_NEUTRON_MNEMONIC")
SERVICES = {
    "operator-a": ("testnet-operator-a.env", OPERATOR_KEYS),
    "operator-b": ("testnet-operator-b.env", OPERATOR_KEYS),
    "adversary": ("testnet-adversary.env", ("ADVERSARY_EVM_PRIVATE_KEY",)),
}
NETWORK = ("TESSERA_ENV", "TESSERA_NETWORK", "SEPOLIA_RPC_URL", "SEPOLIA_BEACON_URL", "NEUTRON_RPC_URL", "TESSERA_DATABASE_URL")
# Where Railway asks whether a new version is healthy: the port the image listens on.
HEALTH_PORT = "9090"


def read_env(path: Path) -> dict[str, str]:
    out = {}
    for line in path.read_text(encoding="utf-8").splitlines() if path.is_file() else []:
        name, eq, value = line.strip().partition("=")
        value = value.strip().strip("'\"")  # Docker Compose drops the quotes; Railway would keep them
        if eq and value and not name.startswith("#"):
            out[name] = value
    return out


def settings() -> tuple[dict[str, dict[str, str]], list[str]]:
    network = read_env(RELAYERS / "network.env")
    missing = [f"network.env: {n}" for n in NETWORK if not network.get(n)]
    if any(h in v for v in network.values() for h in ("localhost", "127.0.0.1")):
        missing.append("network.env: an address only this computer can reach")
    out = {}
    for service, (file, keys) in SERVICES.items():
        own = read_env(RELAYERS / file)
        missing += [f"{file}: {k}" for k in keys if not own.get(k)]
        # Each service gets its own keys and nobody else's.
        out[service] = network | {k: own.get(k, "") for k in keys} | {"PORT": HEALTH_PORT}
    return out, missing


def call(token: str, query: str, variables: dict | None = None) -> dict:
    request = urllib.request.Request(
        API,
        data=json.dumps({"query": query, "variables": variables or {}}).encode(),
        headers={"Project-Access-Token": token, "Content-Type": "application/json", "User-Agent": "tessera-deploy"},
    )
    try:
        # API is the https constant above.
        with urllib.request.urlopen(request, timeout=30) as response:  # nosec B310 # nosemgrep: python.lang.security.audit.dynamic-urllib-use-detected.dynamic-urllib-use-detected
            body = json.load(response)
    except urllib.error.HTTPError as e:
        sys.exit(f"Railway answered HTTP {e.code}. Is the project token right?")
    except OSError as e:
        sys.exit(f"cannot reach Railway: {e}")
    if body.get("errors"):
        # The messages only: a request is never echoed, since it holds the keys.
        sys.exit("Railway refused: " + "; ".join(e.get("message", "?") for e in body["errors"]))
    return body["data"]


def main() -> None:
    wanted, missing = settings()
    if missing:
        sys.exit("missing in deploy/relayers/:\n  " + "\n  ".join(missing))
    if sys.argv[1:] == ["--check"]:
        print("nothing is missing")
        return
    if sys.argv[1:]:
        sys.exit(__doc__)

    token = TOKEN.read_text(encoding="utf-8").strip() if TOKEN.is_file() else ""
    fresh = not token
    if fresh:
        token = getpass.getpass("Railway project token (not shown as you paste): ").strip()
    scope = call(token, "query { projectToken { projectId environmentId } }")["projectToken"]
    found = call(token, "query ($id: String!) { project(id: $id) { services { edges { node { id name } } } } }", {"id": scope["projectId"]})
    ids = {e["node"]["name"]: e["node"]["id"] for e in found["project"]["services"]["edges"]}
    if absent := [s for s in wanted if s not in ids]:
        sys.exit("the project has no service named " + ", ".join(absent))
    if fresh:  # it works, so keep it
        TOKEN.parent.mkdir(parents=True, exist_ok=True, mode=0o700)
        with os.fdopen(os.open(TOKEN, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w", encoding="utf-8") as f:
            f.write(token)

    for service, variables in wanted.items():
        call(
            token,
            "mutation ($input: VariableCollectionUpsertInput!) { variableCollectionUpsert(input: $input) }",
            {"input": scope | {"serviceId": ids[service], "variables": variables, "replace": True, "skipDeploys": True}},
        )
        print(f"{service}: {', '.join(sorted(variables))}")
    print("done. Nothing was started; the next deployment uses these.")


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Creates or updates the website's Vercel project and its settings. Safe to repeat. It
deploys nothing.

  scripts/deploy/site-setup.py --check   say what is missing locally, contact nobody
  scripts/deploy/site-setup.py           create or update the project

Reads the token from .secrets/deploy/vercel-token (a file you create, chmod 600), the
website's secrets from .env and the network's endpoints from deploy/relayers/network.env.
Prints names, never values. Standard library only.
"""

from __future__ import annotations

import json
import os
import secrets
import sys
import urllib.error
import urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent.parent
STATE = ROOT / ".secrets" / "deploy"
API = "https://api.vercel.com"
PROJECT = os.environ.get("VERCEL_PROJECT_NAME", "tessera")


def read_env(path: Path) -> dict[str, str]:
    out = {}
    for line in path.read_text(encoding="utf-8").splitlines() if path.is_file() else []:
        name, eq, value = line.strip().removeprefix("export ").partition("=")
        if eq and not name.startswith("#"):
            out[name] = value.strip().strip("'\"")
    return out


def settings() -> tuple[dict[str, str], set[str], list[str]]:
    """The website's variables, which of them are secret, and what is missing."""
    local, network = read_env(ROOT / ".env"), read_env(ROOT / "deploy" / "relayers" / "network.env")
    env = {
        "TESSERA_ENV": network.get("TESSERA_ENV", ""),
        "TESSERA_NETWORK": network.get("TESSERA_NETWORK", ""),
        "SEPOLIA_RPC_URLS": local.get("SEPOLIA_RPC_URLS") or network.get("SEPOLIA_RPC_URL", ""),
        "NEUTRON_RPC_URLS": local.get("NEUTRON_RPC_URLS") or network.get("NEUTRON_RPC_URL", ""),
        "TESSERA_WEB_DATABASE_URL": local.get("TESSERA_WEB_DATABASE_URL", ""),
        "TESSERA_RATE_LIMIT_SECRET": local.get("TESSERA_RATE_LIMIT_SECRET", ""),
        # The header in which Vercel passes the visitor's address.
        "TESSERA_CLIENT_IP_HEADER": "x-real-ip",
    }
    missing = [k for k, v in env.items() if not v]
    # Both or neither: without them the attack demonstration stays off.
    for k in ("TESSERA_TURNSTILE_SITE_KEY", "TESSERA_TURNSTILE_SECRET", "TESSERA_SITE_URL"):
        if local.get(k):
            env[k] = local[k]
    # An RPC address can carry an API key.
    secret = {"SEPOLIA_RPC_URLS", "NEUTRON_RPC_URLS", "TESSERA_WEB_DATABASE_URL", "TESSERA_RATE_LIMIT_SECRET", "TESSERA_TURNSTILE_SECRET"}
    return env, secret, missing


class Vercel:
    def __init__(self, token: str):
        self.token, self.team = token, ""

    def call(self, method: str, path: str, body: object = None, ok404: bool = False) -> dict | None:
        url = f"{API}{path}" + (f"{'&' if '?' in path else '?'}teamId={self.team}" if self.team else "")
        req = urllib.request.Request(url, method=method, data=None if body is None else json.dumps(body).encode())
        req.add_header("Authorization", f"Bearer {self.token}")
        req.add_header("Content-Type", "application/json")
        try:
            # The host is the constant https API above; only the path varies.
            with urllib.request.urlopen(req, timeout=30) as res:  # nosec B310  # nosemgrep: dynamic-urllib-use-detected
                return json.loads(res.read() or b"{}")
        except urllib.error.HTTPError as err:
            if ok404 and err.code == 404:
                return None
            try:
                why = json.loads(err.read())["error"]["message"]
            except (ValueError, KeyError):
                why = "no detail"
            sys.exit(f"Vercel refused {method} {path.split('?')[0]}: {err.code} {why}")


def save(name: str, value: str) -> None:
    path = STATE / name
    path.touch(mode=0o600)
    path.write_text(value + "\n", encoding="utf-8")


def main() -> None:
    env, secret, missing = settings()
    token_file = STATE / "vercel-token"
    if not token_file.is_file() or not token_file.read_text().strip():
        missing.append(str(token_file.relative_to(ROOT)))
    for name in sorted(env):
        print(f"{'MISSING' if not env[name] else 'ok     '} {name}")
    if missing:
        sys.exit(f"missing: {', '.join(missing)}")
    if "--check" in sys.argv[1:]:
        return

    v = Vercel(token_file.read_text().strip())
    teams = v.call("GET", "/v2/teams")["teams"]
    if len(teams) != 1 and "VERCEL_TEAM_ID" not in os.environ:
        sys.exit("this token sees several teams; set VERCEL_TEAM_ID")
    v.team = os.environ.get("VERCEL_TEAM_ID") or teams[0]["id"]

    # Not connected to the Git repository: GitHub Actions deploys, after the tests.
    config = {"framework": "nextjs", "rootDirectory": "frontend", "nodeVersion": "26.x"}
    project = v.call("GET", f"/v9/projects/{PROJECT}", ok404=True)
    if project is None:
        create = {k: config[k] for k in ("framework", "rootDirectory")}
        project = v.call("POST", "/v11/projects", {"name": PROJECT, **create})
        print(f"created project {PROJECT}")
    project = v.call("PATCH", f"/v9/projects/{project['id']}", config)

    v.call("POST", f"/v10/projects/{project['id']}/env?upsert=true", [
        {"key": k, "value": val, "type": "sensitive" if k in secret else "plain", "target": ["production"]}
        for k, val in env.items()
    ])
    print(f"set {len(env)} variables")

    # Lets the pipeline test a staged deployment, which Vercel keeps private.
    if not (STATE / "vercel-bypass").is_file():
        value = secrets.token_hex(16)
        v.call("PATCH", f"/v1/projects/{project['id']}/protection-bypass", {"generate": {"secret": value, "note": "deploy pipeline"}})
        save("vercel-bypass", value)

    domains = [d["name"] for d in v.call("GET", f"/v9/projects/{project['id']}/domains")["domains"] if not d.get("redirect")]
    site = env.get("TESSERA_SITE_URL") or (f"https://{domains[0]}" if domains else "")
    if not site:
        sys.exit("the project has no domain yet; add one in Vercel and run this again")
    # Said once and explicitly: links, the sitemap and structured data are built from it.
    v.call("POST", f"/v10/projects/{project['id']}/env?upsert=true",
           [{"key": "TESSERA_SITE_URL", "value": site, "type": "plain", "target": ["production"]}])
    save("vercel-org", v.team)
    save("vercel-project", project["id"])
    save("site-url", site)
    print(f"site address: {site}\nnext: scripts/deploy/github-setup.sh site")


if __name__ == "__main__":
    main()

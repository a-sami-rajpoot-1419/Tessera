#!/usr/bin/env python3
"""Keeps the documentation true to the code and the benchmark data.

It fills in every tagged figure, table and diagram, writes versions.txt and
frontend/data/docs.json (the pages the website serves at /docs), copies the public deployment
into frontend/data/deployment.json, which the website is built with, and checks links, anchors
and coverage: each API route, relayer setting, role, alert and table must be documented.

  python3 scripts/docs.py           write the outputs, then run the checks
  python3 scripts/docs.py --check   change nothing; fail if an output is stale or a check fails

In a document:
  <!-- v:NAME -->42<!-- /v -->                          a value from values()
  <!-- generated:NAME --> … <!-- /generated:NAME -->    a table from tables()
  <!-- diagram: docs/diagrams/NAME.mmd -->              the mermaid block that follows

Standard library only.
"""

from __future__ import annotations

import argparse
import json
import posixpath
import re
import sys
from fractions import Fraction
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
SITE = ROOT / "frontend" / "data" / "docs.json"
VERSIONS = ROOT / "versions.txt"
DEPLOYMENT = "deployments/testnet.json"
SITE_DEPLOYMENT = "frontend/data/deployment.json"

# The website's pages, in sidebar order: (group, [(slug, title, file, description)]).
# The overview is served at /docs itself.
SITE_PAGES = [
    ("Start here", [
        ("overview", "Overview", "docs/overview.md", "What Tessera is, how it verifies messages and what you have to trust."),
        ("whitepaper", "Technical brief", "docs/whitepaper.md", "Why Tessera exists, how its relayer network verifies messages between chains, and what it takes to add another chain."),
        ("faq", "FAQ", "docs/faq.md", "Short answers: what Tessera is, who you have to trust, how long a transfer takes and whether it is safe to use."),
        ("getting-started", "Getting started", "docs/getting-started.md", "Run the whole bridge on your machine: both chains, the contracts, a relayer and the website, with one test transfer."),
    ]),
    ("Guides", [
        ("bridge-tusdc", "Bridge tUSDC", "docs/bridge-tusdc.md", "Get test tokens and move tUSDC between Sepolia and Fetch.ai, in either direction, step by step."),
        ("run-a-relayer", "Run a relayer", "docs/run-a-relayer.md", "Choose roles, bond, configure and start a relayer."),
        ("operations", "Operations", "docs/operations.md", "Deploy and run Tessera: servers, the website, alerts, pausing, recovery and upgrades."),
        ("development", "Development", "docs/development.md", "Build, test and change the code: tools, commands, code layout and the checks every change passes."),
    ]),
    ("How it works", [
        ("architecture", "Architecture", "docs/architecture.md", "The parts of Tessera and how a message moves through them."),
        ("light-clients", "Light clients", "docs/light-clients.md", "How each chain checks the other's consensus: sync committees on Cosmos, and challengeable headers on Ethereum."),
        ("economics", "Economics", "docs/economics.md", "Who pays for a message, who is paid, what a bond protects and what an attack costs."),
        ("threat-model", "Threat model", "docs/threat-model.md", "Assumptions, attacks, mitigations and what risk remains."),
        ("limitations", "Limitations", "docs/limitations.md", "What Tessera does not do, and what is not verified yet."),
    ]),
    ("Reference", [
        ("specification", "Specification", "SPEC.md", "Byte formats, checks, state machines and parameters."),
        ("http-api", "HTTP API", "docs/http-api.md", "The website's read API: endpoints, limits and errors for messages, headers, relayers and transfers."),
        ("database", "Database", "docs/database.md", "The index of both chains' events: tables, functions, roles and who may read or write what."),
        ("glossary", "Glossary", "docs/glossary.md", "Terms used in these documents, from header and light client to bond, challenge window and proof."),
    ]),
    ("Background", [
        ("research-note", "Research note", "docs/research/optimistic-signature-verification.md", "Optimistic signature verification for a CometBFT light client on Ethereum."),
        ("case-study", "Case study", "docs/case-study.md", "The problem, the main decisions, the checks and the results."),
        ("licensing", "Using and crediting", "docs/licensing.md", "What the license allows, how to credit the author, and which parts are third-party."),
    ]),
]

# Also filled in and link-checked, but read on GitHub.
OTHER_DOCS = [
    "README.md", "BENCHMARKS.md", "CONTRIBUTING.md", "SECURITY.md", "THIRD_PARTY_NOTICES.md",
    "contracts-evm/README.md", "frontend/README.md",
    "docs/README.md", "docs/security-review.md", "docs/demo-video-script.md", "docs/demo-evidence.md", "docs/research/spikes.md",
]

# Dated records and generated tables: a figure there is part of the record, not a copy of data.
RECORDS = {"BENCHMARKS.md", "docs/demo-evidence.md", "docs/security-review.md", "docs/research/spikes.md"}


def read(path: str) -> str:
    return (ROOT / path).read_text(encoding="utf-8")


def find(path: str, pattern: str) -> str:
    """The first group of the only match of pattern in the file; a moved source fails loudly."""
    found = re.findall(pattern, read(path), re.MULTILINE)
    if len(set(found)) != 1:
        sys.exit(f"docs.py: {len(found)} matches in {path} for {pattern!r}, want one value")
    return found[0]


def num(n: int) -> str:
    return f"{n:,}"


def duration(seconds: int) -> str:
    for size, unit in ((86400, "day"), (3600, "hour"), (60, "minute")):
        if seconds >= 2 * size or seconds == size:
            n = Fraction(seconds, size)
            if n.denominator == 1:
                return f"{n} {unit}{'s' if n != 1 else ''}"
    return f"{seconds} seconds"


def ether(wei: int) -> str:
    text = f"{wei // 10**18}.{wei % 10**18:018d}".rstrip("0").rstrip(".")
    return text


# ── Sources ─────────────────────────────────────────────────────────────────


def deploy_default(name: str) -> int:
    return int(find("scripts/devnet/deploy.sh", rf"^{name}=\$\{{{name}:-(\d+)\}}$"))


def toolchain() -> dict[str, str]:
    ci = ".github/workflows/ci.yml"
    return {
        "foundry": find(ci, r"^  FOUNDRY_VERSION: (\S+)$"),
        "rust": find(ci, r"^  RUST_TOOLCHAIN: (\S+)$"),
        "go": find(ci, r"^  GO_VERSION: (\S+)$"),
        "node": find(ci, r"^  NODE_VERSION: (\S+)$"),
        "pnpm": find("frontend/package.json", r'"packageManager": "pnpm@([^"+]+)'),
        "solc": find("contracts-evm/foundry.toml", r'^solc\s*=\s*"([^"]+)"'),
        "optimizer": find("Makefile", r"^OPTIMIZER := (\S+)$"),
        "neutrond": find("Makefile", r"^NEUTRON_IMAGE := tessera/neutrond:(\S+)$"),
        "slither": find(ci, r"slither-analyzer==(\S+)"),
        "halmos": find(ci, r"halmos==(\S+)"),
        "cosmwasm-check": find(ci, r"cosmwasm-check@(\S+)"),
        "cargo-audit": find(ci, r"cargo-audit@(\S+)"),
        "staticcheck": find(ci, r"staticcheck@(\S+)"),
        "govulncheck": find(ci, r"govulncheck@(\S+)"),
        "gitleaks": find(ci, r"gitleaks_(\d+\.\d+\.\d+)_linux"),
    }


def benchmarks() -> dict:
    return json.loads(read("frontend/data/benchmarks.json"))


def only(rows: list[dict], key: str, want) -> dict:
    return next(r for r in rows if r[key] == want)


def values() -> dict[str, str]:
    b, t = benchmarks(), toolchain()
    sep, neu = b["gas"]["sepolia"], b["gas"]["neutron"]
    at150 = only(sep["validators"], "n", 150)
    w60 = only(b["latency"]["neutronToSepolia"], "window", 60)
    model = b["latency"]["model"]
    live = b["testnet"]
    cases = json.loads(read("test-vectors/ed25519.json"))["cases"]
    neutron_gas = {o["id"]: o["gas"] for o in neu["operations"]}
    return {
        "cosmos_max_gas": num(int(find("relayer/internal/cosmwasm/client.go", r"maxGas = ([\d_]+)").replace("_", ""))),
        "ed25519_gas": num(sep["ed25519Verify"]),
        "tx_gas_cap": num(sep["txGasCap"]),
        "full_verify_fits": str(sep["fullVerifyFitsUpTo"]),
        "full_verify_exceeds": str(sep["fullVerifyExceedsFrom"]),
        "optimistic_150": num(at150["optimistic"]),
        "challenge_150": num(at150["challengeValid"]),
        "full_150": num(at150["fullVerify"]),
        "w60": str(w60["window"]),
        "n2s_samples_w60": str(w60["total"]["n"]),
        "n2s_total_w60": f"{w60['total']['median']:.1f}",
        "n2s_minus_w60": f"{w60['minusWindow']['median']:.1f}",
        "model_intercept": f"{model['intercept']:.1f}",
        "model_slope": f"{model['slope']:.2f}",
        "model_samples": str(model["samples"]),
        "live_samples": str(live["provenance"]["samples"]),
        "live_n2s": f"{live['n2s']['total']['median']:.0f}",
        "live_s2n_min": f"{live['s2n']['total']['median'] / 60:.0f}",
        "live_n2s_gas": num(sum(g["median"] for g in live["n2s"]["gas"] if g["chain"] == "sepolia")),
        "live_s2n_gas": num(sum(g["median"] for g in live["s2n"]["gas"] if g["chain"] == "sepolia")),
        "n2s_gas": num(b["cost"]["neutronToSepolia"]["sepoliaGas"]),
        "s2n_gas": num(b["cost"]["sepoliaToNeutron"]["sepoliaGas"]),
        "neutron_update_finality": num(neutron_gas["update_finality_only"]),
        "neutron_update_rotate": num(neutron_gas["update_rotates_committee"]),
        "ed25519_cases": num(len(cases)),
        "ed25519_zip215_only": num(sum(1 for c in cases if c["valid"] and not c["rfc8032_cofactorless"])),
        "max_submission": num(int(find("contracts-evm/src/TendermintLightClient.sol", r"MAX_SUBMISSION_SIZE = ([\d_]+);").replace("_", ""))),
        "min_participants": find("contracts-cosmwasm/contracts/eth-light-client/src/contract.rs", r"MIN_PARTICIPANTS: u32 = (\d+);"),
        "claim_amount": num(int(find("contracts-evm/src/TUSDC.sol", r"CLAIM_AMOUNT = (\d+) \* 1e18;"))),
        "claim_cooldown_h": find("contracts-evm/src/TUSDC.sol", r"CLAIM_COOLDOWN = (\d+) hours;"),
        "rate_limit": num(deploy_default("VAULT_RATE_LIMIT") // 10**18),
        "api_read_limit": find("frontend/lib/server/ratelimit.ts", r"read: \{ windowSeconds: 60, limit: (\d+) \}"),
        **{f"{k}_version": t[k] for k in ("foundry", "rust", "go", "node", "pnpm")},
    }


# ── Tables ──────────────────────────────────────────────────────────────────


def table(head: list[str], rows: list[list[str]], align: str) -> str:
    out = ["| " + " | ".join(head) + " |", "|" + "|".join("---" if a == "l" else "---:" for a in align) + "|"]
    return "\n".join(out + ["| " + " | ".join(r) + " |" for r in rows])


def md_parameters() -> str:
    window = deploy_default("TM_CHALLENGE_WINDOW")
    find("contracts-evm/src/BondManager.sol", r"(minBond / 2);")
    find("contracts-evm/src/TendermintLightClient.sol", r"(2 \* challengeWindow_ > 1 hours \? 2 \* challengeWindow_ : 1 hours)")
    divisor = int(find("contracts-evm/src/libraries/TusdcPayload.sol", r"FEE_CAP_DIVISOR = (\d+);"))
    return table(
        ["Parameter", "Value", "Set in"],
        [
            ["Challenge window", duration(window), "`TendermintLightClient`"],
            ["Minimum bond, locked by each pending header", f"{ether(deploy_default('TM_MIN_BOND'))} ETH", "`BondManager`"],
            ["Split of a slashed bond", "Half to the challenger, half burned", "`BondManager`"],
            ["Bond withdrawal delay", duration(max(2 * window, 3600)), "`BondManager`"],
            ["Trusting period", f"{duration(deploy_default('TM_TRUSTING_PERIOD'))} (devnet)", "`TendermintLightClient`"],
            ["Maximum clock drift", duration(deploy_default("TM_MAX_CLOCK_DRIFT")), "`TendermintLightClient`"],
            ["Highest fee", f"{Fraction(100, divisor)}% of the amount", "`BridgeVault`, `bridge-mint`"],
            ["Rate limit, on each chain", f"{num(deploy_default('VAULT_RATE_LIMIT') // 10**18)} tUSDC per hour", "`BridgeVault`, `bridge-mint`"],
        ],
        "lll",
    )


def md_transfer_cost() -> str:
    b = benchmarks()
    c, live = b["cost"], b["testnet"]
    delivery = sum(g["median"] for g in live["s2n"]["gas"] if g["chain"] == "neutron")
    n2s, s2n = c["neutronToSepolia"], c["sepoliaToNeutron"]
    gwei = c["priceWei"]["median"] / 1e9
    return (
        table(
            ["Direction", "What is counted", "Sepolia gas", "Sepolia ETH"],
            [
                ["Neutron → Sepolia", "Submit header, finalize, execute", num(n2s["sepoliaGas"]), n2s["sepoliaEth"]],
                ["Sepolia → Neutron", "Approve and lock", num(s2n["sepoliaGas"]), s2n["sepoliaEth"]],
            ],
            "llrr",
        )
        + "\n\nThese are local figures under Ethereum's Osaka rules. On Sepolia today, the first row takes a median of "
        + f"{values()['live_n2s_gas']} gas and a lock takes {values()['live_s2n_gas']}."
        + f"\n\nAt {gwei:g} gwei, the median Sepolia price on {c['provenance']['measured_at'][:10]}. The burn on Neutron used "
        + f"{num(n2s['neutronBurnGas'])} gas. On `dorado-1`, proving a Sepolia block and delivering a transfer used {num(delivery)}. "
        + "Details are in [Benchmarks](../BENCHMARKS.md#cost-per-transfer)."
    )


def md_validators() -> str:
    return table(
        ["Validators", "Submit + finalize", "Challenge one signature", "Check every signature", "Fits in one transaction"],
        [
            [str(v["n"]), num(v["optimistic"]), num(v["challengeValid"]), num(v["fullVerify"]), "Yes" if v["fullVerifyFits"] else "**No**"]
            for v in benchmarks()["gas"]["sepolia"]["validators"]
        ],
        "rrrrl",
    )


API_ERRORS = {
    "BAD_REQUEST": "A parameter or the body is malformed",
    "INVALID_SIGNATURE": "A relayer report's signature does not verify",
    "NOT_BONDED": "The reporting relayer holds less than the minimum bond",
    "NOT_FOUND": "No such transfer, transaction or relayer",
    "PAYLOAD_TOO_LARGE": "The body is over the limit",
    "UNSUPPORTED_MEDIA_TYPE": "The body is not JSON",
    "STALE_REPORT": "The report is too old, or a newer one is stored",
    "TX_REJECTED": "Neutron refused the transaction",
    "RATE_LIMITED": "Too many requests; the `Retry-After` header says when to try again",
    "INTERNAL": "An unexpected failure. Quote the `ref` when reporting it.",
    "CHAIN_UNAVAILABLE": "A chain's RPC is not answering",
    "INDEX_UNAVAILABLE": "The database is not answering",
    "NOT_HUMAN": "The Turnstile check did not pass",
    "DEMO_UNAVAILABLE": "The attack demonstration is off, or its attacker cannot act now",
    "NOT_CONFIGURED": "The website is not configured for this deployment yet",
    "UPSTREAM_TIMEOUT": "A chain took too long to answer",
}


def error_codes() -> dict[str, int]:
    block = find("frontend/lib/server/errors.ts", r"ERROR_CODES = \{\n((?:  [A-Z_]+: \d+,\n)+)\}")
    return {k: int(v) for k, v in re.findall(r"([A-Z_]+): (\d+)", block)}


def md_api_errors() -> str:
    codes = error_codes()
    if codes.keys() != API_ERRORS.keys():
        sys.exit(f"docs.py: describe these error codes in API_ERRORS: {sorted(codes.keys() ^ API_ERRORS.keys())}")
    rows = sorted(codes.items(), key=lambda kv: kv[1])
    return table(["Code", "HTTP", "Meaning"], [[f"`{k}`", str(v), API_ERRORS[k]] for k, v in rows], "lll")


def versions_txt() -> str:
    t = toolchain()
    head = (
        "# Toolchain used by CI and for the published measurements.\n"
        "# Written by scripts/docs.py from .github/workflows/ci.yml, the Makefile,\n"
        "# contracts-evm/foundry.toml and frontend/package.json. Regenerate: make docs\n\n"
    )
    return head + "".join(f"{k + ':':<16}{v}\n" for k, v in t.items())


# ── Rendering ───────────────────────────────────────────────────────────────

VALUE = re.compile(r"<!-- v:(\w+) -->([^<`]*)<!-- /v -->")
GENERATED = re.compile(r"<!-- generated:([\w-]+) -->\n(.*?)<!-- /generated:\1 -->", re.DOTALL)
DIAGRAM = re.compile(r"(<!-- diagram: (\S+) -->\n```mermaid\n)(.*?)(```)", re.DOTALL)
CODE = re.compile(r"```.*?```|`[^`\n]+`", re.DOTALL)


def render(path: str, text: str, vals: dict[str, str], tabs: dict[str, str]) -> str:
    def value(m: re.Match) -> str:
        if m[1] not in vals:
            sys.exit(f"{path}: unknown value {m[1]}")
        return f"<!-- v:{m[1]} -->{vals[m[1]]}<!-- /v -->"

    def block(m: re.Match) -> str:
        if m[1] not in tabs:
            sys.exit(f"{path}: unknown table {m[1]}")
        return f"<!-- generated:{m[1]} -->\n{tabs[m[1]]}\n<!-- /generated:{m[1]} -->"

    text = VALUE.sub(value, text)
    if path != "BENCHMARKS.md":  # its tables belong to benchmarks/report.py
        text = GENERATED.sub(block, text)
    return DIAGRAM.sub(lambda m: m[1] + read(m[2]).strip() + "\n" + m[4], text)


def slugs(text: str) -> set[str]:
    """Heading anchors as GitHub and github-slugger make them."""
    out: set[str] = set()
    counts: dict[str, int] = {}
    for line in re.sub(r"^```.*?^```", "", text, flags=re.DOTALL | re.MULTILINE).splitlines():
        m = re.match(r"#{1,6} +(.+?) *$", line)
        if not m:
            continue
        title = re.sub(r"\[([^\]]*)\]\([^)]*\)", r"\1", re.sub(r"<!--.*?-->", "", m[1]))
        slug = re.sub(r"[^\w\- ]", "", title.lower()).replace(" ", "-")
        n = counts.get(slug, 0)
        counts[slug] = n + 1
        out.add(slug if n == 0 else f"{slug}-{n}")
    return out


LINK = re.compile(r"(!?\[(?:[^\[\]]|\[[^\]]*\])*\]\()([^()\s]+(?:\([^()\s]*\))?)(\))")


def outside_code(text: str, fn) -> str:
    """Applies fn to the parts of a document that are not code."""
    out, at = [], 0
    for m in CODE.finditer(text):
        out += [fn(text[at:m.start()]), m[0]]
        at = m.end()
    return "".join(out + [fn(text[at:])])


def resolve(path: str, target: str) -> tuple[str, str]:
    file, _, anchor = target.partition("#")
    return (posixpath.normpath(posixpath.join(posixpath.dirname(path), file)) if file else path), anchor


def site_json(docs: dict[str, str]) -> str:
    repo = find("frontend/lib/client/links.ts", r"REPO_URL = '([^']+)'")
    slug_of = {f: s for _, pages in SITE_PAGES for s, _, f, _ in pages}

    def page(path: str) -> str:
        def link(m: re.Match) -> str:
            if re.match(r"[a-z]+:", m[2]):
                return m[0]
            file, anchor = resolve(path, m[2])
            frag = f"#{anchor}" if anchor else ""
            if file == path:
                url = frag
            elif file in slug_of:
                url = f"/docs{frag}" if slug_of[file] == "overview" else f"/docs/{slug_of[file]}{frag}"
            elif file == "BENCHMARKS.md" and not anchor:
                url = "/benchmark"
            else:
                url = f"{repo}/{'tree' if (ROOT / file).is_dir() else 'blob'}/main/{file}{frag}"
            return f"{m[1]}{url}{m[3]}"

        def prose(t: str) -> str:
            return re.sub(r"<!--.*?-->\n?", lambda c: "\n" if c[0].endswith("\n") else "", t, flags=re.DOTALL)

        # Links whose text is code span both parts, so they are rewritten first.
        fenced = re.split(r"(^```.*?^```)", docs[path], flags=re.DOTALL | re.MULTILINE)
        body = "".join(p if i % 2 else LINK.sub(link, p) for i, p in enumerate(fenced))
        return re.sub(r"\n{3,}", "\n\n", outside_code(body, prose)).strip() + "\n"

    groups = [
        {
            "title": group,
            "pages": [{"slug": s, "title": t, "description": d, "source": f, "body": page(f)} for s, t, f, d in pages],
        }
        for group, pages in SITE_PAGES
    ]
    return json.dumps({"generatedBy": "scripts/docs.py", "groups": groups}, indent=2, ensure_ascii=False) + "\n"


# ── Checks ──────────────────────────────────────────────────────────────────


def check_links(docs: dict[str, str]) -> list[str]:
    bad = []
    for path, text in docs.items():
        prose = re.sub(r"^```.*?^```", "", text, flags=re.DOTALL | re.MULTILINE)
        for m in LINK.finditer(prose):
            if re.match(r"[a-z]+:", m[2]):
                continue
            file, anchor = resolve(path, m[2])
            full = ROOT / file
            if not full.exists():
                bad.append(f"{path}: link to missing {m[2]}")
            elif anchor and file.endswith(".md") and anchor not in slugs(docs.get(file) or read(file)):
                bad.append(f"{path}: no heading for {m[2]}")
    return bad


def check_figures(docs: dict[str, str]) -> list[str]:
    """A grouped number typed by hand is a figure that can go stale."""
    bad = []
    for path, text in docs.items():
        if path in RECORDS:
            continue
        rest = GENERATED.sub("", VALUE.sub("", text))
        rest = CODE.sub("", rest)
        bad += [f"{path}: tag the figure {n} (scripts/docs.py values())" for n in re.findall(r"\b\d{1,3}(?:,\d{3})+\b", rest)]
        if re.search(r"<!-- /?v:?", rest):
            bad.append(f"{path}: malformed value tag")
    return bad


def check_diagrams(docs: dict[str, str]) -> list[str]:
    used = {m[2] for text in docs.values() for m in DIAGRAM.finditer(text)}
    return [
        f"docs/diagrams/{f.name}: not shown in any document"
        for f in sorted((ROOT / "docs" / "diagrams").glob("*.mmd"))
        if f"docs/diagrams/{f.name}" not in used
    ]


def missing(where: str, text: str, what: str, names) -> list[str]:
    return [f"{where}: {what} {n} is not documented" for n in sorted(names) if f"`{n}`" not in text]


def check_coverage(docs: dict[str, str]) -> list[str]:
    bad = []

    api = docs["docs/http-api.md"]
    routes = set()
    for f in (ROOT / "frontend/app/api").rglob("route.ts"):
        url = "/" + f.parent.relative_to(ROOT / "frontend/app").as_posix()
        routes |= {f"{m} {url}" for m in re.findall(r"export const (GET|POST|PUT|PATCH|DELETE)\b", f.read_text())}
    bad += missing("docs/http-api.md", api, "route", routes)
    bad += [f"docs/http-api.md: {r} does not exist" for r in re.findall(r"`((?:GET|POST) /api/\S+)`", api) if r not in routes]

    guide = docs["docs/run-a-relayer.md"]
    env = set()
    for f in (ROOT / "relayer/internal/config").glob("*.go"):
        if not f.name.endswith("_test.go"):
            env |= set(re.findall(r'"((?:TESSERA|SEPOLIA|NEUTRON|RELAYER)_[A-Z_]+)"', f.read_text()))
    if not env:
        bad.append("docs.py: found no relayer settings in relayer/internal/config")
    table_env = set(re.findall(r"^\| `([A-Z_]+)` \|", guide, re.MULTILINE))
    admin = {"TESSERA_DATABASE_ADMIN_URL"}  # used by migrate, described in the setup steps
    bad += [f"docs/run-a-relayer.md: setting {n} is not documented" for n in sorted(env - table_env - admin)]
    bad += [f"docs/run-a-relayer.md: setting {n} does not exist" for n in sorted(table_env - env)]

    roles = set(re.findall(r"'([a-z-]+)'", find("frontend/lib/client/onboard.ts", r"ROLES = \[(.*)\] as const")))
    bad += missing("docs/run-a-relayer.md", guide, "role", roles)

    alerts = set()
    for f in (ROOT / "relayer/internal/roles").glob("*.go"):
        alerts |= set(re.findall(r'alerts\.WithLabelValues\([^,]+, "(\w+)"\)', f.read_text()))
    ops = docs["docs/operations.md"]
    bad += missing("docs/operations.md", ops, "alert", alerts)
    bad += [f"docs/operations.md: alert {a} does not exist" for a in re.findall(r"^\| `(\w+)` \| (?:watcher|header-relay)", ops, re.MULTILINE) if a not in alerts]

    sources = "".join(
        f.read_text(encoding="utf-8")
        for pattern in ("contracts-evm/test/**/*.sol", "contracts-cosmwasm/contracts/**/*.rs", "contracts-cosmwasm/packages/**/*.rs", "relayer/**/*_test.go")
        for f in ROOT.glob(pattern)
    )
    for row in re.findall(r"^\|.*\| (verified: .*) \|$", docs["docs/threat-model.md"], re.MULTILINE):
        bad += [f"docs/threat-model.md: test {t} does not exist" for t in re.findall(r"`(\w+)`", row) if not re.search(rf"\b(?:function|fn|func) {t}\b", sources)]

    sql = "".join(f.read_text() for f in sorted((ROOT / "relayer/internal/store/migrations").glob("*.sql")))
    bad += missing("docs/database.md", docs["docs/database.md"], "table", set(re.findall(r"^create table tessera\.(\w+)", sql, re.MULTILINE)))

    web_env = set(re.findall(r"^  ([A-Z][A-Z_]+): ", read("frontend/lib/server/env.ts"), re.MULTILINE))
    example = set(re.findall(r"^([A-Z_]+)=", read(".env.example"), re.MULTILINE))
    bad += [f".env.example: {n} is missing" for n in sorted((web_env | env | admin) - example)]
    return bad


def check_parameters(docs: dict[str, str]) -> list[str]:
    """SPEC §6.1 against what the devnet is deployed with."""
    spec, bad = docs["SPEC.md"], []
    expected = {
        "maxClockDrift": f"{deploy_default('TM_MAX_CLOCK_DRIFT')} s",
        "minBond": f"{ether(deploy_default('TM_MIN_BOND'))} ETH",
        "trustingPeriod": f"{deploy_default('TM_TRUSTING_PERIOD') // 60} min on the devnet",
    }
    for name, value in expected.items():
        row = re.search(rf"^\| `{name}`[^|]*\|([^|]*)\|", spec, re.MULTILINE)
        if not row or value not in row[1]:
            bad.append(f"SPEC.md: {name} does not say {value}, the value in scripts/devnet/deploy.sh")
    window = deploy_default("TM_CHALLENGE_WINDOW")
    if not re.search(rf"^\| `challengeWindow` \(W\) \| {window} s", spec, re.MULTILINE):
        bad.append(f"SPEC.md: challengeWindow does not say {window} s")
    unbonding = int(find("devnet/neutron/genesis.sh", r"^UNBONDING_TIME=\$\{UNBONDING_TIME:-(\d+)s\}$"))
    if deploy_default("TM_TRUSTING_PERIOD") * 3 != unbonding * 2:
        bad.append("scripts/devnet/deploy.sh: the trusting period is not 2/3 of the devnet's unbonding period")
    return bad


# ── main ────────────────────────────────────────────────────────────────────


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--check", action="store_true", help="fail if an output is stale; change nothing")
    args = ap.parse_args()

    adrs = [p.relative_to(ROOT).as_posix() for p in sorted((ROOT / "docs/adr").glob("*.md"))]
    paths = [f for _, pages in SITE_PAGES for _, _, f, _ in pages] + OTHER_DOCS + adrs
    RECORDS.update(adrs)
    unlisted = {p.relative_to(ROOT).as_posix() for p in (ROOT / "docs").rglob("*.md")} - set(paths)
    if unlisted:
        sys.exit(f"docs.py: add to SITE_PAGES or OTHER_DOCS: {sorted(unlisted)}")

    vals = values()
    tabs = {
        "parameters": md_parameters(),
        "transfer_cost": md_transfer_cost(),
        "validators": md_validators(),
        "api_errors": md_api_errors(),
    }
    docs = {p: render(p, read(p), vals, tabs) for p in paths}
    outputs = {**docs, SITE.relative_to(ROOT).as_posix(): site_json(docs), VERSIONS.name: versions_txt(),
               SITE_DEPLOYMENT: read(DEPLOYMENT)}
    stale = [p for p, text in outputs.items() if not (ROOT / p).is_file() or read(p) != text]

    problems = check_links(docs) + check_figures(docs) + check_diagrams(docs) + check_coverage(docs) + check_parameters(docs)
    if args.check:
        problems += [f"{p}: out of date (run make docs)" for p in stale]
    else:
        for p in stale:
            (ROOT / p).write_text(outputs[p], encoding="utf-8")
            print(f"wrote {p}")
    if problems:
        sys.exit("\n".join(problems))
    print(f"docs ok: {len(docs)} documents")


if __name__ == "__main__":
    main()

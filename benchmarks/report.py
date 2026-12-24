#!/usr/bin/env python3
"""Turns the raw benchmark data in benchmarks/data/<date>/ into
  - the generated tables in BENCHMARKS.md (between <!-- generated:NAME --> markers),
  - the charts in benchmarks/charts/,
  - frontend/data/benchmarks.json, the summary the website's /benchmark page shows.

For each kind of data the newest dated directory that has it is used. Every figure carries
the provenance of the file it came from. Standard library only; the bootstrap uses a fixed
seed, so the output is a pure function of the data and --check can compare it in CI.

  python3 benchmarks/report.py           write the outputs
  python3 benchmarks/report.py --check   fail if any output differs from what the data gives
"""

from __future__ import annotations

import argparse
import json
import math
import random
import re
import sys
from datetime import datetime
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
DATA = ROOT / "benchmarks" / "data"
DOC = ROOT / "BENCHMARKS.md"
CHARTS = ROOT / "benchmarks" / "charts"
PUBLISHED = ROOT / "benchmarks" / "published.json"
SUMMARY = ROOT / "frontend" / "data" / "benchmarks.json"

TX_GAS_CAP = 1 << 24  # EIP-7825
BOOTSTRAP_RESAMPLES = 10_000
BOOTSTRAP_SEED = 20261222
DATE_DIR = re.compile(r"^\d{4}-\d{2}-\d{2}$")

# Sepolia operations in the order a transfer and a relayer meet them.
OPERATIONS = [
    ("claim", "TUSDC.claim (faucet)", "user"),
    ("approve", "TUSDC.approve (vault)", "user"),
    ("lock", "BridgeVault.lock (Sepolia → Neutron)", "user"),
    ("submitHeader_devnet4", "TendermintLightClient.submitHeader (4 validators)", "relayer"),
    ("challengeSignature_valid_devnet4", "challengeSignature of a valid signature (reverts)", "watcher"),
    ("finalize", "TendermintLightClient.finalize", "anyone"),
    ("execute_neutron_burn", "TesseraInbox.execute with the ICS23 proof (Neutron → Sepolia)", "executor"),
    ("deposit", "BondManager.deposit", "relayer"),
    ("requestWithdrawal", "BondManager.requestWithdrawal", "relayer"),
    ("withdraw", "BondManager.withdraw", "relayer"),
]

NEUTRON_OPERATIONS = [
    ("store", "store eth-light-client code"),
    ("instantiate", "instantiate (bootstrap checked)"),
    ("update_finality_only", "Update: finality only"),
    ("update_learns_next_committee", "Update: learns the next sync committee"),
    ("update_rotates_committee", "Update: rotates sync committees"),
    ("prove_execution_header_0", "ProveExecutionHeader (first)"),
    ("prove_execution_header_1", "ProveExecutionHeader (second)"),
]

STAGES = [
    ("relay", "burn block → header submitted"),
    ("window", "header submitted → finalized"),
    ("delivery", "finalized → executed"),
]

# The public testnets, per direction: its stages, the gas receipts kept with each transfer,
# and which chain charged them.
TESTNET = {
    "n2s": {
        "title": "Neutron side → Sepolia",
        "stages": STAGES,
        "gas": [("burn", "neutron"), ("submitHeader", "sepolia"), ("finalize", "sepolia"), ("execute", "sepolia")],
    },
    "s2n": {
        "title": "Sepolia → Neutron side",
        "stages": [("proof", "lock block → block proven to the light client"), ("delivery", "proven → executed")],
        "gas": [("lock", "sepolia"), ("prove", "neutron"), ("execute", "neutron")],
    },
}


# ── data ────────────────────────────────────────────────────────────────────


def date_dirs() -> list[Path]:
    return sorted(p for p in DATA.iterdir() if p.is_dir() and DATE_DIR.match(p.name))


def newest(name: str) -> Path | None:
    for d in reversed(date_dirs()):
        if (d / name).is_file():
            return d / name
    return None


def rel(p: Path) -> str:
    return p.relative_to(ROOT).as_posix()


def load_json(p: Path):
    return json.loads(p.read_text())


def latency_files() -> dict[int, tuple[Path, Path]]:
    """Newest latency-n2s-w<W>.jsonl per window, with its provenance file."""
    found: dict[int, tuple[Path, Path]] = {}
    for d in date_dirs():
        for f in d.glob("latency-n2s-w*.jsonl"):
            w = int(f.name[len("latency-n2s-w") : -len(".jsonl")])
            prov = f.with_name(f.name[: -len(".jsonl")] + ".provenance.json")
            if not prov.is_file():
                sys.exit(f"{rel(f)} has no provenance file")
            found[w] = (f, prov)
    return dict(sorted(found.items()))


# ── statistics ──────────────────────────────────────────────────────────────


def quantile(xs: list[float], q: float) -> float:
    """Linear interpolation between order statistics (Hyndman–Fan type 7)."""
    s = sorted(xs)
    h = (len(s) - 1) * q
    lo = math.floor(h)
    return s[lo] + (h - lo) * (s[min(lo + 1, len(s) - 1)] - s[lo])


def bootstrap_ci(xs: list[float], q: float, seed: int) -> tuple[float, float]:
    """95% percentile-bootstrap interval for the q-quantile."""
    rng = random.Random(seed)
    stats = sorted(quantile(rng.choices(xs, k=len(xs)), q) for _ in range(BOOTSTRAP_RESAMPLES))
    return quantile(stats, 0.025), quantile(stats, 0.975)


def r(x: float, places: int = 2) -> float:
    return round(x + 0.0, places)


def describe(xs: list[float], seed: int) -> dict:
    lo, hi = bootstrap_ci(xs, 0.5, seed)
    return {
        "n": len(xs),
        "median": r(quantile(xs, 0.5)),
        "median_ci95": [r(lo), r(hi)],
        "p90": r(quantile(xs, 0.9)),
        "p99": r(quantile(xs, 0.99)),
        "min": r(min(xs)),
        "max": r(max(xs)),
    }


def ols(points: list[tuple[float, float]]) -> tuple[float, float]:
    n = len(points)
    mx = sum(x for x, _ in points) / n
    my = sum(y for _, y in points) / n
    sxx = sum((x - mx) ** 2 for x, _ in points)
    slope = sum((x - mx) * (y - my) for x, y in points) / sxx
    return slope, my - slope * mx


# ── sections ────────────────────────────────────────────────────────────────


def gas_sepolia() -> dict:
    p = newest("gas-evm.json")
    if p is None:
        sys.exit("no gas-evm.json in benchmarks/data: run make bench-gas")
    d = load_json(p)
    ops = d["snapshots"]["operations"]
    tlc = d["snapshots"]["tendermint-light-client"]
    full = d["snapshots"]["full-verification"]
    ns = sorted(int(k.rsplit("-", 1)[1]) for k in full)
    validators = []
    for n in ns:
        key = f"synthetic-adjacent-{n}"
        sub, fin = tlc[f"submitHeader_{key}"], tlc[f"finalize_{key}"]
        validators.append(
            {
                "n": n,
                "submitHeader": sub,
                "finalize": fin,
                "optimistic": sub + fin,
                "challengeValid": tlc[f"challengeSignature_valid_{key}"],
                "fullVerify": full[f"verifyAll_{key}"],
                "fullVerifyFits": full[f"verifyAll_{key}"] <= TX_GAS_CAP,
            }
        )
    fits = [v["n"] for v in validators if v["fullVerifyFits"]]
    over = [v["n"] for v in validators if not v["fullVerifyFits"]]
    return {
        "source": rel(p),
        "provenance": d["provenance"],
        "operations": [{"id": k, "label": label, "caller": who, "gas": ops[k]} for k, label, who in OPERATIONS],
        "challengeForged4": tlc["challengeSignature_success_4"],
        "ed25519Verify": d["snapshots"]["ed25519"]["verify_128_byte_message"],
        "txGasCap": TX_GAS_CAP,
        "validators": validators,
        "fullVerifyFitsUpTo": max(fits) if fits else None,
        "fullVerifyExceedsFrom": min(over) if over else None,
    }


def gas_neutron() -> dict:
    p = newest("eth-light-client-gas.json")
    if p is None:
        sys.exit("no eth-light-client-gas.json in benchmarks/data: run make bench-eth-light-client")
    d = load_json(p)
    return {
        "source": rel(p),
        "provenance": d["provenance"],
        "operations": [{"id": k, "label": label, "gas": d["gas_used"][k]} for k, label in NEUTRON_OPERATIONS],
    }


def iso(t: str) -> float:
    return datetime.fromisoformat(t.replace("Z", "+00:00")).timestamp()


def latency_run(w: int, f: Path, prov_path: Path) -> dict:
    prov = load_json(prov_path)
    rows = [json.loads(line) for line in f.read_text().splitlines() if line.strip()]
    if len(rows) != prov["samples"]:
        sys.exit(f"{rel(f)}: {len(rows)} transfers, provenance says {prov['samples']}")
    series: dict[str, list[float]] = {k: [] for k in ("total", "wall", *(s for s, _ in STAGES))}
    gas: dict[str, list[int]] = {k: [] for k in ("burn", "submitHeader", "finalize", "execute")}
    for row in rows:
        t = row["transfer"]
        proof = t["proof"]
        if t["stage"] != "executed" or proof is None or proof["kind"] != "neutron-header" or proof["finalized"] is None:
            sys.exit(f"{rel(f)}: transfer {row['id']} is not a finalized, executed Neutron transfer")
        sent, sub = iso(t["sent"]["at"]), iso(proof["submitted"]["at"])
        fin, exe = iso(proof["finalized"]["at"]), iso(t["executed"]["at"])
        series["relay"].append(sub - sent)
        series["window"].append(fin - sub)
        series["delivery"].append(exe - fin)
        series["total"].append(exe - sent)
        series["wall"].append(row["wall"]["paid"] - row["wall"]["broadcast"])
        for k, values in gas.items():
            values.append(row["receipts"][k]["gas_used"])
    # A different but fixed seed per window and metric, so no two intervals share resamples.
    stats = {k: describe(v, BOOTSTRAP_SEED + w * 10 + i) for i, (k, v) in enumerate(series.items())}
    return {
        "window": w,
        "source": rel(f),
        "provenance": prov,
        "total": stats["total"],
        "stages": {k: stats[k] for k, _ in STAGES},
        "wall": stats["wall"],
        "minusWindow": describe([x - w for x in series["total"]], BOOTSTRAP_SEED + w * 10 + 9),
        "gas": {k: {"median": round(quantile(v, 0.5)), "min": min(v), "max": max(v)} for k, v in gas.items()},
        "_totals": series["total"],
    }


def latency() -> dict:
    runs = [latency_run(w, f, p) for w, (f, p) in latency_files().items()]
    points = [(run["window"], t) for run in runs for t in run["_totals"]]
    model = None
    if len({x for x, _ in points}) >= 2:
        slope, intercept = ols(points)
        model = {"slope": r(slope, 3), "intercept": r(intercept), "samples": len(points)}
    for run in runs:
        del run["_totals"]
    return {"neutronToSepolia": runs, "model": model}


def testnet_times(direction: str, t: dict) -> dict[str, float]:
    sent, exe, proof = iso(t["sent"]["at"]), iso(t["executed"]["at"]), t["proof"]
    if direction == "n2s":
        sub, fin = iso(proof["submitted"]["at"]), iso(proof["finalized"]["at"])
        return {"total": exe - sent, "relay": sub - sent, "window": fin - sub, "delivery": exe - fin}
    proven = iso(proof["proven"]["at"])
    return {"total": exe - sent, "proof": proven - sent, "delivery": exe - proven}


def testnet_direction(direction: str, f: Path, samples: int, seed: int) -> dict:
    spec = TESTNET[direction]
    rows = [json.loads(line) for line in f.read_text().splitlines() if line.strip()]
    if len(rows) != samples:
        sys.exit(f"{rel(f)}: {len(rows)} transfers, provenance says {samples}")
    for row in rows:
        t = row["transfer"]
        if t["stage"] != "executed" or not (t["sent"]["final"] and t["executed"]["final"]):
            sys.exit(f"{rel(f)}: transfer {row['id']} is not executed and final")
    times = [testnet_times(direction, row["transfer"]) for row in rows]
    stats = {k: describe([t[k] for t in times], seed + i) for i, k in enumerate(times[0])}
    gas = []
    for op, chain in spec["gas"]:
        used = [row["receipts"][op]["gas_used"] for row in rows]
        gas.append({"id": op, "chain": chain, "median": round(quantile(used, 0.5)), "min": min(used), "max": max(used)})
    return {
        "source": rel(f),
        "total": stats["total"],
        "stages": [{"id": k, "label": label, **stats[k]} for k, label in spec["stages"]],
        "gas": gas,
    }


def testnet() -> dict:
    p = newest("testnet-latency.provenance.json")
    if p is None:
        sys.exit("no testnet-latency.provenance.json in benchmarks/data: run scripts/bench/latency-testnet.sh")
    prov = load_json(p)
    # Seeds far from latency_run's, so no two intervals share resamples.
    return {
        "provenance": prov,
        **{
            d: testnet_direction(d, p.parent / f"testnet-latency-{d}.jsonl", prov["samples"], BOOTSTRAP_SEED + 100_000 * (i + 1))
            for i, d in enumerate(TESTNET)
        },
    }


def cost(gas: dict, lat: dict) -> dict | None:
    p = newest("sepolia-gas-price.json")
    runs = lat["neutronToSepolia"]
    if p is None or not runs:
        return None
    d = load_json(p)
    prices = [b["base_fee"] + b["priority_fee_p50"] for b in d["blocks"]]
    price = quantile(prices, 0.5)
    # The main campaign: the run with the most transfers (the shorter window on a tie).
    base = min(runs, key=lambda run: (-run["total"]["n"], run["window"]))
    g = base["gas"]
    n2s = g["submitHeader"]["median"] + g["finalize"]["median"] + g["execute"]["median"]
    ops = {o["id"]: o["gas"] for o in gas["operations"]}
    s2n = ops["approve"] + ops["lock"]
    return {
        "source": rel(p),
        "provenance": d["provenance"],
        "priceWei": {"median": int(price), "p90": int(quantile(prices, 0.9))},
        "neutronToSepolia": {
            "sepoliaGas": n2s,
            "neutronBurnGas": g["burn"]["median"],
            "from": base["source"],
            "sepoliaEth": f"{n2s * price / 1e18:.8f}",
        },
        "sepoliaToNeutron": {"sepoliaGas": s2n, "from": gas["source"], "sepoliaEth": f"{s2n * price / 1e18:.8f}"},
    }


# ── rendering ───────────────────────────────────────────────────────────────


def fmt(n: int) -> str:
    return f"{n:,}"


def secs(x: float) -> str:
    return f"{x:.1f} s"


def table(head: list[str], rows: list[list[str]], align: str) -> str:
    out = ["| " + " | ".join(head) + " |", "|" + "|".join(":---" if a == "l" else "---:" for a in align) + "|"]
    out += ["| " + " | ".join(row) + " |" for row in rows]
    return "\n".join(out)


def prov_line(source: str, prov: dict) -> str:
    when = prov.get("measured_at") or prov.get("started_at")
    return f"Source: `{source}` · commit `{prov['commit'][:12]}` · {when}"


def md_gas_sepolia(g: dict) -> str:
    t = table(
        ["Operation", "Sent by", "Gas"],
        [[o["label"], o["caller"], fmt(o["gas"])] for o in g["operations"]]
        + [["challengeSignature of a forged signature (slashes, 4 validators)", "watcher", fmt(g["challengeForged4"])]],
        "llr",
    )
    tools = g["provenance"]["tools"]
    return (
        f"{t}\n\n{prov_line(g['source'], g['provenance'])} · {tools['forge']} · solc {tools['solc']}, "
        f"gas rules {tools['gas_rules']}, compiled for {tools['compiled_for']}, optimizer {tools['optimizer_runs']} runs"
    )


def md_validators(g: dict) -> str:
    rows = [
        [
            str(v["n"]),
            fmt(v["submitHeader"]),
            fmt(v["finalize"]),
            fmt(v["optimistic"]),
            fmt(v["challengeValid"]),
            fmt(v["fullVerify"]),
            "yes" if v["fullVerifyFits"] else "**no**",
        ]
        for v in g["validators"]
    ]
    t = table(
        ["Validators", "submitHeader", "finalize", "Optimistic total", "Challenge (valid sig.)", "Check every signature", "Fits 2^24"],
        rows,
        "rrrrrrl",
    )
    return (
        f"{t}\n\nChecking every signature in one transaction fits under the {fmt(g['txGasCap'])} gas cap up to "
        f"**{g['fullVerifyFitsUpTo']} validators** and exceeds it from **{g['fullVerifyExceedsFrom']}**. "
        f"One Ed25519 verification (128-byte message, as a transaction): {fmt(g['ed25519Verify'])} gas.\n\n"
        f"{prov_line(g['source'], g['provenance'])}"
    )


def md_gas_neutron(g: dict, lat: dict) -> str:
    rows = [[o["label"], fmt(o["gas"])] for o in g["operations"]]
    for run in lat["neutronToSepolia"]:
        b = run["gas"]["burn"]
        rows.append([f"bridge-mint Burn (W = {run['window']} s run, n = {run['total']['n']}; median, range)", f"{fmt(b['median'])} ({fmt(b['min'])}–{fmt(b['max'])})"])
    p = g["provenance"]
    return (
        f"{table(['Transaction', 'Gas used'], rows, 'lr')}\n\n{prov_line(g['source'], p)} · neutrond {p['neutrond']} · "
        f"wasm sha256 `{p['wasm_sha256'][:16]}…` · Sepolia data from block {p['fixture']['provenance']['height']}"
    )


def md_latency(lat: dict) -> str:
    if not lat["neutronToSepolia"]:
        return "_Not run yet._"
    parts = []
    head = ["Measure", "n", "Median (95% CI)", "p90", "p99", "Min", "Max"]
    for run in lat["neutronToSepolia"]:
        def row(name: str, s: dict) -> list[str]:
            lo, hi = s["median_ci95"]
            return [name, str(s["n"]), f"{secs(s['median'])} ({secs(lo)}–{secs(hi)})", secs(s["p90"]), secs(s["p99"]), secs(s["min"]), secs(s["max"])]

        rows = [row("Total, burn block → execute block", run["total"])]
        rows += [row(f"  {label}", run["stages"][k]) for k, label in STAGES]
        rows.append(row("Total minus W", run["minusWindow"]))
        rows.append(row("Wall clock, broadcast → recipient paid", run["wall"]))
        p = run["provenance"]
        parts.append(
            f"**W = {run['window']} s** · {p['samples']} transfers · {p['networks']['sepolia_side']}; {p['networks']['neutron_side']}\n\n"
            f"{table(head, rows, 'lrrrrrr')}\n\n{prov_line(run['source'], p)}"
        )
    m = lat["model"]
    if m:
        parts.append(
            f"Least-squares fit over all {m['samples']} transfers: total = {m['intercept']:.1f} s + {m['slope']:.3f} × W."
        )
    return "\n\n".join(parts)


def md_testnet(t: dict) -> str:
    p, parts = t["provenance"], []
    parts.append(
        f"{p['networks']['sepolia_side']} and {p['networks']['neutron_side']} · {p['samples']} transfers per direction · "
        f"W = {p['params']['challenge_window_s']} s"
    )
    for d, spec in TESTNET.items():
        run = t[d]
        rows = [["Total, sent → executed", run["total"]]] + [[f"  {s['label']}", s] for s in run["stages"]]
        cells = [
            [name, str(s["n"]), f"{secs(s['median'])} ({secs(s['median_ci95'][0])}–{secs(s['median_ci95'][1])})", secs(s["p90"]), secs(s["min"]), secs(s["max"])]
            for name, s in rows
        ]
        gas = [
            [f"`{g['id']}` on {'Sepolia' if g['chain'] == 'sepolia' else p['networks']['neutron_side']}", fmt(g["median"]), fmt(g["min"]), fmt(g["max"])]
            for g in run["gas"]
        ]
        parts.append(f"**{spec['title']}**\n\n" + table(["Stage", "n", "Median (95% CI)", "p90", "Min", "Max"], cells, "lrrrrr"))
        parts.append(table(["Gas used, from receipts", "Median", "Min", "Max"], gas, "lrrr"))
        parts.append(prov_line(run["source"], p))
    return "\n\n".join(parts)


def md_cost(c: dict | None) -> str:
    if c is None:
        return "_Not run yet._"
    p = c["provenance"]
    n2s, s2n = c["neutronToSepolia"], c["sepoliaToNeutron"]
    rows = [
        ["Neutron → Sepolia: submitHeader + finalize + execute (one header per transfer)", fmt(n2s["sepoliaGas"]), n2s["sepoliaEth"]],
        ["Sepolia → Neutron: approve + lock", fmt(s2n["sepoliaGas"]), s2n["sepoliaEth"]],
    ]
    return (
        f"{table(['Sepolia transactions per transfer', 'Gas', 'Sepolia ETH'], rows, 'lrr')}\n\n"
        f"Gas price: median base fee + median priority fee over Sepolia blocks {fmt(p['first_block'])}–{fmt(p['last_block'])} "
        f"= {fmt(c['priceWei']['median'])} wei/gas (p90 {fmt(c['priceWei']['p90'])}), read {p['measured_at']} from {p['rpc']}. "
        f"Sepolia ETH has no market value; no USD figure is given. The Neutron side adds the burn, "
        f"{fmt(n2s['neutronBurnGas'])} gas.\n\nSource: `{c['source']}`"
    )


def published(gas: dict, live: dict) -> dict:
    """Other projects' own figures (benchmarks/published.json) beside ours for the same thing."""
    d = load_json(PUBLISHED)
    at100 = next(v for v in gas["validators"] if v["n"] == 100)
    n2s, s2n = live["n2s"], live["s2n"]
    window = live["provenance"]["params"]["challenge_window_s"]
    ours = {
        "ed25519_verify": (f"{fmt(gas['ed25519Verify'])} gas", gas["source"]),
        "full_verify_100": (f"{fmt(at100['fullVerify'])} gas", gas["source"]),
        "header_100": (f"{fmt(at100['optimistic'])} gas", gas["source"]),
        "to_ethereum": (f"{n2s['total']['median']:.0f} seconds, with a {window}-second window", n2s["source"]),
        "from_ethereum": (f"{s2n['total']['median'] / 60:.0f} minutes", s2n["source"]),
    }
    if ours.keys() != {t["id"] for t in d["topics"]}:
        sys.exit("benchmarks/published.json: its topics are not the ones report.py has a figure for")
    return {
        "source": rel(PUBLISHED),
        "readAt": d["read_at"],
        "topics": [{**t, "ours": {"value": ours[t["id"]][0], "source": ours[t["id"]][1]}} for t in d["topics"]],
    }


def md_published(p: dict) -> str:
    rows = []
    for t in p["topics"]:
        rows.append([f"**{t['topic']}**", "Tessera", t["ours"]["value"], "measured"])
        rows += [["", f"[{o['system']}]({o['url']})", o["value"], o["basis"]] for o in t["others"]]
    notes = "\n".join(f"- **{t['topic']}.** {t['reading']}" for t in p["topics"])
    return (
        table(["What", "System", "Figure", "Basis"], rows, "llll")
        + f"\n\n{notes}\n\nSource: `{p['source']}`, with the sentence each figure was taken from · pages read {p['readAt']}"
    )


# ── charts ──────────────────────────────────────────────────────────────────

INK, MUTED, GRID, BG = "#1c1917", "#57534e", "#e7e5e4", "#ffffff"
FULL, OPT, CAP = "#b45309", "#047857", "#b91c1c"
STAGE_COLORS = {"relay": "#0369a1", "window": "#b45309", "delivery": "#047857"}
FONT = "font-family=\"ui-sans-serif, system-ui, sans-serif\""


def svg(width: int, height: int, title: str, body: list[str]) -> str:
    return "\n".join(
        [
            f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {width} {height}" width="{width}" height="{height}" role="img" aria-label="{title}">',
            f"<title>{title}</title>",
            f'<rect width="{width}" height="{height}" fill="{BG}"/>',
            *body,
            "</svg>",
            "",
        ]
    )


def nice_ticks(top: float, count: int = 5) -> list[float]:
    raw = top / count
    mag = 10 ** math.floor(math.log10(raw))
    step = next(m * mag for m in (1, 2, 2.5, 5, 10) if m * mag >= raw)
    return [i * step for i in range(math.ceil(top / step) + 1)]


def chart_validators(g: dict) -> str:
    W, H, L, R, T, B = 720, 380, 78, 150, 36, 52
    vs = g["validators"]
    xmax = max(v["n"] for v in vs)
    yticks = nice_ticks(max(v["fullVerify"] for v in vs))
    ymax = yticks[-1]
    x = lambda n: L + (W - L - R) * n / xmax
    y = lambda v: H - B - (H - T - B) * v / ymax
    body = [f'<text x="{L}" y="22" {FONT} font-size="14" font-weight="600" fill="{INK}">Gas per header, by validator count</text>']
    for t in yticks:
        body.append(f'<line x1="{L}" x2="{W - R}" y1="{y(t):.1f}" y2="{y(t):.1f}" stroke="{GRID}"/>')
        body.append(f'<text x="{L - 8}" y="{y(t) + 4:.1f}" {FONT} font-size="11" fill="{MUTED}" text-anchor="end">{t / 1e6:g}M</text>')
    for n in (v["n"] for v in vs):
        if n in (4, 25, 50, 100, 150):
            body.append(f'<text x="{x(n):.1f}" y="{H - B + 18}" {FONT} font-size="11" fill="{MUTED}" text-anchor="middle">{n}</text>')
    body.append(f'<text x="{(L + W - R) / 2}" y="{H - 12}" {FONT} font-size="12" fill="{MUTED}" text-anchor="middle">validators in the commit</text>')
    cy = y(g["txGasCap"])
    body.append(f'<line x1="{L}" x2="{W - R}" y1="{cy:.1f}" y2="{cy:.1f}" stroke="{CAP}" stroke-dasharray="5 4"/>')
    body.append(f'<text x="{W - R + 8}" y="{cy + 4:.1f}" {FONT} font-size="11" fill="{CAP}">2^24 cap per tx</text>')
    for key, color, label in (("fullVerify", FULL, "check every signature"), ("optimistic", OPT, "optimistic: submit + finalize")):
        pts = " ".join(f"{x(v['n']):.1f},{y(v[key]):.1f}" for v in vs)
        body.append(f'<polyline points="{pts}" fill="none" stroke="{color}" stroke-width="2"/>')
        body += [f'<circle cx="{x(v["n"]):.1f}" cy="{y(v[key]):.1f}" r="3" fill="{color}"/>' for v in vs]
        last = vs[-1]
        body.append(f'<text x="{x(last["n"]) + 8:.1f}" y="{y(last[key]) + 4:.1f}" {FONT} font-size="11" fill="{color}">{label}</text>')
    body.append(f'<line x1="{L}" x2="{L}" y1="{T}" y2="{H - B}" stroke="{MUTED}"/>')
    return svg(W, H, "Gas per header by validator count: checking every signature against the optimistic client", body)


def chart_latency(lat: dict) -> str | None:
    runs = lat["neutronToSepolia"]
    if not runs:
        return None
    W, L, R, T, row = 720, 110, 40, 64, 46
    H = T + row * len(runs) + 56
    xmax = nice_ticks(max(sum(run["stages"][k]["median"] for k, _ in STAGES) for run in runs))[-1]
    x = lambda s: L + (W - L - R) * s / xmax
    body = [
        f'<text x="{L}" y="22" {FONT} font-size="14" font-weight="600" fill="{INK}">Neutron → Sepolia, median seconds per stage (devnet)</text>'
    ]
    lx = L
    for k, label in STAGES:
        body.append(f'<rect x="{lx}" y="34" width="10" height="10" fill="{STAGE_COLORS[k]}"/>')
        body.append(f'<text x="{lx + 14}" y="43" {FONT} font-size="11" fill="{MUTED}">{label}</text>')
        lx += 14 + 7 * len(label) + 18
    for t in nice_ticks(xmax):
        body.append(f'<line x1="{x(t):.1f}" x2="{x(t):.1f}" y1="{T}" y2="{T + row * len(runs)}" stroke="{GRID}"/>')
        body.append(f'<text x="{x(t):.1f}" y="{T + row * len(runs) + 16}" {FONT} font-size="11" fill="{MUTED}" text-anchor="middle">{t:g}</text>')
    for i, run in enumerate(runs):
        yy = T + i * row + 10
        body.append(f'<text x="{L - 10}" y="{yy + 17}" {FONT} font-size="12" fill="{INK}" text-anchor="end">W = {run["window"]} s</text>')
        start = 0.0
        for k, _ in STAGES:
            m = run["stages"][k]["median"]
            body.append(f'<rect x="{x(start):.1f}" y="{yy}" width="{x(start + m) - x(start):.1f}" height="24" fill="{STAGE_COLORS[k]}"/>')
            start += m
        body.append(f'<text x="{x(start) + 6:.1f}" y="{yy + 17}" {FONT} font-size="11" fill="{MUTED}">n = {run["total"]["n"]}</text>')
    body.append(f'<text x="{(L + W - R) / 2}" y="{H - 10}" {FONT} font-size="12" fill="{MUTED}" text-anchor="middle">seconds (block timestamps)</text>')
    return svg(W, H, "Neutron to Sepolia latency by stage and challenge window", body)


# ── main ────────────────────────────────────────────────────────────────────


def render_doc(doc: str, blocks: dict[str, str]) -> str:
    for name, content in blocks.items():
        pattern = re.compile(rf"(<!-- generated:{name} -->\n)(?:.*?\n)?(<!-- /generated:{name} -->)", re.DOTALL)
        if not pattern.search(doc):
            sys.exit(f"BENCHMARKS.md has no generated:{name} block")
        doc = pattern.sub(lambda m, c=content: m.group(1) + c + "\n" + m.group(2), doc)
    return doc


def main() -> None:
    ap = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    ap.add_argument("--check", action="store_true", help="fail if an output differs from the data")
    args = ap.parse_args()

    gs, gn, lat = gas_sepolia(), gas_neutron(), latency()
    live, c = testnet(), cost(gs, lat)
    pub = published(gs, live)
    summary = {
        "generatedBy": "benchmarks/report.py",
        "bootstrap": {"resamples": BOOTSTRAP_RESAMPLES, "seed": BOOTSTRAP_SEED, "interval": "95% percentile bootstrap of the median"},
        "quantiles": "linear interpolation between order statistics (type 7)",
        "gas": {"sepolia": gs, "neutron": gn},
        "latency": lat,
        "testnet": live,
        "cost": c,
        "published": pub,
        "notMeasured": [
            {"what": "Gas by validator count under Sepolia's current rules", "why": "local tools disagree on Amsterdam pricing, and the live chain has one validator set; receipts cover that set only"},
            {"what": "Execute cost by proof depth", "why": "each chain gives one proof depth at a time"},
            {"what": "Latency under load", "why": "the campaigns send transfers one at a time or a few minutes apart"},
        ],
    }
    outputs = {
        SUMMARY: json.dumps(summary, indent=2, ensure_ascii=False) + "\n",
        CHARTS / "gas-by-validators.svg": chart_validators(gs),
        DOC: render_doc(
            DOC.read_text(),
            {
                "gas-sepolia": md_gas_sepolia(gs),
                "validators": md_validators(gs),
                "gas-neutron": md_gas_neutron(gn, lat),
                "latency": md_latency(lat),
                "testnet": md_testnet(live),
                "cost": md_cost(c),
                "published": md_published(pub),
            },
        ),
    }
    lc = chart_latency(lat)
    if lc:
        outputs[CHARTS / "latency-stages.svg"] = lc

    stale = [p for p, text in outputs.items() if not p.is_file() or p.read_text() != text]
    if args.check:
        if stale:
            sys.exit("out of date (run make bench-report): " + ", ".join(rel(p) for p in stale))
        print("benchmark outputs match benchmarks/data")
        return
    for p in stale:
        p.parent.mkdir(parents=True, exist_ok=True)
        p.write_text(outputs[p])
        print(f"wrote {rel(p)}")


if __name__ == "__main__":
    main()

#!/usr/bin/env python3
"""Runs the published comparison (ecosystem US-8) and sums it up.

    benchmarks/rounds.py run     <folder> --model <model> --moons-bin <moons binary> --max-cost <dollars> [--rounds 3]
    benchmarks/rounds.py results <folder> --commit <moons commit> [--write benchmarks/results/<name>]
    benchmarks/rounds.py plan    [--rounds 3]

run SPENDS REAL USAGE: ask the owner first. It makes one run.py run at a time,
round by round, each round starting one setup later than the one before. A run
that is already in <folder> isn't made again, so a stopped run can go on, and
--rounds 1 followed by --rounds 3 adds two rounds. It stops before a run once
the CLI's own cost estimates reach --max-cost. A run that fails is a result:
nothing is retried. A run that ended without a record stops everything, since
its cost isn't known.

results reads the records and prints the tables; it calls no model. --write
saves one file for each scenario, <name>-<scenario>.json, for results/.
"""
import argparse
import hashlib
import json
import statistics
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parent
SETUPS = [("claude", "mixed"), ("moons", "mixed"), ("claude", "feature"), ("moons", "feature"),
          ("claude", "parts"), ("moons", "parts"), ("team", "parts"), ("moons", "cancel")]
NAMES = {"claude": "Claude Code alone", "moons": "one moon", "team": "a team of moons"}
TASKS = {"mixed": "Bug fix", "feature": "New feature", "parts": "Two separate parts"}
# What the comparison reports, in this order. For all of them, less is better.
MEASURES = [("wall_ms", "Time", lambda v: f"{v / 1000:.0f} s"),
            ("tokens", "Tokens", lambda v: f"{v / 1000:.0f}k"),
            ("fresh_tokens", "Tokens not from the cache", lambda v: f"{v / 1000:.0f}k"),
            ("reported_cost_usd", "CLI's cost estimate", lambda v: f"${v:.2f}"),
            ("approvals", "Questions for the person", lambda v: f"{v:.0f}"),
            ("review_lines", "Lines to review, without tests", lambda v: f"{v:.0f}"),
            ("review_test_lines", "Lines of tests to review", lambda v: f"{v:.0f}")]


def order(rounds):
    """Every run as (round, setup, scenario), alternating the setups."""
    out = []
    for n in range(rounds):
        k = n % len(SETUPS)
        out += [(n + 1, *s) for s in SETUPS[k:] + SETUPS[:k]]
    return out


def folder(base, n, setup, scenario):
    return base / f"{setup[0]}{scenario[:2]}{n}"  # short: macOS caps a socket path at 104 bytes


def value(record, name):
    c = {k: v["value"] for k, v in record["counters"].items()}
    if name == "tokens" or name == "fresh_tokens":
        if c.get("input_tokens") is None or c.get("output_tokens") is None:
            return None
        return c["input_tokens"] + c["output_tokens"] - (c["cached_input_tokens"] if name == "fresh_tokens" else 0)
    return c.get(name)


def passed(record):
    """The tool ended well and, where there is a result to check, it is right."""
    c = record["counters"]
    return c["tool_exit_code"]["value"] == 0 and c["verify_exit_code"]["value"] in (0, None)


def load(base):
    """The records made so far, as {(round, setup, scenario): record}."""
    out = {}
    for n in range(1, 100):
        for setup, scenario in SETUPS:
            f = folder(base, n, setup, scenario) / "record.json"
            if f.exists():
                out[(n, setup, scenario)] = json.loads(f.read_text())
    return out


def spent(records):
    return sum(value(r, "reported_cost_usd") or 0 for r in records.values())


def run(a):
    base = a.folder.resolve()
    base.mkdir(parents=True, exist_ok=True)
    for n, setup, scenario in order(a.rounds):
        records = load(base)
        out = folder(base, n, setup, scenario)
        if (n, setup, scenario) in records:
            continue
        if out.exists():
            sys.exit(f"{out} has no record: that run broke off and its cost isn't known. Look at it before going on.")
        cost = spent(records)
        if cost >= a.max_cost:
            sys.exit(f"stopped at the cost cap: ${cost:.2f} of ${a.max_cost:.2f}, {len(records)} runs made")
        cmd = [sys.executable, str(a.runner), setup, a.model, str(out), "--scenario", scenario]
        if setup != "claude":
            cmd += ["--moons-bin", str(a.moons_bin.resolve()), "--moons-config", "baseline"]
        print(f"round {n}: {setup} {scenario} (${cost:.2f} so far)", flush=True)
        r = subprocess.run(cmd, stdout=subprocess.DEVNULL)
        if not (out / "record.json").exists():
            sys.exit(f"{out}: run.py ended with {r.returncode} and no record")
        record = json.loads((out / "record.json").read_text())
        print(f"  {'passed' if passed(record) else 'FAILED'}, {value(record, 'wall_ms') / 1000:.0f} s, "
              f"${value(record, 'reported_cost_usd') or 0:.2f}", flush=True)
    records = load(base)
    print(f"{len(records)} runs, ${spent(records):.2f} by the CLI's own estimates")


def compare(ours, alone):
    """The rule set before the first run: a difference counts only when the two
    ranges don't touch. ours and alone are every run's value."""
    if len(ours) < 3 or len(alone) < 3:
        return "too few runs"
    if max(ours) < min(alone):
        return "less"
    if min(ours) > max(alone):
        return "more"
    return "no clear difference"


def tables(records):
    out = []
    runs = {}
    for (_, setup, scenario), r in sorted(records.items()):
        runs.setdefault((scenario, setup), []).append(r)
    for scenario, title in TASKS.items():
        setups = [s for s in NAMES if (scenario, s) in runs]
        if not setups:
            continue
        out += [f"### {title}", "", "| | " + " | ".join(NAMES[s] for s in setups) + " |", "| --- |" + " --- |" * len(setups)]
        out.append("| Runs that passed | " + " | ".join(
            f"{sum(map(passed, runs[scenario, s]))} of {len(runs[scenario, s])}" for s in setups) + " |")
        for name, label, show in MEASURES:
            row, base = [], None
            for s in setups:
                # Every run counts, also one that failed: it cost the same.
                vals = [v for v in (value(r, name) for r in runs[scenario, s]) if v is not None]
                if not vals:
                    row.append("not reported")
                    continue
                text = f"{show(statistics.median(vals))} ({show(min(vals))} to {show(max(vals))})"
                if s == "claude":
                    base = vals
                elif base:
                    text += f": {compare(vals, base)}"
                row.append(text)
            out.append(f"| {label} | " + " | ".join(row) + " |")
        out.append("")
    cancels = runs.get(("cancel", "moons"), [])
    if cancels:
        out += ["### Cancelled halfway", "", "| Run | Stopped cleanly | Processes before | Still running after | Changes to main | Time to stop |",
                "| --- | --- | --- | --- | --- | --- |"]
        for i, r in enumerate(cancels, 1):
            ms = value(r, "cancel_ms")
            out.append(f"| {i} | {'yes' if passed(r) else 'NO'} | {value(r, 'processes_seen')} | {value(r, 'processes_left')} | "
                       f"{value(r, 'main_changes')} | {'-' if ms is None else f'{ms / 1000:.1f} s'} |")
        out.append("")
    failures = [k for k, r in sorted(records.items()) if not passed(r)]
    out.append("Failed runs: " + (", ".join(f"{NAMES[s]}, {t}, round {n}" for n, s, t in failures) or "none") + ".")
    return "\n".join(out)


def digest(scenario):
    """The same digest as fixtureDigest in benchmarks_test.go."""
    h = hashlib.sha256()

    def walk(p):
        if p.is_dir():
            for c in sorted(p.iterdir(), key=lambda c: c.name.encode()):
                walk(c)
        else:
            h.update((p.relative_to(ROOT).as_posix() + "\0" + hashlib.sha256(p.read_bytes()).hexdigest() + "\n").encode())

    for name in ([scenario, "tasks_verify.sh"] if scenario in ("feature", "parts") else ["recoverability"]):
        walk(ROOT / name)
    return "sha256:" + h.hexdigest()


def results(a):
    records = load(a.folder.resolve())
    if not records:
        sys.exit("no records there")
    print(tables(records))
    if a.write:
        for scenario in dict.fromkeys(s for _, s in SETUPS):
            rs = [{"round": n, **r} for (n, _, sc), r in sorted(records.items()) if sc == scenario]
            if rs:
                f = Path(f"{a.write}-{scenario}.json")
                f.write_text(json.dumps({"v": 1, "scenario": scenario, "moons_commit": a.commit,
                                         "fixture_digest": digest(scenario), "records": rs}, indent=2) + "\n")
                print(f"wrote {f}")


def main():
    ap = argparse.ArgumentParser()
    sub = ap.add_subparsers(dest="cmd", required=True)
    p = sub.add_parser("run")
    p.add_argument("folder", type=Path)
    p.add_argument("--model", required=True)
    p.add_argument("--moons-bin", type=Path, required=True)
    p.add_argument("--max-cost", type=float, required=True)
    p.add_argument("--rounds", type=int, default=3)
    p.add_argument("--runner", type=Path, default=ROOT / "run.py", help=argparse.SUPPRESS)  # for the tests
    p = sub.add_parser("results")
    p.add_argument("folder", type=Path)
    p.add_argument("--commit", required=True)
    p.add_argument("--write")
    p = sub.add_parser("plan")
    p.add_argument("--rounds", type=int, default=3)
    a = ap.parse_args()
    if a.cmd == "plan":
        for n, setup, scenario in order(a.rounds):
            print(n, setup, scenario)
    else:
        {"run": run, "results": results}[a.cmd](a)


if __name__ == "__main__":
    main()

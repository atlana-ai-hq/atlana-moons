#!/usr/bin/env python3
"""Makes ONE live run of the mixed scenario. It spends real subscription usage.

    benchmarks/run.py claude <model> <out dir>
    benchmarks/run.py codex  <model> <out dir>
    benchmarks/run.py moons  <model> <out dir> --moons-bin <moons binary> --moons-config baseline|deterministic

<out dir> must not exist and must be outside this repository. It gets work/ (what
the agent saw), raw/ (the tool's output; keep it private) and record.json.
Nothing is retried: a run that fails is a result.
"""
import argparse
import json
import os
import re
import shlex
import shutil
import socket
import subprocess
import sys
import time
from pathlib import Path

HERE = Path(__file__).resolve().parent / "recoverability"
PROMPT = (HERE / "prompt.md").read_text()
LIMIT_S = 1800
PROTOCOL = 12  # moons' session protocol (internal/session.Version); a test keeps them equal

# The moons settings each moons setup runs with. baseline is moons' defaults;
# deterministic turns on what the deterministic-first stories added and leaves
# off by default (US-5 ops tools, US-6 manifest-fed task turns).
MOONS_CONFIGS = {
    "baseline": "apiVersion: moons/v1\n",
    "deterministic": "apiVersion: moons/v1\nops:\n  mcp: true\ntasks:\n  context: manifest\n",
}

# The commands an agent may run without a person, the same for Claude Code and
# moons: the project's checks and looking around.
ALLOWED = ["go", "gofmt", "git diff", "git status", "git log", "git show"]
LOOK = ["cd", "ls", "cat", "head", "tail", "grep", "wc", "pwd", "echo"]


def environ(out):
    """The same small environment for every setup: no session variables."""
    env = {k: os.environ[k] for k in ("HOME", "PATH", "USER", "LANG", "SHELL") if k in os.environ}
    tmp = out / "t"
    tmp.mkdir()
    env.update(TMPDIR=str(tmp), GOCACHE=str(tmp / "gocache"))  # cold, and writable in Codex's sandbox
    return env


def allowed(command):
    """Whether every part of a shell command is on the lists; else it is denied."""
    if re.search(r"[`\n]|\$\(|<\(|>\(", command):
        return False
    # Before a pipe or separator too: `2>&1|tail` is the same as `2>&1 | tail`.
    command = re.sub(r"\s(2>&1|2?>\s*/dev/null)(?=\s|$|[|;&])", " ", command)
    lex = shlex.shlex(command, posix=True, punctuation_chars=True)
    lex.whitespace_split = True
    try:
        tokens = list(lex)
    except ValueError:
        return False
    parts, part = [], []
    for t in tokens:
        if t in ("&&", "||", ";", "|"):
            parts.append(part)
            part = []
        elif t and set(t) <= set("();<>|&"):
            return False
        else:
            part.append(t)
    parts.append(part)
    return all(p and (p[0] in LOOK or any(p[: len(a.split())] == a.split() for a in ALLOWED)) for p in parts)


def asked_command(summary):
    """The command in a moons permission summary: command="…" {other fields}."""
    if not summary.startswith("command="):
        return None
    try:
        command, _ = json.JSONDecoder().raw_decode(summary[len("command="):])
    except ValueError:
        return None
    return command if isinstance(command, str) and "dangerouslyDisableSandbox" not in summary else None


def counter(value, source):
    return {"value": value, "source": source if value is not None else "unavailable"}


def run_tool(args, work, env, raw):
    with open(raw / "stdout", "wb") as o, open(raw / "stderr", "wb") as e:
        return subprocess.run(args, input=PROMPT.encode(), cwd=work, env=env, stdout=o, stderr=e, timeout=LIMIT_S).returncode


def claude(a, work, env, raw):
    code = run_tool(
        ["claude", "-p", "--output-format", "json", "--model", a.model, "--setting-sources", "", "--strict-mcp-config",
         "--no-session-persistence", "--permission-mode", "acceptEdits", "--tools", "Read,Grep,Glob,Edit,Write,Bash",
         "--allowedTools", ",".join(f"Bash({c} *)" for c in ALLOWED)], work, env, raw)
    r = json.loads((raw / "stdout").read_text())
    u = r["usage"]
    cached = u["cache_read_input_tokens"]
    return work, code, {
        "turns": counter(r.get("num_turns"), "reported"),
        "input_tokens": counter(u["input_tokens"] + u["cache_creation_input_tokens"] + cached, "reported"),
        "cached_input_tokens": counter(cached, "reported"),
        "output_tokens": counter(u["output_tokens"], "reported"),
        "reported_cost_usd": counter(r.get("total_cost_usd"), "reported"),
        "approvals": counter(0, "measured"),
        "denied_commands": counter(len(r.get("permission_denials", [])), "reported"),
    }


def codex(a, work, env, raw):
    code = run_tool(["codex", "exec", "--json", "--ephemeral", "--ignore-user-config", "--sandbox", "workspace-write",
                     "-m", a.model, "-"], work, env, raw)
    total = {"input_tokens": 0, "cached_input_tokens": 0, "output_tokens": 0}
    seen = False
    for line in (raw / "stdout").read_text().splitlines():
        try:
            e = json.loads(line)
        except ValueError:
            continue
        if e.get("type") == "turn.completed":
            seen = True
            for k in total:
                total[k] += e["usage"].get(k, 0)
    c = {k: counter(v if seen else None, "reported") for k, v in total.items()}
    # The sandbox decides alone: nobody is asked, and it counts no denials.
    c.update(turns=counter(None, ""), reported_cost_usd=counter(None, ""), approvals=counter(0, "measured"),
             denied_commands=counter(None, ""))
    return work, code, c


def moons(a, work, env, raw):
    """Delegates the prompt to `dev` through `moons serve`, as /delegate does.

    moons asks before every command; this answers by the lists above, in place
    of a person, and counts each question."""
    env.update(XDG_DATA_HOME=str(raw / "data"), XDG_STATE_HOME=str(raw / "state"), XDG_CONFIG_HOME=str(raw / "config"),
               XDG_RUNTIME_DIR=env["TMPDIR"])
    asked = denied = 0
    task = status = found = None
    with open(raw / "serve", "w") as log:
        srv = subprocess.Popen([a.moons_bin, "--lang", "en", "serve"], cwd=work, env=env,
                               stdin=subprocess.DEVNULL, stdout=log, stderr=log)
        try:
            for _ in range(100):
                found = re.search(r"serving \d+ moons on (.+?); attach", (raw / "serve").read_text())
                if found or srv.poll() is not None:
                    break
                time.sleep(0.1)
            if not found:
                sys.exit("moons serve didn't start: " + (raw / "serve").read_text())
            s = socket.socket(socket.AF_UNIX)
            s.settimeout(LIMIT_S)
            s.connect(found.group(1))
            seq = 0

            def send(typ, body):
                nonlocal seq
                seq += 1
                line = json.dumps({"v": PROTOCOL, "id": str(seq), "type": typ, "body": body})
                s.sendall((line + "\n").encode())

            send("hello", {"client": "benchmark"})
            end = time.monotonic() + LIMIT_S
            with open(raw / "approvals.jsonl", "w") as answers, s.makefile() as lines:
                for line in lines:
                    e = json.loads(line)
                    b = e.get("body") or {}
                    if e.get("err") and task is None:
                        sys.exit("moons: " + e["err"])
                    if e["type"] == "welcome":
                        send("delegate", {"moon": "dev", "prompt": PROMPT, "chat": "dev"})
                    elif e["type"] == "moon" and b["event"].get("perm_id"):
                        p = b["event"]
                        command = asked_command(p.get("perm_summary", ""))
                        ok = p.get("perm_tool") == "Bash" and command is not None and allowed(command)
                        asked, denied = asked + 1, denied + (not ok)
                        note = {"tool": p.get("perm_tool"), "summary": p.get("perm_summary"), "allow": ok}
                        answers.write(json.dumps(note) + "\n")
                        answers.flush()
                        send("answer", {"request_id": p["perm_id"], "allow": ok})
                    elif e["type"] == "task":
                        task, status = b["id"], b["status"]
                        if status in ("reported", "failed", "cancelled", "paused"):
                            break
                    if time.monotonic() > end:
                        status = "timed_out"
                        break
        finally:
            srv.terminate()
            srv.wait(30)
    state = work / ".moons" / "state"
    total, known = {"in": 0, "cached": 0, "out": 0, "cost_usd": 0.0}, False
    for f in (state / "tasks" / task).rglob("log.jsonl"):
        shutil.copy(f, raw / "log.jsonl")
        for line in f.read_text().splitlines():
            u = json.loads(line).get("usage")
            if u:
                known = True
                for k in total:
                    total[k] += u.get(k, 0)

    def val(k):
        return counter(total[k] if known else None, "reported")

    ops = {}  # the operation runs moons saved, by operation: what the ops tools ran
    for f in sorted((state / "runs").glob("op_*.json")):
        op = json.loads(f.read_text().splitlines()[0]).get("op", "?")
        ops[op] = ops.get(op, 0) + 1
    (raw / "operations.json").write_text(json.dumps(ops, indent=2, sort_keys=True) + "\n")

    trees = list((state / "worktrees").glob("wt_*"))  # the one task's
    return trees[0] if trees else work, 0 if status == "reported" else 1, {
        "turns": counter(None, ""),
        "input_tokens": val("in"),
        "cached_input_tokens": val("cached"),
        "output_tokens": val("out"),
        "reported_cost_usd": val("cost_usd"),
        "approvals": counter(asked, "measured"),
        "denied_commands": counter(denied, "measured"),
        "operation_runs": counter(sum(ops.values()), "measured"),
    }


def version(cmd, env):
    """A tool's version line, or None."""
    try:
        r = subprocess.run(cmd, capture_output=True, text=True, env=env, timeout=30)
    except (OSError, subprocess.TimeoutExpired):
        return None
    out = (r.stdout or r.stderr).strip().splitlines()
    return out[0] if r.returncode == 0 and out else None


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("setup", choices=["claude", "codex", "moons"])
    ap.add_argument("model")
    ap.add_argument("out", type=Path)
    ap.add_argument("--moons-bin")
    ap.add_argument("--moons-config", choices=sorted(MOONS_CONFIGS))
    a = ap.parse_args()
    out = a.out.resolve()
    if out.is_relative_to(HERE.parent.parent):
        sys.exit("the out dir must be outside the repository")
    if a.setup == "moons" and not (a.moons_bin and a.moons_config):
        sys.exit("--moons-bin and --moons-config are needed")
    out.mkdir(parents=True)
    raw, work = out / "raw", out / "work"
    raw.mkdir()
    shutil.copytree(HERE / "fixture", work)
    if a.setup == "moons":
        shutil.copytree(HERE / "moons", work / ".moons")
        dev = work / ".moons" / "moons" / "dev" / "moon.yaml"
        dev.write_text(dev.read_text().replace("provider: claude\n", f"provider: claude\nmodel: {a.model}\n"))
        (work / ".moons" / "moons.yaml").write_text(MOONS_CONFIGS[a.moons_config])
        (work / ".gitignore").write_text(".moons/state/\n")
    git = ["git", "-c", "user.name=bench", "-c", "user.email=bench@example.com", "-c", "commit.gpgsign=false"]
    for args in (["init", "-q", "-b", "main"], ["add", "-A"], ["commit", "-qm", "fixture"]):
        subprocess.run(git + args, cwd=work, check=True)
    env = environ(out)
    versions = {"claude": version(["claude", "--version"], env), "codex": version(["codex", "--version"], env),
                "go": version(["go", "version"], env)}
    if a.setup == "moons":
        versions["moons"] = version([a.moons_bin, "--version"], env)
    start = time.monotonic()
    result, code, counters = {"claude": claude, "codex": codex, "moons": moons}[a.setup](a, work, env, raw)
    wall = round((time.monotonic() - start) * 1000)
    v = subprocess.run([str(HERE / "verify.sh"), str(result)], capture_output=True, text=True)
    (raw / "verify").write_text(v.stdout + v.stderr)
    counters.update(
        provider_calls=counter(None, ""),
        billed_usd=counter(None, ""),
        wall_ms=counter(wall, "measured"),
        tool_exit_code=counter(code, "measured"),
        verify_exit_code=counter(v.returncode, "measured"),
    )
    setup = f"moons-{a.moons_config}" if a.setup == "moons" else {"claude": "claude-code-direct", "codex": "codex-direct"}[a.setup]
    record = {"setup": setup, "scenario": "mixed", "status": "captured", "model": a.model, "effort": "default",
              "versions": {k: v for k, v in versions.items() if v}, "counters": counters}
    if a.setup == "moons":
        record["moons_config"] = MOONS_CONFIGS[a.moons_config]
    (out / "record.json").write_text(json.dumps(record, indent=2) + "\n")
    print(json.dumps(record, indent=2))


if __name__ == "__main__":
    main()

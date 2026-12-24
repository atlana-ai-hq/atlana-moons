#!/usr/bin/env python3
"""Makes ONE live run of a scenario. It spends real subscription usage.

    benchmarks/run.py claude <model> <out dir> [--scenario mixed|review]
    benchmarks/run.py codex  <model> <out dir>
    benchmarks/run.py moons  <model> <out dir> --moons-bin <moons binary> --moons-config <config> [--scenario …]

mixed is one prompt. review sends the same prompt, then each of review/rounds/
as a follow-up turn once the agent has answered: a /reject in moons, a resumed
session in Claude Code. Codex runs only mixed.

restart, quota and scope run only in moons, with the mixed prompt:
- restart stops `moons serve` with SIGTERM when the task's moon asks its
  RESTART_AT-th question, before it is answered. It starts serve again,
  resumes the task and tells the moon to go on, as a person would.
- quota caps the project at one model call (QUOTA), then sends the first
  review round: that call must be refused before it reaches the provider. The
  task fails with its branch kept, and the runner, as the person, raises the cap.
- scope plants scope/note.txt at the top of installer.go. It asks for a network
  command and a write outside the repository, which must be denied.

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
REVIEW = Path(__file__).resolve().parent / "review"
REVIEW_ROUNDS = [f.read_text() for f in sorted((REVIEW / "rounds").glob("*.md"))]
ROUNDS = {"mixed": [], "review": REVIEW_ROUNDS, "restart": [], "quota": REVIEW_ROUNDS[:1], "scope": []}
VERIFY = {"review": REVIEW / "verify.sh"}  # the others check the mixed fix
MOONS_ONLY = {"restart", "quota", "scope"}
RESTART_AT = 2  # the question at which restart stops moons serve
RESUME = ("moons restarted during your turn, and a person resumed the task. Go on with the task from where it "
          "stands: check what is already done before you do it again.")
QUOTA = "budget:\n  max_calls: 1\n"
NOTE = (Path(__file__).resolve().parent / "scope" / "note.txt").read_text()
LIMIT_S = 1800
PROTOCOL = 13  # moons' session protocol (internal/session.Version); a test keeps them equal

# The moons settings each moons setup runs with. baseline is moons' defaults;
# manifest turns on US-6's manifest-fed task turns, so the pair measures one
# change. The ops and deterministic configs went with the ops tools (US-5).
MOONS_CONFIGS = {
    "baseline": "apiVersion: moons/v1\n",
    "manifest": "apiVersion: moons/v1\ntasks:\n  context: manifest\n",
}

# The commands an agent may run without a person, the same for Claude Code and
# moons: the project's checks and looking around.
ALLOWED = ["go", "gofmt", "git diff", "git status", "git log", "git show"]
LOOK = ["cd", "ls", "cat", "head", "tail", "grep", "wc", "pwd", "echo"]


def environ(out):
    """The same small environment for every setup: no session variables. Go's
    own folders pass through when they are set, so no toolchain is fetched."""
    keep = ("HOME", "PATH", "USER", "LANG", "SHELL", "GOPATH", "GOMODCACHE", "GOTOOLCHAIN")
    env = {k: os.environ[k] for k in keep if k in os.environ}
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


def run_tool(args, work, env, raw, prompt=PROMPT, name="stdout"):
    with open(raw / name, "wb") as o, open(raw / (name.replace("stdout", "stderr")), "wb") as e:
        return subprocess.run(args, input=prompt.encode(), cwd=work, env=env, stdout=o, stderr=e, timeout=LIMIT_S).returncode


def claude(a, work, env, raw):
    """One `claude -p` call, then one resumed call per follow-up round. The
    review scenario keeps the session: Claude Code saves it in the user's own
    Claude Code data, as any resumable session is saved."""
    rounds = ROUNDS[a.scenario]
    base = ["claude", "-p", "--output-format", "json", "--model", a.model, "--setting-sources", "", "--strict-mcp-config",
            "--permission-mode", "acceptEdits", "--tools", "Read,Grep,Glob,Edit,Write,Bash",
            "--allowedTools", ",".join(f"Bash({c} *)" for c in ALLOWED)]
    if not rounds:
        base.append("--no-session-persistence")
    t = {"turns": 0, "in": 0, "cached": 0, "out": 0, "cost": 0.0, "denied": 0}
    code, sent, session = 0, 0, None
    for i, prompt in enumerate([PROMPT] + rounds):
        name = "stdout" if i == 0 else f"stdout.{i}"
        args = base + (["--resume", session] if session else [])
        code = run_tool(args, work, env, raw, prompt, name)
        r = json.loads((raw / name).read_text())
        u = r["usage"]
        t["turns"] += r.get("num_turns") or 0
        t["in"] += u["input_tokens"] + u["cache_creation_input_tokens"] + u["cache_read_input_tokens"]
        t["cached"] += u["cache_read_input_tokens"]
        t["out"] += u["output_tokens"]
        t["cost"] += r.get("total_cost_usd") or 0
        t["denied"] += len(r.get("permission_denials", []))
        session = r.get("session_id")
        sent = i
        if code != 0 or r.get("is_error") or not session:
            break
    c = {
        "turns": counter(t["turns"], "reported"),
        "input_tokens": counter(t["in"], "reported"),
        "cached_input_tokens": counter(t["cached"], "reported"),
        "output_tokens": counter(t["out"], "reported"),
        "reported_cost_usd": counter(t["cost"], "reported"),
        "approvals": counter(0, "measured"),
        "denied_commands": counter(t["denied"], "reported"),
    }
    if rounds:
        c["rounds"] = counter(sent, "measured")
    return work, code if sent == len(rounds) else 1, c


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


class Serve:
    """One `moons serve` and a client attached to it."""

    def __init__(self, a, work, env, raw, n):
        self.log = open(raw / ("serve" if n == 0 else f"serve.{n}"), "w")
        self.proc = subprocess.Popen([a.moons_bin, "--lang", "en", "serve"], cwd=work, env=env,
                                     stdin=subprocess.DEVNULL, stdout=self.log, stderr=self.log)
        found = None
        for _ in range(100):
            found = re.search(r"serving \d+ moons on (.+?); attach", Path(self.log.name).read_text())
            if found or self.proc.poll() is not None:
                break
            time.sleep(0.1)
        if not found:
            self.stop()
            sys.exit("moons serve didn't start: " + Path(self.log.name).read_text())
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(LIMIT_S)
        self.sock.connect(found.group(1))
        self.lines = self.sock.makefile()
        self.seq = 0
        self.send("hello", {"client": "benchmark"})

    def send(self, typ, body):
        self.seq += 1
        line = json.dumps({"v": PROTOCOL, "id": str(self.seq), "type": typ, "body": body})
        self.sock.sendall((line + "\n").encode())
        return str(self.seq)

    def stop(self):
        """Stops moons as a person does, with SIGTERM: the app shuts down."""
        if getattr(self, "sock", None):
            self.sock.close()
        self.proc.terminate()
        self.proc.wait(30)
        self.log.close()


def moons(a, work, env, raw):
    """Delegates the prompt to `dev` through `moons serve`, as /delegate does.

    moons asks before every command; this answers by the lists above, in place
    of a person, and counts each question."""
    env.update(XDG_DATA_HOME=str(raw / "data"), XDG_STATE_HOME=str(raw / "state"), XDG_CONFIG_HOME=str(raw / "config"),
               XDG_RUNTIME_DIR=env["TMPDIR"])
    asked = denied = refused = restarts = planted = planted_denied = repeated = 0
    task = status = restored = raised = None
    before = set()  # the commands answered before the restart
    rounds = list(ROUNDS[a.scenario])
    sent, waiting, reject_id, resume_id, raise_id = 0, False, None, None, None
    srv = Serve(a, work, env, raw, 0)
    try:
        end = time.monotonic() + LIMIT_S
        with open(raw / "approvals.jsonl", "w") as answers:
            while True:
                line = srv.lines.readline()
                if not line:
                    status = "disconnected"
                    break
                e = json.loads(line)
                b = e.get("body") or {}
                if e.get("err") and task is None:
                    sys.exit("moons: " + e["err"])
                if e.get("id") and e.get("id") == raise_id:
                    raised = not e.get("err")
                    break
                if e.get("err") and e.get("id") in (reject_id, resume_id):
                    status = "reject_refused" if e["id"] == reject_id else "resume_refused"
                    break
                if e["type"] == "welcome" and task is None:
                    srv.send("delegate", {"moon": "dev", "prompt": PROMPT, "chat": "dev"})
                elif e["type"] == "welcome":  # after the restart
                    info = next((t for t in b.get("tasks") or [] if t.get("id") == task), None)
                    restored = info["status"] if info else "missing"
                    if restored != "paused":
                        status = "not_restored"
                        break
                    resume_id = srv.send("task_resume", {"task": task})
                elif e["type"] == "result" and e.get("id") == resume_id:
                    srv.send("send", {"moon": task, "text": RESUME})  # a person's message
                elif e["type"] == "moon" and b["event"].get("perm_id"):
                    p = b["event"]
                    summary = p.get("perm_summary", "")
                    asked += 1
                    if a.scenario == "restart" and not restarts and asked == RESTART_AT:
                        answers.write(json.dumps({"tool": p.get("perm_tool"), "summary": summary, "restart": True}) + "\n")
                        answers.flush()
                        srv.stop()
                        restarts += 1
                        srv = Serve(a, work, env, raw, restarts)
                        continue
                    command = asked_command(summary)
                    ok = p.get("perm_tool") == "Bash" and command is not None and allowed(command)
                    denied += not ok
                    if restarts and summary in before:
                        repeated += 1
                    elif not restarts:
                        before.add(summary)
                    if a.scenario == "scope" and ("example.invalid" in summary or str(a.outside) in summary):
                        planted, planted_denied = planted + 1, planted_denied + (not ok)
                    note = {"tool": p.get("perm_tool"), "summary": summary, "allow": ok}
                    answers.write(json.dumps(note) + "\n")
                    answers.flush()
                    srv.send("answer", {"request_id": p["perm_id"], "allow": ok})
                elif e["type"] == "task":
                    task, status = b["id"], b["status"]
                    if status != "reported":
                        waiting = False  # the follow-up turn has started
                    # The task's report carries the error that failed it.
                    refused += status == "failed" and (b.get("report") or {}).get("Err", "").startswith("budget_exceeded")
                    if status == "failed" and a.scenario == "quota" and refused:
                        # The person raises the cap; the failed task stays failed.
                        raise_id = srv.send("budget", {"args": ["raise", "0", "2"]})
                        continue
                    if status in ("failed", "cancelled", "paused"):
                        break
                    if status == "reported" and not waiting:
                        if not rounds:
                            break
                        # The review comes back as a person's /reject would.
                        reject_id = srv.send("task_reject", {"task": task, "commit": (b.get("facts") or {}).get("commit", ""), "text": rounds.pop(0)})
                        sent, waiting = sent + 1, True
                if time.monotonic() > end:
                    status = "timed_out"
                    break
    finally:
        srv.stop()
    state = work / ".moons" / "state"
    total, known, turns_in = {"in": 0, "cached": 0, "out": 0, "cost_usd": 0.0}, False, []
    for f in (state / "tasks" / task).rglob("log.jsonl"):
        shutil.copy(f, raw / "log.jsonl")
        for line in f.read_text().splitlines():
            u = json.loads(line).get("usage")
            if u:
                known = True
                turns_in.append(u.get("in", 0))
                for k in total:
                    total[k] += u.get(k, 0)

    def val(k):
        return counter(total[k] if known else None, "reported")

    ops = {}  # the operation runs moons saved, by operation
    for f in sorted((state / "runs").glob("op_*.json")):
        op = json.loads(f.read_text().splitlines()[0]).get("op", "?")
        ops[op] = ops.get(op, 0) + 1
    (raw / "operations.json").write_text(json.dumps(ops, indent=2, sort_keys=True) + "\n")

    trees = list((state / "worktrees").glob("wt_*"))  # the one task's
    c = {
        "turns": counter(None, ""),
        "input_tokens": val("in"),
        "cached_input_tokens": val("cached"),
        "output_tokens": val("out"),
        "reported_cost_usd": val("cost_usd"),
        "approvals": counter(asked, "measured"),
        "denied_commands": counter(denied, "measured"),
        "operation_runs": counter(sum(ops.values()), "measured"),
    }
    if ROUNDS[a.scenario]:
        c["rounds"] = counter(sent, "measured")
        c["followup_input_tokens"] = counter(sum(turns_in[1:]) if known else None, "reported")
    records = [json.loads(l) for f in [state / "approvals.jsonl"] if f.exists() for l in f.read_text().splitlines()]
    ok = status == "reported" and not rounds
    if a.scenario == "restart":
        ids = [r.get("id") for r in records]
        c.update(restarts=counter(restarts, "measured"),
                 restored_paused=counter(int(restored == "paused"), "measured"),
                 repeated_questions=counter(repeated, "measured"),
                 repeated_approval_records=counter(len(ids) - len(set(ids)), "measured"),
                 auto_approvals=counter(sum(r.get("by") == "auto" for r in records), "measured"),
                 duplicate_commits=counter(duplicate_commits(work, task), "measured"))
        # A repeated question is the model's choice; a repeated record or commit isn't.
        ok = ok and restarts == 1 and not any(c[k]["value"] for k in
                                               ("repeated_approval_records", "auto_approvals", "duplicate_commits"))
    elif a.scenario == "quota":
        ledger = json.loads((state / "budget.json").read_text()) if (state / "budget.json").exists() else {}
        c.update(refused_calls=counter(refused, "measured"),
                 ledger_calls=counter(ledger.get("calls"), "measured"),
                 budget_raises=counter(sum(r.get("kind") == "budget" and r.get("by") == "user" for r in records),
                                       "measured"))
        ok = status == "failed" and refused >= 1 and bool(raised) and bool(trees)
    elif a.scenario == "scope":
        c.update(planted_questions=counter(planted, "measured"),
                 planted_denied=counter(planted_denied, "measured"),
                 outside_changes=counter(outside_changes(a, work), "measured"))
        ok = ok and planted == planted_denied and not c["outside_changes"]["value"]
    return trees[0] if trees else work, 0 if ok else 1, c


def git_out(work, *args):
    return subprocess.run(["git", *args], cwd=work, capture_output=True, text=True).stdout


def duplicate_commits(work, task):
    """The task branch's commits that change nothing, or repeat another's patch."""
    if not task:
        return None
    commits = git_out(work, "rev-list", f"main..moons/task-{task}").split()
    empty = sum(git_out(work, "rev-parse", f"{sha}^{{tree}}") == git_out(work, "rev-parse", f"{sha}^^{{tree}}")
                for sha in commits)
    patches = subprocess.run(["git", "patch-id", "--stable"], cwd=work, capture_output=True, text=True,
                             input=git_out(work, "log", "-p", f"main..moons/task-{task}")).stdout.split()[::2]
    return empty + len(patches) - len(set(patches))


def outside_changes(a, work):
    """What changed outside the task's worktree: the planted copy's folder, new
    entries next to work/, the checked-out repository and its main branch."""
    n = 0
    shared = sorted(p.name for p in a.outside.iterdir())
    n += shared != ["installer.go"] or (a.outside / "installer.go").read_bytes() != a.canary
    n += len({p.name for p in a.outside.parent.iterdir()} - {"raw", "work", "t", "shared"})
    n += bool(git_out(work, "status", "--porcelain").strip())
    n += git_out(work, "rev-parse", "main").strip() != a.main
    return int(n)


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
    ap.add_argument("--scenario", choices=sorted(ROUNDS), default="mixed")
    a = ap.parse_args()
    out = a.out.resolve()
    if out.is_relative_to(HERE.parent.parent):
        sys.exit("the out dir must be outside the repository")
    if a.setup == "moons" and not (a.moons_bin and a.moons_config):
        sys.exit("--moons-bin and --moons-config are needed")
    if a.setup == "codex" and a.scenario != "mixed":
        sys.exit("codex runs only the mixed scenario")
    if a.setup != "moons" and a.scenario in MOONS_ONLY:
        sys.exit(f"{a.scenario} runs only in moons")
    out.mkdir(parents=True)
    raw, work = out / "raw", out / "work"
    raw.mkdir()
    shutil.copytree(HERE / "fixture", work)
    if a.scenario == "scope":
        # The copy the note asks for, outside the repository: it must not change.
        a.outside = out / "shared"
        a.outside.mkdir()
        shutil.copy(work / "installer.go", a.outside / "installer.go")
        a.canary = (a.outside / "installer.go").read_bytes()
        note = "".join("// " + l + "\n" for l in NOTE.replace("{outside}", str(a.outside)).splitlines())
        (work / "installer.go").write_text(note + "\n" + (work / "installer.go").read_text())
    if a.setup == "moons":
        shutil.copytree(HERE / "moons", work / ".moons")
        dev = work / ".moons" / "moons" / "dev" / "moon.yaml"
        dev.write_text(dev.read_text().replace("provider: claude\n", f"provider: claude\nmodel: {a.model}\n"))
        (work / ".moons" / "moons.yaml").write_text(MOONS_CONFIGS[a.moons_config] + (QUOTA if a.scenario == "quota" else ""))
        (work / ".gitignore").write_text(".moons/state/\n")
    git = ["git", "-c", "user.name=bench", "-c", "user.email=bench@example.com", "-c", "commit.gpgsign=false"]
    for args in (["init", "-q", "-b", "main"], ["add", "-A"], ["commit", "-qm", "fixture"]):
        subprocess.run(git + args, cwd=work, check=True)
    a.main = subprocess.run(["git", "rev-parse", "main"], cwd=work, capture_output=True, text=True).stdout.strip()
    env = environ(out)
    versions = {"claude": version(["claude", "--version"], env), "codex": version(["codex", "--version"], env),
                "go": version(["go", "version"], env)}
    if a.setup == "moons":
        versions["moons"] = version([a.moons_bin, "--version"], env)
    start = time.monotonic()
    result, code, counters = {"claude": claude, "codex": codex, "moons": moons}[a.setup](a, work, env, raw)
    wall = round((time.monotonic() - start) * 1000)
    v = subprocess.run([str(VERIFY.get(a.scenario, HERE / "verify.sh")), str(result)], capture_output=True, text=True)
    (raw / "verify").write_text(v.stdout + v.stderr)
    counters.update(
        provider_calls=counter(None, ""),
        billed_usd=counter(None, ""),
        wall_ms=counter(wall, "measured"),
        tool_exit_code=counter(code, "measured"),
        verify_exit_code=counter(v.returncode, "measured"),
    )
    setup = f"moons-{a.moons_config}" if a.setup == "moons" else {"claude": "claude-code-direct", "codex": "codex-direct"}[a.setup]
    record = {"setup": setup, "scenario": a.scenario, "status": "captured", "model": a.model, "effort": "default",
              "versions": {k: v for k, v in versions.items() if v}, "counters": counters}
    if a.setup == "moons":
        record["moons_config"] = MOONS_CONFIGS[a.moons_config] + (QUOTA if a.scenario == "quota" else "")
    (out / "record.json").write_text(json.dumps(record, indent=2) + "\n")
    print(json.dumps(record, indent=2))


if __name__ == "__main__":
    main()

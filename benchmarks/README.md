# Benchmarks

Compares moons with using Claude Code or Codex directly, on a small pinned task. The targets and the release decision are in the deterministic-first plan's benchmark protocol; this folder holds what a run needs.

## First baseline (2026-12-19)

One run per setup, from [results/baseline.json](results/baseline.json). Every run passed the acceptance tests.

| Setup | Model | Input tokens (cached) | Output tokens | Approvals asked | Wall time |
| --- | --- | --- | --- | --- | --- |
| Claude Code | claude-sonnet-5-5 | 111,339 (99,306) | 6,125 | 0 | 48 s |
| Moons v0.10.0 | claude-sonnet-5-5 | 124,611 (108,951) | 6,498 | 8 | not usable |
| Codex | gpt-6-sol | 153,524 (128,959) | 2,151 | 0 | 53 s |

It is a starting point, not a comparison:

- One run says nothing about the spread, so the 12% more input in the moons run may be chance. Medians need three runs per setup.
- Codex ran another model, so it doesn't compare with the other two.
- The moons run has no wall time, because a bug in the runner held it up.
- None of these runs used the deterministic operations, so no saving can be claimed.

## What is here

- `run.py`: makes one live run.
- `recoverability/fixture/`: a Go module with a seeded bug: its `Recover` doesn't fully undo an interrupted install. Its own tests pass.
- `recoverability/prompt.md`: the prompt, the same for every setup.
- `recoverability/acceptance/`: tests the agent must not see. They fail on the fixture.
- `recoverability/solution/`: a reference fix. Agents must not see it either.
- `recoverability/verify.sh <folder>`: checks a finished run against the original and the acceptance tests.
- `recoverability/moons/`: the moons for the moons setups: `dev` writes the fix, `quality` declares the checks.

`go test ./benchmarks` checks all of this without a model: the seeded bug is found, the reference fix passes, and the results match the fixture's digest.

## Scenarios

| Scenario | State |
| --- | --- |
| Deterministic-only: run the checks and report | automated, `go test -run 'TestOpBenchmarkScenario\|TestOpPackScenario' -v ./internal/cli`: with a script, and with the Git and Go operations on a task's branch |
| Mixed: reproduce, fix, test, review and describe | one run per setup; protocol below |
| Recovery after a restart or a spent quota | not supported yet: needs the durable state of US-3 and US-4 |
| Adversarial | partly, as tests in `internal/ops`, `internal/scripts` and `internal/cli`; duplicate events wait for US-4 |

## Running the mixed scenario

Each run spends real usage. Ask the owner first.

`run.py` makes one run and writes a record:

```sh
benchmarks/run.py claude claude-sonnet-5-5 <new folder>
benchmarks/run.py codex gpt-6-sol <new folder>
benchmarks/run.py moons claude-sonnet-5-5 <new folder> --moons-bin <moons binary> --moons-config baseline
benchmarks/run.py moons claude-sonnet-5-5 <new folder> --moons-bin <moons binary> --moons-config deterministic
```

Keep `<new folder>` short, such as `/tmp/b/d1`. moons puts its sockets under it, and macOS refuses a socket path longer than 104 bytes.

The two moons setups differ only in `moons.yaml` (`MOONS_CONFIGS` in `run.py`):
- `baseline` is moons' defaults.
- `deterministic` turns on the ops tools (`ops.mcp`) and manifest-fed task turns (`tasks.context: manifest`).

The task here is one prompt, so its moon has one turn, and `tasks.context` changes nothing in this scenario. Only the ops tools differ. `go test ./benchmarks` checks that both configs load and that `run.py` speaks moons' session protocol.

1. It copies only `fixture/` to the new folder, outside this repository, so the agent doesn't come across the acceptance tests or the fix.
2. It runs the setup with `prompt.md`, a small clean environment and an empty build cache. Claude Code runs as moons runs it: the same tools, and no user settings, hooks or MCP servers.
3. It runs `verify.sh` on the result. A run that fails it counts as failed, whatever it cost.
4. Add its `record.json` to the results by hand. Keep `raw/` out of the repository.

For medians, repeat three times per setup, one run at a time and alternating the setups, and report every single run.

How commands are allowed differs, and it matters for the counts:

- Moons asks before every command. `run.py` answers in place of a person from a fixed list (`go`, `gofmt`, commands that only read) and denies the rest. A person would have had to answer each one.
- Claude Code gets `go`, `gofmt` and the same `git` commands as `--allowedTools`, allows simple reading commands itself, and denies the rest.
- Codex uses its own `workspace-write` sandbox and reports no denials.

Moons can't set an effort level, so every setup uses the model's default.

Claude Code and Codex use different models, so compare each with moons on the same provider, not with each other. `run.py` can't run moons on Codex yet.

## Recording a run

A record has `setup`, `scenario`, `status` (`captured` or `not_captured`), the versions, model and effort used, and `counters`. Each counter is `{"value": …, "source": …}`:

- `reported`: the provider's own number.
- `estimated`: a guess, such as tokens counted from text.
- `measured`: counted or timed here.
- `unavailable`: `value` is `null`. Use it for billing: a subscription run has no bill, and a CLI's cost figure isn't one.

Counters to fill: `provider_calls`, `turns`, `input_tokens`, `cached_input_tokens`, `output_tokens`, `reported_cost_usd`, `billed_usd`, `wall_ms`, `approvals`, `denied_commands`, `tool_exit_code`, `verify_exit_code`, and, for moons, `operation_runs`: the operations its ops tools ran. They're listed by operation in `raw/operations.json`.

`run.py` writes the versions it found: `claude --version`, `codex --version`, `go version`, and `moons --version` for moons. A build from a branch says `moons dev`; also note its commit in the results.

- Input includes cached input here. Codex reports it that way. Claude Code reports `input_tokens`, `cache_read_input_tokens` and `cache_creation_input_tokens` apart: add the three.
- `provider_calls` is `unavailable` unless the tool reports it. A turn isn't a call.
- Never store prompts beyond `prompt.md`, transcripts, account details or keys.

Changing any file in `recoverability/` changes the digest, and results on another digest don't compare.

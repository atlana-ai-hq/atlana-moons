# Benchmarks

Compares moons with using Claude Code or Codex directly, on a small pinned task. The targets and the release decision are in the deterministic-first plan's benchmark protocol; this folder holds what a run needs.

**No live baseline has been captured yet.** [results/baseline.json](results/baseline.json) says what is missing. Don't quote a saving before it is filled.

## What is here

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
| Deterministic-only: run the checks and report | automated, `go test -run TestOpBenchmarkScenario -v ./internal/cli` |
| Mixed: reproduce, fix, test, review and describe | protocol below; not run |
| Recovery after a restart or a spent quota | not supported yet: needs the durable state of US-3 and US-4 |
| Adversarial | partly, as tests in `internal/ops`, `internal/scripts` and `internal/cli`; duplicate events wait for US-4 |

## Running the mixed scenario

Each run spends real usage. Ask the owner first.

1. Copy only `fixture/` to a new folder outside this repository, then `git init` and commit it, so the agent can't find the acceptance tests or the fix.
2. Run one setup with `prompt.md`. Use one named model and effort for the paired runs, and write both down:
   - Claude Code: `claude -p --output-format json --model <model> --effort <level> --setting-sources project --strict-mcp-config --permission-mode acceptEdits --allowedTools "Bash(go *)" "Bash(gofmt *)" "Bash(git diff *)" < prompt.md`
   - Codex: `codex exec --json --ephemeral --ignore-user-config --sandbox workspace-write -m <model> - < prompt.md`
   - Moons v0.10.0: also copy `moons/` to `.moons/`, set the same model on `dev`, commit, open `moons` and `/delegate @dev` the prompt. Approve or reject as usual and count each answer.
3. Run `verify.sh` on the result: the folder, or the task's worktree for moons. A run that fails it counts as failed, whatever it cost.
4. Add a record to the results. Repeat three times per setup when the quota allows, alternate the setups, and report medians, ranges and every single run.

Claude Code and Codex use different models, so compare each with moons on the same provider, not with each other.

## Recording a run

A record has `setup`, `scenario`, `status` (`captured` or `not_captured`), the versions, model and effort used, and `counters`. Each counter is `{"value": …, "source": …}`:

- `reported`: the provider's own number.
- `estimated`: a guess, such as tokens counted from text.
- `measured`: counted or timed here.
- `unavailable`: `value` is `null`. Use it for billing: a subscription run has no bill, and a CLI's cost figure isn't one.

Counters to fill: `provider_calls`, `input_tokens`, `cached_input_tokens`, `output_tokens`, `reported_cost_usd`, `billed_usd`, `wall_ms`, `approvals`, `other_interventions`, `verify_exit_code`.

- Input includes cached input here. Codex reports it that way. Claude Code reports `input_tokens`, `cache_read_input_tokens` and `cache_creation_input_tokens` apart: add the three.
- `provider_calls` is `unavailable` unless the tool reports it. A turn isn't a call.
- Never store prompts beyond `prompt.md`, transcripts, account details or keys.

Changing any file in `recoverability/` changes the digest, and results on another digest don't compare.

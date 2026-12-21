# ADR 0006: workflows and budgets

- Status: proposed, for review with deterministic-first US-4 (event-driven workflows and token budgets)
- Date: 2026-12-21

## Context

US-1 to US-3 gave moons operations that run without a model, saved and sealed evidence, and `report.bundle`. Before this change:

- **Running them in order** was up to a person or an agent: there was no way to say "run the tests, let a moon fix what failed, check the diff, then ask me".
- **Budgets:**
  - A goal's budget stopped new steps, but its running tasks kept making calls.
  - A call with no usage reported counted as nothing, unless it was cancelled.
  - There was no cap on the project's calls together, and no cap on how many calls it makes.
  - Repeated rate limits weren't noticed.

## Decision

### Workflows

1. A workflow is a file, `.moons/workflows/<name>.yaml` (`workflow.schema.json`): at most 20 steps and no cycles. Each step is exactly one of:
   - an **op**, an operation from `moons op list`, run by the same dispatcher as `moons op`;
   - a **task**, a prompt delegated to a moon through the task supervisor (parent kind `workflow`);
   - a **gate**, a question a person answers through the approval queue.
2. The engine (`internal/workflow`) keeps only the run record: `.moons/state/workflows/<id>/run.json`, plus the definition it started with, checked by digest. A run never picks up a later edit of its file. It schedules no work of its own: operations, tasks and approvals stay with their owners.
3. **Events:**
   - A task's update only wakes the run. The step's state is read from `task.json`, so a duplicate, late or out-of-order event changes nothing; handled keys are kept as well.
   - A task step is done when its merge is approved, not when it reports.
4. **Restart:**
   - An operation in flight that only reads runs again.
   - Any other operation in flight becomes `unknown` (`uncertain_side_effect`), and the run stops until a person types `/workflow resume`.
   - A gate is asked again with the same request id.
   - A task step is read from `task.json`.
5. **Gates:**
   - Only a person answers a gate: `/workflow approve|reject` in the app, or `moons workflow approve` after a typed yes on a terminal. `--auto-approve` never answers one.
   - Before a gate is asked, `report.bundle` checks the operations it `require`s against the files as they are. Read-only ones run once more; if they are still stale, or one of them writes, the gate blocks with `evidence_stale`.
6. **Limits:**
   - Retries are 0 to 3 per step, and happen only for rate limits, timeouts and unavailable providers. An operation that writes is never retried.
   - `max_parallel` (1 to 10) bounds a run's operations and tasks; `tasks.max_running` still bounds the tasks. A task that can't start for `too_many_tasks` waits for another task to end.
   - A failed step blocks every step that needs it, and the run fails.
   - Cancelling a run cancels its operations, its tasks (their branches stay) and its gates.

### Budgets

1. **Every call is guarded.** Every model call the app makes goes through a `budget.Guard` on the project's ledger, `.moons/state/budget.json`. That covers chats, tasks, groups, channel summaries, and backup models within a call.
2. **What the guard checks before a call:**
   - `moons.yaml` `budget.max_tokens` and `budget.max_calls`: the project's calls together, until a person raises or resets them.
   - The breaker.
   - For a task, the budget of its goal and of every goal above it.
3. **How the checks count:**
   - A call counts when it starts, so calls started together can't pass `max_calls`.
   - An input whose estimate (characters over 4) alone would pass `max_tokens` isn't sent.
4. **The breaker.** After `budget.rate_limit_trips` (default 2) calls in a row that end rate limited, the breaker opens (`circuit_open`). It is kept in `budget.json`, and no call is made until a person types `/budget project resume`. A reset doesn't close it.
5. **A task's own cap.** `tasks.task_budget` caps one task's moon over all its sessions. A person's `/budget <n>` raises it, and the raise is kept in the task's `state.json`. `moon.yaml` `max_tokens_per_session` keeps its meaning: it refuses only once it is reached.
6. **Usage that isn't reported:**
   - A call that ends with no usage, or is cut short, counts an estimate, labelled `estimated`. `budget.json` keeps the estimated part apart.
   - A call the provider refused before streaming anything counts as a call with no tokens.
7. **Who stops what:**
   - Only the moon's own budget puts it in `budget_exceeded`.
   - A project or goal refusal fails that turn, and the next call is checked again.
   - A task whose turn is refused fails, with its branch kept.
8. **A person's controls:**
   - `/budget project [status|raise <tokens> [calls]|reset|resume]`, also through `moons serve` (protocol v12).
   - `moons budget status` reads the file. `moons budget raise|reset|resume` needs a typed yes on a terminal.
   - Each change is logged in `approvals.jsonl` with `by: user`. No orchestrator tool can change a budget.
9. **A file that can't be read.** A `budget.json` that can't be read stops every call until a person resets it, and no call overwrites it.

## What "limit" means here

None of these is a hard limit on tokens or cost. A cap refuses the **next** call. It can't stop a call already running: a provider reports usage only at the end, so one call may end past a cap. What it used is counted, and every later call is refused.

Cancelling a call doesn't mean the provider stops billing:

| Driver | Usage reported | On cancel |
| --- | --- | --- |
| Claude Code, Codex, Gemini, opencode CLIs | at the end of the call | the process is killed; tokens already generated may still be billed, and moons counts an estimate |
| Grok CLI, generic HTTP | not reported | moons always counts an estimate |
| Anthropic, OpenAI, Gemini, xAI, OpenRouter APIs | at the end of the call | the request is closed; the provider may still bill what it generated, and moons counts an estimate |
| local models | estimated by the driver | the request is closed |

## Limits to know

- **One process.** The ledger is held by one moons process, the TUI or `moons serve`. Two processes on one project each count their own calls into the same file, and the last write wins.
- **Remote workers.** Calls made on a remote worker (`/delegate --on`) aren't checked against this project's ledger.
- **Goal budgets.** A goal's spend is what its tasks reported, so a task's call counts toward its goal after that turn.
- **Estimates.** An estimate is a character count over 4, not the provider's tokenizer.
- **Gate evidence.** A gate's evidence check needs `.moons/state/` ignored by Git, as `moons init` sets it. Otherwise each saved record changes the files, and every gate blocks with `evidence_stale`. This fails closed.

## Not in this story

The `context.manifest` operation (US-3) isn't fed to moon turns yet. A follow-up story proposes it with measurements. Nothing here claims token savings.

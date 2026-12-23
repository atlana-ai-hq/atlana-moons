# ADR 0001: deterministic operations run without a model

- Status: proposed, for review with US-1 of the deterministic-first plan
- Date: 2026-12-19
- Baseline: v0.10.0 (`develop` at `29eda15`, same tree as the tag)

## Context

Moons spends model turns on work that code can do: reading status, running checks, parsing their output. The deterministic-first plan wants known operations to run without a model, through one dispatcher, under the limits moons already has. This ADR records what exists, what is reused and what the dispatcher promises.

## Decision

1. `internal/ops` holds a registry of typed operations and the only dispatcher. An operation has a stable ID and version, a definition digest, a typed input, the capabilities it needs, and time and output limits.
2. Operations are defined in Go. `moon.yaml` doesn't change: CI holds `moon.schema.json` equal to Station's copy, so a new field would need a Station release first.
3. Policy stays where it is. `script.run` goes through `scripts.Gate` with the same role check, pause, approvals and runner as a moon's turn. There is no second approval store, queue or runner.
4. A refusal is final. `denied`, `unsupported` and `blocked` mean the operation never ran; the dispatcher has no fallback to a shell, a model or another operation.
5. Only a person at a terminal, or in the app, approves a script. `moons op run` has no flag for it.
6. Two operations ship: `project.validate` and `script.run`. Git and Go packs are US-2, evidence storage is US-3, workflows and budget preflight are US-4, MCP and TUI adapters are US-5.

### Exception to the plan's order

The plan asks for ecosystem US-2 (Moons execution safety and durable task lifecycle) first. It hasn't landed in this repository. The owner approved starting US-1 anyway on 2026-12-19, because US-1 changes no merge, task state or recovery code. Two things follow: the threat model and permission matrix of ecosystem US-2 must cover `internal/ops` when they are written, and US-4 still waits for that story. Mission Control (plan PR #4) is a draft, so nothing here depends on its contracts.

## Inventory

### Deterministic: code decides, no model needed

| Operation | Input → output | Policy owner | Notes |
| --- | --- | --- | --- |
| Check moon files | roots → moons, issues | `moonspec` | now `project.validate` |
| Run a declared script | moon, script → exit code, trimmed output | `scripts.Gate`, `role` | now `script.run` |
| Project and provider state | none → report | `cli/doctor.go` | asks provider CLIs for their login state; not an operation, to keep it provider-free |
| Read the plan, find ready streams | plan folder → streams | `plan`, `orchestrator` | read only |
| Changed files, branch, merge history | task ID → files | `worktree` | basis for US-2's Git pack |
| Usage report | state folders → rows | `usage` | provider counters, see below |
| Scan text for secrets and risky commands | text → findings | `watch` | `script.run` reuses it to cut known secret shapes |
| Task list, show, log, prune | task ID → state | `task` store | prune deletes folders of ended tasks |

### Model-required: judgment

Moon turns, group turns and summaries, context compaction, channel summaries, goal planning (`propose_plan`, `propose_moon`), writing the next step from a report, conflict and fix tasks. Budgets (`budget.Meter`) are checked before each call.

### Human-gated: code runs it, a person decides

| Action | Gate |
| --- | --- |
| New or changed script, MCP server or local endpoint | `scripts.Gate`, `scripts.MCPGate`, hashes in `UserApprovals` |
| Task merge, plan, delegation, proposed moon or watcher fix | `approve.Queue`, `goal.Planner` |
| Provider's own file and shell tools with `access: ask` | `permmcp` |
| Push, PR and host merge | `remote:` in the project's `moons.yaml`, after an approved merge |

`--auto-approve` answers task merges and worktree prompts for one run. It doesn't apply to `moons op`.

## Reuse map

| Need | Reused | Added |
| --- | --- | --- |
| Process limits, environment, output cap | `scripts.Runner` | `Canceled` and `NotStarted` in its result |
| Approvals, hash, symlink checks | `scripts.Gate`, `UserApprovals` | `RunNamed` (one script by exact name) and a typed `Refusal` |
| Who may run what | `role.Gate`, `store.Paused` | nothing |
| Secret shapes | `watch.Scan` | nothing |
| Project loading | `moonspec.Load` | nothing |

## Assumptions of the plan, checked

| Plan says | Found |
| --- | --- |
| Scripts run before a model call, with project cwd, a limited environment, a timeout and an output cap | True. `when` picks them by keyword, so one script's name can start another; `RunNamed` matches exactly. |
| Approval hashes are handled by the gate | True. The hash covers every file of the moon folder, `moon.yaml` included, but nothing outside it: a script that calls `go` or a project file isn't re-approved when those change. |
| Script results include exit, timeout and truncation | True, but refusals were only text and a cancel looked like a failure. Both are typed now. |
| `read_only` and the environment filter aren't a sandbox | True. A read-only script is the author's claim. `HOME` is passed, so a script can read the user's files. |
| Usage counters come from the provider; limits are soft | True. `In` includes cached input, `Cached` is its cached part. `Estimated` is stored but `moons usage` doesn't show it. Model calls within one CLI turn aren't counted. |
| Ecosystem US-2 is done first | Not yet, see the exception above. |

## Result states

| Status | Meaning | `moons op run` exits |
| --- | --- | --- |
| `success` | it ran and succeeded | 0 |
| `failed`, `timed_out`, `cancelled` | it ran and didn't succeed | 1 |
| `unknown` | it broke its contract: assume nothing | 1 |
| `denied` | a capability, the role, the gate or a person said no | 2 |
| `blocked` | the input, an approval, a pause or a missing program has to change first | 2 |
| `unsupported` | no such operation or version | 2 |

`blocked` also covers an invalid input (`invalid_input`); `error.code` has the exact reason. The plan's envelope also lists `task_id`, `snapshot`, `counts`, `diagnostics` and `artifacts`. They are left out rather than sent empty, until the stories that can fill them. [ADR 0002](0002-developer-packs.md) adds all but `artifacts`, and [ADR 0003](0003-saved-runs.md) adds that.

## Limits to know

- Capabilities are policy, not isolation. `--allow write` is the caller's statement; it isn't an approval and an agent can pass it. The role, the pause and the script approval hold regardless.
- An agent that controls a terminal could type the approval. Moons can't tell it from a person.
- A pause stops an operation from starting. It doesn't stop a script already running; the script's timeout (300 s at most) does.
- Scripts run in the project folder, not in a task's worktree, so a worker's script has to be `read_only`.
- A command missing inside a script is an ordinary failure (exit 127 from the shell). `missing_dependency` means the script itself couldn't start.
- Redaction knows the watcher's high-confidence key shapes only, and a secret split by the output cap can escape it.
- Saved runs ([ADR 0003](0003-saved-runs.md)) are removed after a while, so they are evidence for a review, not a lasting audit trail.

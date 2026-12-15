# AGENTS.md

Instructions for coding agents (and people) who edit this repository.

## What it is

`moons` is a terminal app (Go + Bubble Tea) that runs a team of AI agents, called moons. Each moon has its own context window, goals, skills, MCP tools and token-saving scripts, and moons talk through channels and groups. The plan (PRD, story map, tech spec, stories) lives outside the repo: see `.atlana/plan`.

## Map

- `cmd/moons/`: `main`; it only builds `cli.App` with the real environment and picks the language.
- `internal/cli/`: the commands (standard library `flag`, no framework).
- `internal/i18n/`: message translation. English is the source text and the catalog key; `pt_br_*.go` holds the Brazilian Portuguese catalog.
- `internal/config/`: the global settings file (never secrets).
- `internal/moonspec/`: loads and validates `moon.yaml` and `moons.yaml` (schemas in `schema/`, embedded); project roots override global ones by name. `skill.go` is a small port of Atlana's SKILL.md checks: keep them in step. `team.go` (US-53) loads a team spec (`team.schema.json`, example `examples/team.yaml`) for `moons init`.
- `internal/cli/init.go` and `doctor.go` (US-53): `moons init --team` stages and checks a whole team in a temp folder under the project, then moves it into `./.moons` (all or nothing), runs `git init` when needed, writes `.atlana/plan` and ignores `.moons/state/`; `moons doctor` reports tools, providers (never account details) and the project state. They are made for agents: no prompts, `--json`.
- `packs/moons-setup/`: the `moons-setup` skill as an atlana pack (US-53), for any AI agent: `moons doctor` → propose a team → `moons init` → hand off to `moons`. Its `references/team.yaml` must match `examples/team.yaml` (tested); `scripts/check-setup-skill.sh` runs its commands in CI and the release attaches the pack.
- `examples/`: example moons; they must pass `moons validate examples`.
- `internal/role/`: what a moon may do by its `role` (US-25): only scripts and MCP tools marked `read_only`, once the file sets a role. A worker with a worktree is free of that limit. Custom roles (US-34) from `moons.yaml` `roles:` (`moonspec.CustomRole`, resolved by `Load` into `Moon.Custom`) narrow that to the listed tools and scripts and never widen their base; `EffectiveRole` is the base, `RoleName` the custom name.
- `internal/worktree/`: `moons roles`: one git worktree per worker (US-26), in `.moons/state/worktrees`. Records in the project aren't trusted; git must know the worktree.
- `internal/task/`: delegated tasks (US-38): `task.json` and its state machine, and the supervisor that runs each task's moon in its own worktree (`worktree.AddTask`, branch `moons/task-<id>`) and commits each turn after the secret check; reports, cancel, discard and restore after a restart (US-39). A task's chat and its template copy (`moon.json`) live in `.moons/state/tasks/<id>/` (a flat `store.Store`). Approve merges a reported task `--no-ff` into the checked-out branch (`worktree.MergeTask`); reject sends it back (US-40). `task/conflict.go` (US-50): a report notes other open tasks on the same files (`worktree.ChangedFiles`); a conflict prompt adds the task merge that last changed each file (`LastTaskMerges`), untrusted; `Resolve` starts a task whose worktree has the merge in progress (`StartMerge`), and approving it approves the original (`resolved_by`). A resolver is never auto-approved. `task/fix.go` (US-36): a watcher alert on a task starts a fix task when `moons.yaml` `watch.<rule>.fix` names a worker (`Config.Fix`, from `cli/tasks.go`); parent kind `fix`, `fix_alert` on the fix and `fixed_by` on the alerted task, one per alert, at most `fix.max` per task, never after `secret_leak` or a pause, and never auto-approved. Tasks cross `serve`/`attach` (protocol v3; v4 adds plans; v5 delegations; v6 proposed moons; v7 distribute; v8 goal budgets and `/resolve`; v9 remote workers; v10 `/remote`). `moons.yaml` `tasks.max_running` caps the tasks working at once (US-49): `Template.MaxRunning`, refused with `too_many_tasks`. `cli/taskscmd.go` and `cli/tasksact.go` are `moons tasks` (US-48): list, show, log and prune read the store; the actions go through a running `moons serve` with the existing v3 requests.
- `internal/remote/` and `internal/taskrun/`: remote workers (US-33). `remote` is the task-run protocol (v9: one task spec in, the task's events out, JSON lines), kept below `task` so both sides can use it. `taskrun` is `moons task-run` on a worker host (`cli/taskrun.go`): it clones the repo into a temp folder, runs the task with `Supervisor.StartAs`, and pushes only `moons/task-<id>` after each commit; it loads the moon from the clone or the host's global moons, refuses API-key moons, and approves nothing (no one is there to ask). The local side is `task/remote.go`: `Supervisor.StartOn` (from `/delegate --on`, `moonspec.Settings.Workers`) makes a task with `host` and no worktree, dials `cli/ssh.go` (`ssh -T -o BatchMode=yes -- <host> moons task-run`) and drives a `remoteMoon` in place of the local moon; approve fetches the branch (`worktree.FetchTask`), checks the tip and secrets, then merges as usual; a lost connection fails the task and `Resume` retries from `pushed`. Session protocol v9 carries `on` and `host`.
- `internal/remotepr/`: approved work as a PR (US-35), only with `remote:` in the project's `moons.yaml` (`moonspec.Remote`; a global one is refused). After a merge (`task.Task.Merge`/`Into`) `cli/remote.go` publishes it: a task, a done goal (its steps open none) or the task a resolver resolves. It pushes only `moons/pr-<id>`, opens the PR with `gh`, and with `merge: on_green` polls `gh pr view` and merges with `--match-head-commit` once every check is green and no person's review is pending. Each step is an `approve.Queue.Note` (`push`, `pr`, `pr_merge`, `pr_stop`, by auto). `/remote [on|off]` (protocol v10) turns it off for the run. Only `git` and `gh` run; gh's credentials are never read.
- `internal/orchmcp/`: the orchestrator's MCP tools (US-42), like `permmcp`: `moons orchestrator-mcp --socket` forwards each call to the app over a private socket. Only the orchestrator's turns get it (`moon.Config.Tools`); its tools are pre-allowed. `moonspec` keeps orchestrators on a provider that passes tools (`provider.PassesTools`); a project may have several (US-52), and `moons.yaml` `orchestrator.default` names the one a `/goal` without `--to` goes to.
- `internal/goal/`: goals (US-42): `goal.json` in `.moons/state/goals/<id>/`, and the `Planner` that answers `list_templates` and `propose_plan`; only an approved (or edited) plan is stored. `/goal` and the plan approval live in `internal/tui/goals.go`. `run.go` (US-43): `delegate` and `task_status`; a step's task has the goal as its parent (`cli/goals.go` starts it and feeds its updates to `Planner.OnTask`), the orchestrator gets an untrusted turn when it is over, two rejections or failures stop the goal (`/resume g_…`), and the goal is done when every step is merged. A goal's token budget (US-49: `/goal --budget`, `tasks.goal_budget`) sums its tasks' tokens in `goal.json` `spent`; reaching it stops the goal with `stop_reason: budget`, and `/resume g_… --budget` raises it. `moon.go` (US-44): `propose_moon`; the TUI answers it through the `/new` wizard (`Wizard.Prefill`), an attached one by writing it as proposed (`appGoals.writeMoon`). `watch.go` (US-45): `add_watcher` (no approval) and `OnAlert`: a task's alerts carry `task_id` and reach its goal's orchestrator as an untrusted turn (`task.Config.OnAlert`; `AlertsDir` finds the watcher as each task starts). Several orchestrators (US-52): `cli/goals.go` `appGoals` holds one `orchGoals` (planner, socket, turns) per orchestrator and routes each task update, alert and `/resume` by the goal's `orchestrator`; `Orchestrator(to, open)` picks `--to`, the open chat's, the default or the only one, else returns the names to choose from (protocol v11). `subgoal.go`: a step whose template is another orchestrator is a sub-goal (`goal.json` `parent`, `children`, a step's `goal_id`); `Planner.Tree` (`cli/goals.go` `tree`) reaches the other planners, and its calls run only after the caller let go of its goal lock. A sub-goal's tokens count in every ancestor's `spent`, a stopped goal stops its sub-goals (`stop_reason: parent`), a chain is at most `MaxDepth` (3) and never repeats an orchestrator; only the top goal opens a PR (`cli/remote.go`).
- `internal/approve/`: the one approval queue (US-40): pending in memory, rebuilt from reported tasks at start; each answer logged to `.moons/state/approvals.jsonl` with `by` user or auto. `--auto-approve` (US-41) is its auto switch, a run flag only: tasks merge at once (`Supervisor.AutoApprove`) and moons in a worktree get ask prompts allowed (`moon.Config.AutoAllow`).
- `internal/plan/`: reads an Atlana plan folder (layout v2), never writes to it (US-27). A dependency it can't read blocks the stream.
- `internal/orchestrator/`: gives ready streams to free workers (US-27); with `Engine.Start` set (US-47) each starts as a task whose parent is the stream (`StreamParent`, kind `plan`), and an approved task finishes it (`Engine.Finished`, from `cli/distribute.go`). `/distribute` and the `distribute` session request (protocol v7) run it in the app. `roles integrate` and `moons/integrate` were removed in v0.4.0 (US-51): task approval is the one merge flow; `worktree.Finish` still accepts a stream an older version merged on `moons/integrate`. Only finished streams are stored (`roles/queue.json`); the rest is worked out from the plan and the worktrees.
- `internal/watch/`: the watcher's rules and alerts (US-28), used by `internal/moon/watch.go` on live turns. An alert never quotes the text it found. Only a known secret shape pauses a moon (`pause.json`).
- `internal/store/`: what the app writes per moon (`log.jsonl`, `state.json`), 0600/0700.
- `internal/moon/`: the moon actor (context window, compaction, turns).
- `internal/bus/`: channels (membership, `channels/<name>.jsonl`, rolling summaries fed to members as untrusted content).
- `internal/group`: groups (US-8): round-robin turns between moons, `group.json` + `transcript.jsonl`, close on RESOLVED, limits or the user; open groups come back paused after a restart.
- `internal/tui/`: the Bubble Tea app (charm.land v2 libraries).
- `internal/provider/`: the `Driver` contract; one subpackage per driver (`claudecli/`, …).
- `site/`: only redirect pages from the old GitHub Pages address to <https://atlana-website.vercel.app/moons>. The website lives in [atlana-website](https://github.com/atlana-ai-hq/atlana-website). Logo sources are in `assets/brand/`.

## Commands

```bash
gofmt -l .            # must print nothing
go vet ./...
go test -race ./...
go run ./cmd/moons validate examples
go test ./internal/cli -update   # rewrite CLI golden files after an intended output change
go test ./internal/tui -update   # rewrite TUI golden frames
go test -tags live -run TestLive -v ./internal/tui   # live smoke test with your real `claude` (spends a little usage)
go test -tags live -run TestLiveAccess -v ./internal/provider/claudecli ./internal/provider/codexcli   # access levels with your real `claude` and `codex` (spends a little usage)
go test -tags live -run TestLiveTasks -v ./internal/task   # two delegated tasks in parallel with your real `claude` (spends a little usage)
scripts/check-setup-skill.sh   # the moons-setup skill's commands against an empty folder (no login needed)
go test -tags live -run TestLiveSetup -v ./internal/cli   # empty folder → moons init → a /goal reaches the orchestrator, with your real `claude` (spends a little usage)
```

## Rules

- Subscriptions go **only** through the provider's official CLI. Never read, copy or refresh a CLI's credentials, and never print account details (email, org).
- API keys live only in the OS keychain: never in files, argv or logs.
- Everything that comes from the system goes through `cli.Env` (config dir, `LookPath`, command runner). Tests must not touch the real HOME: use `t.TempDir()` and fake runners.
- Code, comments, tests and docs are in English. User-facing messages go through `internal/i18n` with a pt-BR entry (`TestCatalogCoversCode` checks it).
- Changed the moon format? Update the schema, the loader, the tests and the tech spec's data model together.
- New dependencies only with a reason in the PR. Each one needs a reason in its PR.
- Commit messages follow Conventional Commits.
- The repo is private until the maintainers decide otherwise.

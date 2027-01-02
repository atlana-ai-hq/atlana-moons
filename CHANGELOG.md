# Changelog

What changed in each moons release. The release workflow publishes the section of a version as its GitHub release notes, so add the next version's section before you push its tag.

## [Unreleased]

### Added

- **`moons workspace validate` and `moons workspace doctor`** check several repositories that you list in a `moons-workspace.yaml` above them: which can be used, and each one's branch, changed files, moons and plan. They only read. See [Workspace](https://github.com/atlana-ai-hq/atlana-moons/blob/main/docs/workspace.md).
- **`moons workspace serve`** runs the moons of every listed repository, each project in its own process. **`moons workspace delegate <project>/<moon>`** and **`moons workspace tasks`** (`show`, `approve`, `reject`, `cancel`, `discard`, `resume`) work on them by `project/name`. Approving needs the commit that `show` printed, and is refused if the task, the branch or the repository changed since.
- **`moons workspace goal`** follows a goal whose steps you write in a file, each for a moon of one repository. A step starts by itself once the steps it needs are merged and, if you say so, in a release tag. You still approve every merge. A step can also be for a project's orchestrator, which plans it with you.
- **`moons workspace open`** is one screen for every project: what waits for you, the projects and the goals that run. Enter opens the right project at that question, and Esc brings you back. The list itself answers nothing.

### Changed

- The app, `moons serve` and `moons roles assign`, `release` and `done` share a lock on the repository, an empty file in `~/.local/state/atlana-moons/locks/`. Sessions still run side by side. It keeps a workspace and an ordinary session from writing in the same repository: while a workspace has a project, open it with `moons attach`.

## [0.13.1] - 2027-01-01

A team works on independent parts at the same time. Nothing to change in your files, and v0.12 terminals and servers work with this version.

### Know before you use it

- **A goal can now have several tasks running at once.** More tokens may be used at the same time, and approvals can arrive together. For one step at a time, as before, say so in the goal or set `tasks.max_running: 1`.
- **It isn't faster or cheaper on small work.** In [12 runs](https://github.com/atlana-ai-hq/atlana-moons/blob/main/benchmarks/README.md#steps-at-the-same-time-us-59) on a small change with two parts, there was no clear difference from the team before, and one moon cost less and asked fewer questions. We haven't measured larger work.

### Changed

- **An orchestrator can have independent steps done at the same time.** It was told to hand out one step and wait for its report. Now it also hands out the steps that don't need each other's result; the others still wait. You approve each step and each merge as before. For one step at a time, say so in the goal or set `tasks.max_running: 1`.
- After a step, the orchestrator is told which steps still run, and isn't asked for a next step when none is left.
- An orchestrator knows that moons commits each task and merges it when you approve, so it no longer promises that work stays uncommitted. In those runs it still said so only after the first step had started.

### Fixed

- `moons add` says `station validate`, the current name of the command, when Atlana Station isn't installed or refuses a pack. It said `atlana validate`.
- When GitHub's request limit is reached, `moons add` and `moons search` say so, when to try again, and that `GITHUB_TOKEN` raises it. They said only `403 Forbidden`.
- The `moons-setup` pack has a licence and is marked as public.
- The release build runs the same checks as a pull request, and the benchmarks' own tests run apart from the tests with a time limit. v0.13.0 has no release files because of that; its program is the same as this one.

## [0.13.0] - 2027-01-01

Tagged, but never published: its release build stopped at a speed test that other tests had slowed down. Use v0.13.1, which has the same program.

## [0.12.1] - 2026-12-31

`moons doctor` finds Atlana Station again. Nothing to change in your files, and v0.12.0 terminals and servers work with this version.

### Fixed

- `moons doctor` finds Atlana Station under its current name, `station`. It looked for `atlana`, so it said a Station installed with `go install` was missing. The JSON has a new `tools.station`; `tools.atlana` stays, with the same value.
- `moons --version` and `moons doctor --json` say the real version when moons was installed with `go install`. They said `dev`.

## [0.12.0] - 2026-12-29

See the whole team on one screen, and approve only what you have read.

### Check before you update

- **Attached terminals need the same version.** The session protocol is now v13 (the mission overview): `moons attach` from an older moons is refused with a message saying which side to upgrade. Remote workers are not affected.
- **Nothing to change in your files.** The one new setting is optional and in a file of your own (`screen.yaml`), and the classic view is still the default. To go back to v0.11.0, install it again on both ends: see [the guide](docs/mission-control.md#go-back).

### Safety

- Typing can't approve anything any more. A permission or script question used to take the next `y`, `a`, `n` or `d` you typed, even in the middle of a message, and a script question took it from any chat. Now the question shows over its moon's chat, your typing goes on in the prompt, and only Tab, then `y` or `n`, answers it. Each question needs its own Tab. Esc goes back to the prompt without answering.
- `/approve <task>` and `/reject <task> <text>` answer the task you name. Before, they answered the oldest one waiting and kept the ID as a note. A task that isn't waiting is refused.
- `/approve` merges only the commit your terminal showed. If the task has reported another one since, nothing is merged and moons asks you to read the new report. `moons tasks approve` takes the commit the task offers when you run it.
- `/reject` answers only the report your terminal showed, in the same way. If the task has reported again since, it isn't sent back and moons asks you to read the new report. What you typed stays in the prompt's history (↑).
- `/approve` no longer deletes work that wasn't committed. It removes the task's folder, so it is refused while that folder has uncommitted changes, or a commit the task's branch doesn't have, and says which.
- Commits an agent makes itself with `git commit` now go through the secret check too. A known key in one of them pauses the task, even when a later commit removed it, because the history would still be merged. `/approve` checks every commit again, for local and remote tasks, so tasks that reported before this version are covered.

### New

- **Mission Control, a preview.** Open it with `moons --ui mission` or `moons attach --ui mission`, or switch with `/ui`. See [the guide](docs/mission-control.md), also [in Portuguese](docs/mission-control.pt-BR.md).
  - **Mission:** what waits for you, each goal's approved and current steps, the open tasks with what their workers do or how long they have been quiet, workflow runs, the budget and the newest alerts.
  - **Decisions:** a panel says who asks and what each answer would do. For a task's merge it also shows the report, what blocks it, likely conflicts and each file's patch. Only its buttons answer, and it opens on Back. If the task or the branch changed since you looked, nothing is merged.
  - **Fleet:** every moon with the goals and tasks it answers for, with a filter.
  - **Activity:** each tool call with its input, output and how long it took, since moons started. In memory only.
  - **Full report:** a task's whole last reply, not only the 8 KiB the chats get.
  - **Git:** the project's or a task's branch, changes, patches and commits. It only reads.
  - **Evidence and safety:** saved runs, alerts, what each moon may do and tokens per moon.
  - Known secrets are cut out of all of these. It calls no model.
  - How it works: [ADR 0009](docs/adr/0009-mission-control-shell.md), [0010](docs/adr/0010-mission-overview-protocol.md), [0011](docs/adr/0011-decision-panel.md) and [0012](docs/adr/0012-engineering-views.md).
- **What waits for you stands out.** It is highlighted, with the words "waiting for you", in Mission Control's counter, sidebar and lists and in the chats' sidebar of both views, and pulses for up to 5 seconds when it comes in. Choose `pulse`, `highlight` or `neutral` in [your own `screen.yaml`](docs/mission-control.md#choose-how-strongly-it-shows). Before, a small `!` was easy to miss.
- When a chat waits for your answer, a highlighted card above the prompt says so, also in the classic view. Before, a finished task's chat showed only a ✓ and "reported", and a permission question was three plain lines. Something that comes in while you are elsewhere shows as a small notice for 8 seconds. Neither takes a key.
- **Task IDs fill themselves in.** Type `/approve` and a space, and the tasks that wait are listed with what they were asked; ↑ and ↓ choose, Tab or Enter writes the ID, and another Enter runs the command. `/reject`, `/resolve`, `/cancel`, `/discard` and `/resume` do the same with the tasks they can take.

### Fixed

- A terminal that attaches while a moon is replying shows what it was asked, its tool calls and the reply so far, and goes on live. Before, that chat stayed empty until the turn ended, as if the moon had stopped.
- An attached terminal says that a moon works again as soon as you answer its permission question. Before, it said "needs an answer" until the moon's turn ended.
- The notice that your answer is needed comes back for what still waits, when you answer something else and once a minute. Before, it showed only the newest decision, once, and nothing pointed at the older one.
- A task's review in Mission, and its notice, say which files the task changed and what it was asked. Before, two reviews from the same moon differed only by the task's ID. For a task on a remote worker, only the request shows.
- After you answer a permission question, Mission says which tool runs and counts the quiet time from your answer. Before, it said "working, no output yet", and a late answer showed at once as minutes without events.
- A permission question shows a command as it was written. Before, `&&` and `2>&1` showed as `\u0026\u0026` and `2\u003e\u00261` for moons on the Claude CLI.
- `moons usage` and `/usage` count the tokens of a moon's tasks. Before, a worker that only did tasks wasn't listed. Tasks on a remote worker and tasks whose folders were removed still aren't counted.
- In Mission Control, a workflow gate you answered leaves the list at once. Before, it could stay for about two seconds.
- A task whose agent commits its own work no longer reports "no files changed": the report names the last commit and the files.
- A goal no longer finishes while a new step waits for your answer. Before, approving its last step closed it, and approving the new step then failed with `goal_done`. Now the new step starts, or the goal closes if you reject it. Opening a second moons on the project doesn't close it either.
- An attached terminal no longer misses a permission question that a new task asks at once. Before, the question could reach the terminal before the task did and was dropped, so the task waited and nothing said why.
- When you approve a goal's step that changed nothing, such as a report, the orchestrator is told that nothing was merged. Before, it was told the step was "approved and merged".
- A task's report over 8 KiB keeps its start and its end, and says how much was left out between them. Before, the end was dropped without a word, so a question or decision there never reached the chat that delegated the task, or the orchestrator. The task's own chat still has the whole reply (for a task on another host, until you quit moons).
- On a remote worker, commits the agent makes itself are pushed. Before, they stayed on the worker, and approving the task merged nothing. Cancelling a remote task no longer pushes commits that weren't checked.
- `moons attach` says when the connection was lost, and exits with an error. Before, it said "detached; the server keeps running" and exited with success, even when the server had died.
- When the versions differ, `moons attach` names the right side to upgrade. Before, the server's message was shown as it was, so a newer terminal on an older server was told to upgrade itself.
- A remote worker removes its copy of the repository when the connection is lost or moons quits, and ends its `task-run` once you approve the task. Before, the copy stayed in `~/.local/state/atlana-moons/run/` and the process ran until moons quit. Copies left by an older version aren't removed: with no task at work there, delete the `moons-task-*` folders in it.
- `/approve` closes a task that committed nothing even when your checkout has uncommitted changes or a detached HEAD. Before, it was refused although there was nothing to merge. With an older commit checked out, it merged the commits the task had started from; now it merges nothing.
- A workflow gate that you rejected and whose run you resumed asks as a new question, and says so in the chat. Before, it kept its old request ID and wasn't announced again.
- Long chats stay quick. Before, every key and every piece of a streamed reply drew the whole chat again: with 2,000 events in it, 0.19 seconds each time. Now each message is drawn once, which takes about 0.03 seconds there.
- A script question goes away when its turn is cancelled or another attached terminal answers it.
- A permission question goes away when another attached terminal answers it, or when the call that asked is over. Before, it stayed until the turn ended, and answering it did nothing while the chat said "allowed" or "denied". The note about the other terminal's answer now shows in the chat of the moon that asked.

### Known limits

- Mission Control is a preview. It opens only when you ask for it.
- `moons attach` doesn't reconnect: when the connection ends it exits, and a message you hadn't sent is lost. The server and its tasks go on. A network that comes back within seconds doesn't end it.
- After you attach, the chats of turns that had already ended start empty. A task's last reply is in its full report.
- Approving a goal's last task in a second moons on the same project may close a goal that waits in the first.
- Quitting moons turns a remote task that waits for your review into a failed one; finishing it costs another turn.
- Mission Control doesn't check whether a provider answers, and has no search and no view of GitHub. A tool call shows as failed without its exit code.
- moons running on Windows itself, and a remote worker with a real provider, weren't tried for this version. `moons attach` was, from a Mac to Ubuntu on WSL 2.
- No token saving is claimed. In [three runs per version](benchmarks/README.md#v0110-against-v0120-three-rounds-2026-12-25), an early build of this one used more tokens than v0.11.0, though moons sent the model the same thing in both. Three runs can't say why.

## [0.11.0] - 2026-12-22

Run known work without a model, and put a budget on every model call.

### Check before you update

- **Attached terminals need the same version.** The session protocol is now v12 (workflows and budgets): `moons attach` from an older moons is refused with a message saying which side to upgrade.
- **One thing is on by default: the rate-limit stop.** After 2 rate-limited calls in a row, moons makes no call until you type `/budget project resume`. Change the count with `moons.yaml` `budget.rate_limit_trips`. Every call is also counted in `.moons/state/budget.json`. The caps, the Go pack, workflows and `tasks.context: manifest` stay off until you turn them on.
- Your moon files and `moons.yaml` keep working, and `moon.yaml` didn't change. To go back to v0.10.0, remove the new `moons.yaml` keys first: see [docs/deterministic-first.md](docs/deterministic-first.md#going-back).

### Safety

- Every model call now goes through the project's budget first, in chats, tasks, groups, channel summaries and backup models.
  - `moons.yaml` `budget: {max_tokens, max_calls}` caps the project's calls together until you raise or reset them.
  - `tasks.task_budget` caps one task.
  - A task's calls stop once its goal's budget is used.
  - When a cap is reached, the next call is refused before it reaches the provider. A call already running finishes and counts, so these are not hard limits.
  - After 2 rate-limited calls in a row (`budget.rate_limit_trips`), no call is made until you type `/budget project resume`.
  - A call with no usage reported counts an estimate, labelled as one.
  - `/budget project` and `moons budget` show the budget and change it; `moons budget` changes it only after you type yes on a terminal.
  - See [ADR 0006](docs/adr/0006-workflows-and-budgets.md).

- `/approve` merges exactly the commit a task reported. A commit added to the task's branch after its report, outside its turns, is refused with `branch_moved` and the approval waits.
- Merges into the project run one at a time, and a merge that fails never aborts another one in progress.
- When moons stops between merging a task and recording it, the next start finds the merge in Git and keeps the task waiting with a note; `/approve` records it and nothing merges twice. `--auto-approve` leaves this to you.
- A `moons/pr-<id>` pushed before a stop is picked up: its PR is found or opened, never opened twice.
- The goal budget is documented as a soft limit, with how far it can go over.
- See [docs/threat-model.md](docs/threat-model.md) for each boundary, who enforces it, its tests and the provider capability matrix, and [ADR 0005](docs/adr/0005-merge-recovery.md).

### New

- When you deny a moon's tool call, the moon is now told that it didn't run, not to make it again, and to go on with the tools it's allowed if it can, or else say what it needs. Before, it was only told "denied", and a moon sometimes stopped a task it could still finish, such as an edit it could make with its edit tool. Nothing it isn't allowed runs either way.
- [docs/deterministic-first.md](docs/deterministic-first.md): run checks without a model, start the Go pack, turn the new settings on one at a time, go back to v0.10.0, and the checklist before moons is used on real work again.
- [docs/operations.md](docs/operations.md) lists every operation, its input and its limits. It is generated from the operations themselves, so it can't drift.
- `moons.yaml` `tasks.context: manifest` makes a task's follow-up turns shorter: after `/reject`, a conflict or your message, the task's moon gets every message it was sent and its last reply, but not its other earlier replies; the task's `context.manifest` stands in for them, marked as data. It is off by default (`history`). When the manifest can't be built, the turn sends the whole history and the task's chat says so. No saving is claimed yet: the first follow-up is bigger, and whether later ones save tokens will be measured. See [ADR 0007](docs/adr/0007-manifest-fed-task-turns.md).
- Run known operations without a model. `moons op list` shows them and `moons op run <id> --input '<json>' [--json]` runs one: `project.validate` checks the moon files, and `script.run` runs one script a moon declares, with the same role, pause and approvals as in a turn. A script that isn't `read_only` needs `--allow write`, and a new or changed one asks on the terminal, or stays `blocked` when there is none. A refused operation exits 2 and never ran. `moon.yaml` doesn't change. See [ADR 0001](docs/adr/0001-deterministic-operations.md).
- Inspect Git and the plan without a model. `git.summary` shows the branch and changed files of the project or of a task (`{"task":"t_…"}`), and flags a task whose branch isn't at the commit moons recorded. `git.diff` lists the changed files and pages through one file's patch. `project.inventory` and `plan.context` cover the project's files and the plan's streams. They only read, and nothing a repository configures runs.
- Check Go code without a model. `go.test` returns counts, the failed tests with file and line, and the input that runs only those again; `go.build` and `go.vet` return the compiler's and vet's findings. Skipped, missing or unfinished tests never count as a pass. The three are off until you run `moons op enable go` in a terminal, once per project, and `go.test` also needs `--allow test,network` because moons can't keep a test off the network. `--log <file>` saves the raw output. See [ADR 0002](docs/adr/0002-developer-packs.md).
- Keep the evidence. `moons op run` now saves each result and its raw output in `.moons/state/runs/`, with known secret shapes removed, for up to 14 days; Git ignores the folder. `run.read` pages through a saved run. `report.bundle` sums several up: `{"runs":"op_… op_…","require":"go.test go.vet","task":"t_…"}` lists what failed first, and a run that is missing, cut, edited or older than the last change makes the report incomplete, never a success. See [ADR 0003](docs/adr/0003-saved-runs.md).
- Ask again for less. `moons op run git.summary|git.diff --reuse` takes the saved answer when the commit, the files, the branch, the task's record and Git's settings are all as they were, and says which run it came from; uncommitted files always run again, and `report.bundle` never counts a reused answer. `context.manifest` (`{"task":"t_…"}`) lists a task's goal, limits, current saved runs and what is missing, from moons' records alone; with `"since":"op_…"` it says only what changed since an earlier manifest. See [ADR 0004](docs/adr/0004-reuse-and-context.md).

- Run steps in order without a model. A workflow in `.moons/workflows/<name>.yaml` chains operations, tasks and questions for you ("gates"), in at most 20 steps with no cycles.
  - `/workflow run <name>` starts one. `/workflow status`, `cancel` and `resume` follow it, and `/workflow approve|reject <run> <step>` answers a gate. `moons workflow` lists and validates them, and sends the rest through `moons serve`.
  - A task step is done when you approve its merge.
  - A gate is asked only on evidence that is still current, waits for you even with `--auto-approve`, and is asked again after a restart.
  - After a stop, an operation that may have changed something waits for `/workflow resume` and doesn't run again on its own.
  - See [ADR 0006](docs/adr/0006-workflows-and-budgets.md).

### Fixed

- A message sent to a moon as soon as its turn ends now starts the next turn. Before, it could arrive in the moment between the moon reporting the end and leaving its busy state, and was refused with "the moon is busy with another turn".
- `tasks.context: manifest`, from a code review:
  - The moon's last reply goes back as its own turn, never inside a user message, so text it quoted from a file can't come back with a person's weight.
  - The whole history still compacts when it is over the limit, so falling back to it never sends more than the moon's window.
  - The manifest built for a turn isn't saved, so it can't push out the saved runs that `report.bundle` and workflow gates need.
- Quitting no longer starts an orchestrator's turn. Before, a turn moons had queued for an orchestrator, such as a goal being done, could start after the app had stopped its moons, and write to the moon's files while moons was closing.

## [0.10.0] - 2026-12-15

Let your AI agent set up moons for you.

### New

- Let an AI agent set up moons (US-53). `moons init --team <file>` writes a whole team from one spec ([examples/team.yaml](examples/team.yaml), `internal/moonspec/schema/team.schema.json`): it checks every moon the way `moons validate` does and writes all the files or none, refuses an existing moon without `--force` (`moon_exists`) and a provider this machine can't use (`provider_unavailable`), starts git when needed, links a plan folder in `.atlana/plan`, and adds `.moons/state/` to `.gitignore`; `--dry-run` and `--json` are for agents. `moons doctor [--json]` reports the moons version, git and atlana, each provider's state, and the project's state (`no_git`, `no_moons`, `invalid`, `ready`), without account details. The `moons-setup` skill (`packs/moons-setup`, also a release asset) lets Claude Code, Codex and other agents use both: it checks the ecosystem, proposes a team when there is work to build, writes it once you agree, and tells you to open `moons`. See "Start from your AI agent" in the getting-started guide.

## [0.9.0] - 2026-12-14

Run more than one orchestrator, and let them hand sub-goals to each other.

### Check before you update

- **Attached terminals need the same version.** The session protocol is now v11 (several orchestrators): `moons attach` from an older moons is refused with a message saying which side to upgrade.

### New

- More than one orchestrator, and sub-goals (US-52). A project may have several `role: orchestrator` moons; `orchestrator_exists` is gone. Each runs its own goals, and a goal's tasks, reports and alerts reach only its own orchestrator. `/goal --to <name> <text>` picks the orchestrator; without it, the open chat's orchestrator, `orchestrator.default` in `moons.yaml`, or the only one gets the goal, and otherwise the app asks you to pick. An orchestrator can give a plan step to another orchestrator (`list_templates` shows `kind: orchestrator`): that one plans it as a sub-goal, which you approve like any plan, and the parent's step is done when the sub-goal is. A sub-goal's tokens count toward every parent's budget, a stopped goal stops its sub-goals, a chain goes at most 3 goals deep and never back to an orchestrator in it (`goal_too_deep`, `orchestrator_cycle`), and only the goal at the top opens a PR. An orchestrator still can't create one. See "Several orchestrators" in the getting-started guide.

## [0.8.0] - 2026-12-14

Open a PR for approved work, and merge it on green.

### Check before you update

- **Attached terminals need the same version.** The session protocol is now v10 (`/remote`): `moons attach` from an older moons is refused with a message saying which side to upgrade.

### New

- Open a PR for approved work, and merge it on green if you allow it (US-35). With `remote: {pr: true}` in the project's `moons.yaml`, moons pushes each approved task's merge as `moons/pr-<id>` and opens a PR with `gh` into the upstream of your branch (or `remote.base`); a goal opens one PR when all its steps are merged. It never pushes the base branch and never forces. With `merge: on_green`, moons merges the PR on GitHub (`--match-head-commit`) once every check passed, no review requested from a person is pending and none asked for changes; a red check, a change request, a moved branch, `wait` (default 2h), quitting or `/remote off` stops it and leaves the PR open. Only the project's `moons.yaml` can turn this on, never a flag or `--auto-approve`. moons runs only `git` and `gh` and never reads gh's credentials. Each push, PR and merge is logged in `approvals.jsonl` with `"by":"auto"`. See "Open a PR for approved work" in the getting-started guide.

## [0.7.0] - 2026-12-14

Run a delegated task on another machine.

### Check before you update

- **Attached terminals need the same version.** The session protocol is now v9: `moons attach` from an older moons is refused with a message saying which side to upgrade. A worker host needs the same moons version too.

### New

- Run a delegated task on another machine (US-33). List workers in `moons.yaml` (`workers: [{host: build-box, repo: origin}]`) and use `/delegate @moon --on build-box`. moons runs `ssh -T -o BatchMode=yes <host> moons task-run` with your own ssh. On the worker, `moons task-run` clones `repo`, runs the moon on the worker's own provider CLI login, and pushes only `moons/task-<id>` after each commit, never with force. Your commit must be pushed first (`base_not_pushed`). `/approve` fetches the branch, checks it is the commit the worker last pushed (`fetch_mismatch`), runs the secret check again and merges here. Nothing merges on the worker. API-key moons don't run remotely, and nothing asks for approval there, so shell commands are refused. A lost connection fails the task and keeps its branch; `/resume` starts it again from the last pushed commit. See "Run a task on another machine" in the getting-started guide.

## [0.6.0] - 2026-12-14

A watcher's alert can start a fix.

### New

- A watcher's alert can start a fix (US-36). In `moons.yaml`, `watch.<rule>.fix: {moon: <worker>, max: <n>}` makes an alert on a delegated task start a task of that worker in its own worktree, with the alert as untrusted information and the alerted task's branch to read. The fix waits for `/approve` like any task, counts toward `tasks.max_running`, and `--auto-approve` never merges it. One fix per alert, at most `max` (default 1) per task, and none for `secret_leak`, which still pauses the moon. `moons validate` refuses a fix on `secret_leak` and a fixing moon that isn't a worker with `access: ask` or `write`. See "Let an alert start a fix" in the getting-started guide.

## [0.5.0] - 2026-12-14

Custom role types.

### Check before you update

- **Shared moons with a custom role need atlana 0.1.28 or newer.** Older atlana refuses a `moon.yaml` whose `role` isn't worker, orchestrator or watcher.

### New

- Custom role types (US-34). Define roles such as a reviewer under `roles:` in `moons.yaml`, on a `worker` or `watcher` base, with the MCP tools (`<server>/<tool>`) and scripts they may use, an optional `read_only`, and a `purpose` added to the moon's prompt. A moon with `role: reviewer` gets its base's limits, narrowed to that list on every turn, also in a worker's worktree. A role can never do more than its base: `moons validate` refuses an orchestrator base, an unknown role name, and a list with a tool or script the moon doesn't mark `read_only` when the role may only read (`role_widens`). A project's role overrides a global one of the same name. See "Define your own roles" in the getting-started guide.

### Fixed

- A task whose merge conflicts is now told that the other side is approved work to keep, and that its report must say anything it drops. Before, it could drop the other task's change. A trial of v0.4.0 on a real project found this.

## [0.4.0] - 2026-12-13

Limits on delegated work, help with conflicts between parallel tasks, and one merge flow.

### Check before you update

- **Upgrade both ends of `moons attach` together.** The session protocol is now v8, and an older client or server is refused with the upgrade message.
- **`moons roles integrate` is gone.** Approve a stream's task instead: `/approve` in the app, or `moons tasks approve <id>`. Merge anything left on `moons/integrate` yourself.

### Removed

- `moons roles integrate` and the `moons/integrate` branch (US-51), deprecated in v0.3.0. Approve a stream's task instead: `/approve` in the app, or `moons tasks approve <id>`. `roles done` still finishes a stream an older version merged on `moons/integrate`, and new worker worktrees start from your branch alone.

### New

- Limits on delegated work (US-49). `tasks.max_running` in `moons.yaml` caps the tasks working at once; past it, `/delegate` and the orchestrator get `too_many_tasks` and `/distribute` starts up to the cap. A goal can have a token budget, from `/goal --budget 200k <text>` or `tasks.goal_budget`: when its tasks have used it, the goal stops, a running task finishes its turn, and `/resume <goal id> --budget 400k` gives it more.

- Help with conflicts between parallel tasks (US-50). A report says which other open task changes the same files, and which to approve first. A conflict prompt says what the task that last changed each file was for. After two conflicts, `/resolve [task] [@moon]` or `moons tasks resolve <id>` starts a task on both sides merged with the conflicts in place; approving it merges both. `--auto-approve` never merges a resolver.

### Fixed

- `moons roles status` and `moons roles distribute --dry-run` count a stream as done as soon as its task is approved. Before, they could show it as ready for a moment after the approval.

## [0.3.0] - 2026-12-13

One merge flow, Atlana plans on tasks, and tasks from the command line.

### Check before you update

- **Upgrade both ends of `moons attach` together.** The `serve`/`attach` protocol is now v7, and an older client or server is refused with the upgrade message.
- **`moons roles distribute` without `--dry-run` needs a running `moons serve`.** It now starts streams as tasks in the app instead of giving out worktrees. Without a serve, it prints the dry run and exits 1. In the app, type `/distribute`.
- **`moons roles integrate` prints a deprecation warning on stderr**, then works as before.

### New

- **Plans run on tasks** (US-47). `/distribute` in the app, or `moons roles distribute` through `moons serve`, starts each ready stream of an Atlana plan as a task of a free worker, with its part of the plan as the prompt. Approving the task finishes the stream; no `roles done`. Streams that become ready wait for the next `/distribute`. Workers that already have a worktree keep it.
- **`moons tasks`** (US-48) lists delegated tasks, with `--all` and `--json`. `show <id>` and `log <id>` print a task's prompt, report, commits and chat. `prune` removes ended tasks older than 30 days. With `moons serve` running, `approve`, `reject`, `cancel`, `discard` and `resume` answer a task from a shell.

### Fixed

- `moons attach` and `moons tasks` no longer fail with `unexpected "moon" from the server` when they connect to a busy server.

### Deprecated

- **`moons roles integrate` and the `moons/integrate` branch** (US-46). They still work, with a warning, and are removed in the next release. Approve a task instead: `/approve` in the app.

## [0.2.0] - 2026-12-13

### Delegation: tasks, approvals and an orchestrator for whole goals

**Choose what a moon may change (US-37).** `access: read`, `ask` or `write` in `moon.yaml`, also asked by `moons new`. A worker then uses Claude Code's or Codex's own file and shell tools, and asks you before changes it isn't allowed to make alone.

**Delegate a task (US-38, US-39).**
- `/delegate @moon <prompt>` starts a fresh instance of a moon in its own git worktree, on branch `moons/task-<id>`.
- Each turn is committed after a check for leaked secrets.
- Tasks show under their moon in the sidebar and report to the chat they came from.
- `/cancel` keeps the branch, and `/discard` deletes it.
- After a restart, tasks come back paused.

**Approve or reject (US-40, US-41).**
- One queue holds every approval, and each answer is logged in `.moons/state/approvals.jsonl`.
- `/approve` merges a finished task into your checked-out branch; `/reject <text>` sends it back with what to change.
- `moons --auto-approve` answers yes for that run only. It never forces a conflicting merge, and never lifts a watcher's pause.

**An orchestrator for whole goals (US-42 … US-45).** Make a moon with `role: orchestrator` on a claude or openai subscription, then type `/goal <text>`:
- It proposes a numbered plan: `/approve`, `/edit` or `/reject <text>`.
- It delegates one step at a time, each after your `/approve` (`/approve-rest` approves the goal's later steps). It writes each next step from the last report, which is marked as untrusted.
- A step rejected or failed twice stops the goal until `/resume <goal id>`.
- When no moon fits a step, it proposes one, which you create in the prefilled `/new` wizard.
- It can add a read-only watcher, and it hears that watcher's alerts on its tasks: the rule and severity, never the text found. Only you resume a paused task.

**Compatibility:** `moons serve` and `moons attach` now speak protocol v6, and an older client or server is refused with the upgrade message. Upgrade both ends together.

## [0.1.6] - 2026-12-12

### Shared moons say what role they have (US-32)

- `moons add` names a moon's role before installing it (`Install moon-kit (moon, role watcher) …?`), and warns when a moon sets no role, because nothing then limits what it can do.
- `moons add <moon> --role worker|orchestrator|watcher` sets the role on the copy you install. It changes only the `role:` line (or adds one after `provider:`), so comments and layout stay. Packs and `--to` don't take `--role`.
- `moons search` has a ROLE column.
- Catalogue entries may carry an optional `role` for moons (matches atlana v0.1.26).

**Compatibility:** moons v0.1.5 and older refuse a catalogue that uses `role`. Update to v0.1.6 before catalogues start using it.

## [0.1.5] - 2026-12-12

Roles in the app, and a role for every new moon.

**Check before you update**
- **The `moons new` wizard now asks for a role, and worker is the default.** Pressing Enter at every step makes a worker, which can only use read-only scripts and tools until it gets a worktree. Pick "no role" for the old behaviour. `moons new <name> --flags` without `--role` still writes no role.
- **`/resume` in a moon view now resumes the moon.** In a group view it still resumes the group.
- **The `moon-a-ui` example now sets `role: worker`.** If you copied it, the copy is unchanged.

**New**
- **Role badges:** the sidebar shows each moon's role, and a worker's stream when it has a worktree.
- **Pauses in the app:** a paused moon gets `⏸`, also when it was paused from another terminal, and the status bar says who paused it. `/pause [moon]` and `/resume [moon]` work from the app. After a watcher pause for a leaked key, `/resume` reminds you to replace the key and resumes on the second try.
- **`/alerts [moon]`** lists the watcher's latest 20 alerts.
- **`moons new <name> --role worker|orchestrator|watcher`**, and a role step in the wizard.

See [Getting started](https://github.com/atlana-ai-hq/atlana-moons/blob/v0.1.5/docs/getting-started.md).

## [0.1.4] - 2026-12-11

This release lets a team of moons work through an [Atlana](https://github.com/atlana-ai-hq/atlana-station) plan (layout version 2) with an orchestrator, workers and a watcher.

**Check before you update**
- **`moons roles status --json` is now an object** with `orchestrator`, `jobs`, `done`, `paused` and `alerts`. v0.1.3 printed an array, so scripts that read it need a change.
- **A `role: watcher` moon now does something:** if your project has one, moons checks the other moons and pauses one that leaks a known secret. A fake key in a test file can trigger it too.

**New**
- **Hand out streams:** `moons roles distribute` gives the plan's ready streams to free workers, in dependency order. Each worker's prompt gets its part of the plan, and nothing starts until you send a message. `moons roles done <moon>` frees a worker whose branch is merged.
- **Watcher:** fixed rules look for leaked secrets, dangerous commands, failing tests and heavy token use while moons work. A known secret pauses the moon; the rest only alerts. A pause can't undo a leak, so replace the key.
- **Pause and resume:** `moons pause <moon>` and `moons resume <moon>`, also from another terminal.
- **Check and merge:** `moons roles integrate <moon>` asks the orchestrator's model to compare a finished stream with the plan's spec, and merges it on the local branch `moons/integrate` if it passes. Nothing is pushed. It needs git 2.38 or newer and spends tokens. A pass is a second opinion: review the branch and run your tests before you merge it.

See [Getting started](https://github.com/atlana-ai-hq/atlana-moons/blob/v0.1.4/docs/getting-started.md) for each of these.

## [0.1.3] - 2026-12-11

- **Roles now limit what a moon can do.** In v0.1.2 a role was only a label. Now, once `moon.yaml` sets a `role`, the moon can use only the scripts and MCP tools marked `read_only`; the rest is refused with `role_denied`. Mark a script with `read_only: true`, and list an MCP server's safe tools in `read_only: [tool, …]`. Moons without a role work as before.
- **Worktrees for workers:** `moons roles assign <moon> --stream <id>` gives a `role: worker` moon its own git worktree, where its scripts and MCP servers run and can write, with the usual approvals. `moons roles status` shows who works where, and `moons roles release <moon>` removes the worktree and keeps the branch. `release` deletes files that git ignores. A worktree isn't a sandbox: absolute paths still reach other folders.
- **Codex:** a moon with a role gets no MCP servers except its memory.
- `moons ls` shows `(not enforced)` for moons without a role, and its JSON adds `role_enforced`.
- Files that use `read_only` need this version, and Atlana Station v0.1.24 or later if you use `station`.

## [0.1.2] - 2026-12-11

- **Security:** built with Go 1.27.5 and `golang.org/x/net` v0.64.0, which fix known vulnerabilities in v0.1.1. Updating is recommended.
- **Roles:** `moon.yaml` accepts an optional `role`: `worker` (the default), `orchestrator` or `watcher`. `moons validate` checks it and `moons ls` shows it. In this version a role is only a label and doesn't limit what a moon can do. Files without a role work as before.
- Building from source now needs Go 1.27.5 or later.

## [0.1.1] - 2026-12-08

- **Memory for chat-only providers:** API drivers that can't call tools get `basalto recall` snippets in the system prompt. `moons memory` shows each moon's memory mode, scopes and how it gets memory (basalto US-8).
- **Brief:** moons with `mode: shared` start each session with a short brief of recent work. Needs basalto ≥ v0.1.2 (basalto US-9).
- **Local models call memory tools:** Ollama, LM Studio, llama.cpp and vLLM moons get their approved MCP servers through OpenAI-compatible tool calling. A model that rejects tools falls back to recall. Needs basalto ≥ v0.1.3 (basalto US-13).
- `station` replaces the `atlana` CLI name (Atlana Station v0.1.19).

## [0.1.0] - 2026-12-07

First public release: the MVP (US-1 to US-9).

- A team of AI agents (moons) in your terminal, talking through channels and groups, ending with a decision summary
- Uses the Claude, Grok, Gemini (Antigravity) and opencode CLIs you are already logged into, or API keys (kept in the system keychain)
- Backup models when a model is out of credit or rate-limited; the chat says why it switched
- OpenRouter support, free models included (chat only)
- Each moon is configured in one moon.yaml


[0.4.0]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.4.0
[0.3.0]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.3.0
[0.2.0]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.2.0
[0.1.6]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.1.6
[0.1.5]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.1.5
[0.1.4]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.1.4
[0.1.3]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.1.3
[0.1.2]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.1.2
[0.1.1]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.1.1
[0.1.0]: https://github.com/atlana-ai-hq/atlana-moons/releases/tag/v0.1.0

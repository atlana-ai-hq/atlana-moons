# Getting started

*[Português (Brasil)](getting-started.pt-BR.md)*

This walkthrough takes about 20 minutes. At the end, two moons on different providers have discussed a real task in a group, and a decision summary sits in their channel, without you copying context between them.

## Start from your AI agent

If you start with an idea and an empty folder, you can let your AI agent set moons up for you. Install the `moons-setup` skill once:

```bash
atlana install github:atlana-ai-hq/atlana-moons//packs/moons-setup   # Claude Code, Codex and the other agents atlana knows
```

Then talk to the agent as usual, for example "I want to build a language-learning workbench". When there is work to build, the agent:

1. runs `moons doctor --json` to see what is installed and which providers you can use;
2. proposes a team (an orchestrator and a few workers) and waits for your yes;
3. writes it with `moons init --team <spec>`, which checks every moon first and writes all the files or none, starts git if needed, and links your plan folder when there is one;
4. tells you the next step: open a terminal in the project, run `moons`, then `/goal <what to build>` (or `/distribute` for a linked plan).

The agent never reads your logins and never installs software. To do the same yourself, copy [examples/team.yaml](../examples/team.yaml), edit it, and run:

```bash
moons init --team team.yaml --dry-run   # list the files, write nothing
moons init --team team.yaml
moons doctor
```

The rest of this guide sets moons up by hand.

## 1. Connect two providers

moons uses the official CLIs you're already logged in to, or an API key kept in the OS keychain.

```bash
go install ./cmd/moons
moons login                 # lists claude, grok and opencode with their state
moons login --api-key grok  # optional: use an xAI API key instead of the grok CLI
```

You need at least two providers connected, for example `claude` and `grok`. `moons login` exits 3 when none is.

## 2. Create two moons

In your project:

```
.moons/
  moons.yaml
  moons/moon-ui/moon.yaml
  moons/moon-dev/moon.yaml
```

`.moons/moons.yaml` declares a channel, the group limits and the limits on delegated work:

```yaml
apiVersion: moons/v1
channels:
  - name: "#frontend"
    purpose: UI work for the app
defaults:
  group:
    max_turns: 12
    max_tokens: 200000
tasks:
  max_running: 3        # tasks working at once; leave out for no cap
  goal_budget: 500000   # tokens a goal's tasks may use; /goal --budget overrides
```

`.moons/moons/moon-ui/moon.yaml`:

```yaml
apiVersion: moons/v1
name: moon-ui
provider: claude
context:
  max_tokens: 60000
goals:
  purpose: Owns the UI quality of the app.
  tasks:
    - Review UI changes
channels: ["#frontend"]
```

`.moons/moons/moon-dev/moon.yaml` is the same with `name: moon-dev`, `provider: grok` and a developer's purpose. Then check them:

```bash
moons validate   # exit 2 lists every problem as file:field: message
moons ls
```

A moon can also set `role:` to `worker` (the default), `orchestrator` or `watcher`. `moons validate` checks it and `moons ls` shows it. The `moons new` wizard asks for it (worker unless you choose otherwise), and `moons new <name> --role <role>` sets it from the command line.

Once the file sets a role, the moon may use only the scripts and MCP tools marked as changing nothing; everything else is refused with `role_denied`, and you can't approve it. The exception is a worker with its own git worktree (below). A moon without `role:` isn't limited.

```yaml
role: watcher
scripts:
  - name: lint-ui
    run: scripts/lint-ui.sh
    read_only: true
tools:
  mcp:
    - server: atlana
      command: station
      args: [mcp]
      read_only: [validate, status]
```

moons can't check the mark: it trusts what the file says. With Codex, a moon with a role gets no MCP servers except its memory, because Codex can't be told which tools to leave out.

### Choose what a moon may change

By default a moon only chats and uses its MCP tools: the provider's own file and shell tools are off. Set `access:` to give a worker those tools without setting up an MCP server:

| `access` | The moon may | Asks you |
| --- | --- | --- |
| `read` | read files in its folder | never; it changes nothing |
| `ask` | also edit, create and delete files, and run commands | before each change or command |
| `write` | edit files in its folder | only before commands |

```yaml
role: worker
access: ask
```

The `moons new` wizard asks for it after the role (`ask` unless you choose otherwise), and `moons new <name> --access <level>` sets it from the command line. `moons ls` shows it in the ACCESS column (`-` when unset).

- Its folder is the worker's own worktree (below) when it has one, else the project. `write` only works in a worktree: without one, every change is asked, as with `ask`. Once the file sets `role:`, a worker changes files only in its worktree, so outside one it only reads.
- `write` is only for a worker; a watcher or an orchestrator may only `read`.
- Only the subscription CLIs can do it: Claude Code does all three, Codex (`provider: openai`) `read` and `write` (in its `workspace-write` sandbox; it can't ask). API keys and other providers stay chat only, and `moons validate` refuses the file with `access_unsupported`, naming the providers that can. Backup models are checked the same way.
- What the moon reads and changes is sent to its provider, like the rest of the chat.
- `moons add` shows a shared moon's access before installing it.

### Define your own roles

Besides worker, watcher and orchestrator you can define role types in `moons.yaml`, such as a reviewer that only reads pull requests:

```yaml
roles:
  reviewer:
    base: watcher          # worker or watcher; never orchestrator
    tools: [github/get_pull_request, github/list_pull_requests]
    scripts: [lint]
    purpose: Review changes and report problems; never change anything.
```

Then set `role: reviewer` in a moon. The moon gets its base's limits, narrowed to the listed MCP tools (`<server>/<tool>`) and scripts: anything not listed is refused, and the user isn't asked. `purpose` is added to the moon's prompt.

- A role can't do more than its base. With `base: watcher`, or `read_only: true` on a worker base, every listed tool and script the moon has must be marked `read_only`, or `moons validate` refuses it with `role_widens` and the line under `roles:`. A worker-based role keeps its list inside its worktree too.
- An unknown role name fails with `invalid_role`. A project's `moons.yaml` overrides a global role of the same name.
- `moons ls`, `roles status` and the app show the role's own name.

### Give a worker its own worktree

A `role: worker` moon can change files only in a git worktree of its own, so workers on different streams don't touch each other's files or yours:

```bash
moons roles assign moon-a-ui --stream settings-page   # new branch moons/stream-settings-page
moons roles status
moons roles release moon-a-ui                         # removes the worktree, keeps the branch
```

From its next turn, the moon's scripts and MCP servers run in that folder, with the usual approvals. The worktree starts from your last commit, so changes you haven't committed aren't in it. `release` refuses while there is uncommitted work, but it does delete files that git ignores. Wait for the moon's reply to finish before you release it. Assigning the same stream again continues its branch.

A worktree keeps work apart; it isn't a sandbox. A script or MCP server that uses an absolute path can still change files elsewhere.

### Hand out a plan's streams

With an [Atlana](https://github.com/atlana-ai-hq/atlana-station) plan (layout version 2), one `role: orchestrator` moon and `role: worker` moons, moons starts each ready stream as a [task](#delegate-a-task) of a free worker, in dependency order. Type in the app:

```
/distribute --dry-run   # who would get what
/distribute             # each ready stream starts as a task, with its part of the plan as the prompt
/approve                # in the task's chat once it reports: merges it, and the stream is done
```

`moons roles distribute` does the same through a running `moons serve`; `moons roles distribute --dry-run` and `moons roles status` work without one.

moons looks for the plan in `$ATLANA_PLAN_DIR`, the `.atlana/plan` pointer, `.plan/`, then `../<project>-plan/`. No model decides the order. A worker runs one stream at a time; the stream's part of the plan goes to its provider like the rest of the prompt.

A stream can start once the streams it depends on are done: its task was approved (and merged), or all its tasks are ticked in the plan. A rejected task keeps working on its stream; a failed or cancelled one leaves it ready again. Streams that become ready don't start by themselves: run `/distribute` again. A dependency moons can't read blocks the stream, and `status` shows the text.

Workers that got a worktree with `roles assign` (before v0.3.0) keep it until `roles done` or `roles release`, and their streams aren't started twice.

### Finish a stream

A stream's task is merged when you approve it (`/approve`, or `moons tasks approve <id>`), and that finishes the stream. `roles integrate` and its `moons/integrate` branch were removed in v0.4.0. A worker with a worktree from before v0.3.0 finishes with `roles done` once its branch is merged into yours. A stream an older moons already put on `moons/integrate` counts as merged too; delete that branch once you've merged it (`git branch -D moons/integrate`).

### Let a watcher stop leaks

Add a moon with `role: watcher` and moons checks the others while they work. Fixed rules do the checking, not a model, so it costs no tokens. You can still chat with the watcher moon like any other.

| Rule | Looks for | What happens |
| --- | --- | --- |
| `secret_leak` | API keys, tokens and private keys of known kinds | alert, and the moon is paused; a doubtful match only alerts |
| `dangerous_cmd` | commands that delete, overwrite or force-push, in tool calls | alert |
| `test_fail` | failed tests in the output of tools and scripts | alert |
| `token_burn` | 80% of the moon's budget, or 500,000 tokens in one turn without a budget | alert |

Alerts show in the moon's chat, in `moons roles status` and in `.moons/state/roles/alerts.jsonl`. They say what was found, never the secret.

```bash
moons pause moon-a-ui     # stop a moon yourself, also from another terminal
moons resume moon-a-ui    # the only way a pause ends
```

A paused moon's reply is cancelled, and it starts no turn, not even after a restart. If your message or a script's output holds a secret, it is caught before it goes to the provider and taken out of the moon's log. A secret in a tool's result or in a reply may already be with the provider: **replace that key**.

The rules know common kinds of secrets, so they miss others. They don't check what you post in a channel or what memory brings back. A tool that needs no approval may already have run when its alert shows. A pause isn't a sandbox either: a script you approved could remove it.

#### Let an alert start a fix

An alert on a delegated task can start a fix. In `moons.yaml`, name the worker that fixes each rule:

```yaml
watch:
  test_fail:     {fix: {moon: moon-b-dev, max: 2}}
  dangerous_cmd: {fix: {moon: moon-b-dev}}   # max defaults to 1
```

When the rule alerts on a task, moons starts a task of that worker in its own worktree. Its prompt has the alert, as untrusted information, and the branch of the task it is about, which it may read but not merge. The watcher itself still changes nothing.

- A fix is a normal task: it waits for `/approve` and counts toward `tasks.max_running`. `--auto-approve` never merges it.
- One fix per alert, at most `max` per task, and none for an alert on a fix. The alerted task's chat says when a fix starts, or why it didn't.
- `secret_leak` never starts a fix: it pauses the moon. `moons validate` refuses a fix on it, and a fixing moon that isn't a worker with `access: ask` or `write`.

[docs/manual-test.md](manual-test.md) checks every feature step by step. [examples/](../examples/) has complete moons with skills, MCP tools, scripts and a budget.

## 3. Talk to each moon

Run `moons`. The sidebar lists the moons, then the channels, then the groups. Ctrl+N and Ctrl+P switch between them; Enter sends, Esc cancels a reply.

When a moon asks to use a tool or run a script, the question shows over its chat; other moons that ask get a `!1` badge. Press Tab, then `y` or `n`. What you type before Tab goes to your message and never answers a question.

Ask each moon about the task, for example "The settings page feels cramped on mobile: what would you change?". Each moon keeps its own context window and compacts older turns when it fills up.

### Mission Control (preview)

`moons --ui mission` opens a view of the whole team: what waits for you, the open tasks and who is at work. `moons attach --ui mission` does the same on a server, and `/ui` switches at any time without losing a draft or anything that waits. The classic view stays the default.

- Tab moves between the sidebar and the main pane, ↑ and ↓ move, Enter opens the selected row, and Esc closes what is on top.
- Enter on a decision opens its panel: who asks, what for, and what approving or rejecting would do. Tab, ← and → move between its buttons, Enter presses one, ↑ and ↓ scroll, and Esc closes it. It opens on **Back**, so pressing Enter again only closes it.
- For a task, the panel shows its report, where the merge would go, everything that would stop it, the likely conflicts and the changed files; **Next file** shows each patch. **Check again** reads it all again. Reviewing changes nothing in your repository.
- **Approve** and **Reject** answer that request and no other; no letter does. Reject asks for your reason: Enter there goes to the Send button, and Enter again sends it. Approve is off while something blocks the merge. If the task reported again or your branch moved since the review, nothing is merged and the panel shows the new state.
- To edit a plan or a group, use **Open the chat** and `/edit`. A new moon opens the wizard there. Tasks on another machine are approved with `/approve`.
- `c` opens Communications, the classic chats with every command; Shift+Tab goes back.
- `f` opens Fleet, and `m` goes back to Mission. Fleet lists each orchestrator with its open goals, their sub-goals and open tasks, then the tasks you delegated yourself, the other moons, the watchers, and the moons an orchestrator proposed but nobody created yet. The provider and model are the ones each moon's file sets; moons doesn't check here whether they answer.
- In Fleet, `s` opens a filter. Type any part of a row (a name, an ID, a status, a provider): only the rows with every word stay, with what they belong to. Enter opens the selected row and Esc closes the filter.
- `l` opens Activity: each turn, tool call, question and warning of the whole team, with how long it took, newest at the bottom. For one moon or task, open its details and press **Activity**. Enter on a row shows its input and output. The list follows the newest row until you move up; End follows it again.
- Activity is kept in memory only, from when moons started, and is gone when it stops. It keeps the last 500 rows of each moon or task, the first 4 KiB of an input, and both ends of an output over 64 KiB; known secrets are cut out. **failed** means the provider said the tool call failed, not that the task did. Only the Claude and OpenCode CLIs report tool calls, and OpenCode only once they end; for the other providers you see the turns.
- `b` hides the sidebar and `?` lists every key.
- A goal shows how many of its steps are approved and which one is at work. The last three goals that ended show too: "all registered steps approved" means just that, not that the wider work is finished.
- Below come the open workflow runs, the project's budget and the three newest alerts. Enter on any of them, or on a goal, shows its details; Enter again opens its chat.
- The details of a task (Enter on it) say who delegated it, its commit, and what its worker is doing or how long it has been quiet.
- **Full report**, in those details, shows the task's whole last reply instead of the one of 8 KiB, with known secrets cut out. A long one loads as you scroll; Home and End go to its start and end. When only the shortened one is left (the task ran on another machine, or its log is gone), the view says so.
- `g` opens Git for the project: its branch and how far it is from its upstream as of the last fetch, the uncommitted changes, the names of new files git doesn't track, the tasks with a branch here and the newest 50 commits. Enter on a file shows its patch, and Enter on a task opens its Git view, as **Git** in the task's details does. For a task, committed and uncommitted changes are separate.
- The Git view only reads: it never fetches, and it isn't a review for a merge, which `/approve` and the decision panel check again. It is read when you open it; `r` reads it again. If the branch or a file changed while you were reading, the view says so and shows the new state. Known secrets are cut out of patches.
- `e` opens Evidence and safety, and Tab goes from one part to the next:
  - **Saved runs:** the newest 50 results of `moons op` and workflow operations. Enter shows a run's result, and Tab there its raw output if it kept any. A saved run says what was true then. One that was edited or copied from another project shows as unreadable.
  - **Alerts:** the watcher's newest 100, with what moons did. They can't be marked as read.
  - **What each moon may do:** the `access` its file sets, and how its provider enforces it. It doesn't cover tools your provider's own settings add, because moons doesn't know them.
  - **Tokens:** the same report as `/usage`, by moon. A cost the provider didn't report shows as unknown, not zero.
- moons reads this every 2 seconds. What it can't read shows as unknown, and what it hasn't read for 10 seconds as possibly out of date.

See [ADR 0009](adr/0009-mission-control-shell.md) and [ADR 0010](adr/0010-mission-overview-protocol.md).

### Delegate a task

Hand a job to a fresh instance of a moon, from any chat:

```
/delegate @moon-dev --prompt "Add a dark mode toggle to the settings page"
```

Or type `/delegate @moon-dev` and give the prompt when asked. The task opens in its own chat, listed under its moon as `t_…` with its status below it, and starts on the prompt.

- Each task has its own context, its own branch `moons/task-<id>` and its own worktree, made from the commit you are on. Delegate to the same moon again and the two tasks run side by side, sharing nothing. The project needs to be a git repository with a commit, and git 2.38 or newer.
- A task keeps the moon file as it was when the task started: edits to it count for the next task.
- When a turn ends with changes, they are committed on the task's branch as `task <id>: <first line of the reply>`. Git hooks don't run and the commit isn't signed. Your checkout doesn't change.
- Before committing, the watcher's secret check looks at the added lines. A known key pauses the task and commits nothing: remove the key from the task's folder and replace it, then `moons resume <id>`. A possible secret only raises an alert. Commits the agent makes itself are checked the same way when the turn ends, and again at `/approve`. Removing a key from those in a new commit isn't enough, because the history keeps it: rewrite the commits in the task's folder.
- A moon without `access: ask` or `write`, or whose role changes nothing, still starts the task: it reads and reports, and the chat says so.

Follow your tasks:

- The sidebar shows each task under its moon: ✓ reported, ⏸ paused, ✗ failed, · cancelled. Select one to open its chat; a message there makes it work again.
- When a turn ends, the task reports to the chat you delegated from: its reply, the commit and the files changed. A reply over 8 KiB loses its middle there, and a line says how much; the task's chat has it whole (for a task on another host, until you quit moons). A turn that fails fails the task, and says why.
- `/cancel [task]` stops a task: what it changed so far is committed as `wip` and the branch stays. `/discard [task]` then deletes the branch, the worktree and the chat. In a task's chat you can leave out the task.
- When you quit, open tasks stop; the next `moons` brings them back paused, with their chats. `/resume` in a task's chat (or `moons resume <id>`) lets one go on.
- A terminal attached to `moons serve` sees the same tasks and can delegate too.
- `tasks.max_running` in `moons.yaml` caps the tasks working at once. Past it, `/delegate` and the orchestrator get `too_many_tasks`, and `/distribute` starts up to the cap: the other streams wait. A task that reported or is paused doesn't count.

Approve or reject a finished task:

- When a task reports, it waits for you. `/approve` merges its branch into the branch checked out in your project (`git merge --no-ff`), then removes its worktree and branch. A task that changed nothing just closes, whatever state your checkout is in.
- `/approve` merges the commit your terminal showed and nothing newer. If the task has reported another one since, for example because someone rejected it from another terminal, nothing is merged (`reported_again`): read the new report, then `/approve` again. `moons tasks approve` takes the commit the task offers when you run it. If the branch got a commit after the report, from outside the task's turns, the merge is refused with `branch_moved` and waits; `/reject` sends the task back so it reports what it has. Merges into your project run one at a time.
- If moons stops between merging a task and recording it, the next start finds the merge in Git: the task waits, paused with a note naming the merge commit, and `/approve` records it without merging again. `--auto-approve` leaves that to you. A worktree that is gone without a merge still fails the task.
- `/reject <what to change>` sends it back: the same instance goes on with your words as its next turn. It is refused with `reported_again` too when the task has reported since what your terminal showed; press ↑ to get your text back.
- Name a task to answer that one: `/approve t_…` or `/reject t_… <what to change>`. A task that isn't waiting is refused. Without a name, in a task's chat these answer that task; anywhere else they answer the oldest waiting approval, task or group proposal.
- `/approve` removes the task's folder, so it is refused (`unsaved_work`) while that folder has changes that aren't committed or a commit the task's branch lacks. `/reject` the task so it commits them. Files that git ignores are deleted.
- The merge is refused, and nothing is touched, when tracked files have uncommitted changes, when an untracked file is where the task adds one, or when HEAD is detached. Your git hooks and signing apply to the merge commit.
- A conflict changes nothing: the merge is aborted and the task gets the conflicting files as its next prompt. When a task whose merge brought those files in did the last change, the prompt also says what that task was asked and its report, marked as untrusted.
- A report says when another open task changes the same files, and which to approve first (the one that reported first). The approval shows it too.
- After a task's merge conflicted twice, `/resolve [task] [@moon]` (or `moons tasks resolve <id>`) starts a new task in a fresh worktree: your branch with the task's branch merged in, and the conflicts left in place. Its prompt has both sides. Approve it like any task: the merge brings both in and closes the first task. `--auto-approve` never merges a resolver.
- Every answer is logged in `.moons/state/approvals.jsonl`.

Hands-off runs: start with `moons --auto-approve` (or `moons serve --auto-approve`). The status bar shows `auto-approve on`.

- A task merges as soon as it reports, and the chat you delegated from gets an `auto-approved: merge …` line with the result.
- Moons working in a worktree (tasks, workers) get their ask prompts, file edits and shell commands, allowed at once, each with a line in their chat. A moon working in your project folder still asks you.
- Nothing is forced: a refused merge (uncommitted changes, detached HEAD) waits for `/approve`; a conflict goes back to the task, and after two in a row it waits for you (or for `/resolve`); the watcher still pauses, and a pause isn't lifted; a request the watcher flags goes to you.
- New scripts and group proposals still ask you.
- It is a choice for this run only: no file can turn it on, and `moons attach` can't either. Every answer is logged with `"by":"auto"`.

#### Run a task on another machine

A task can run on a machine you reach with ssh, a build box for example. List it in `moons.yaml`:

```yaml
workers:
  - host: build-box   # an ssh destination: a Host from ~/.ssh/config, or user@host
    repo: origin      # the git remote both machines push to and fetch from
```

Then `/delegate @moon-dev --on build-box --prompt "…"`. moons runs `ssh -T -o BatchMode=yes build-box moons task-run`, with your own ssh, and the task shows `working on build-box`.

- On the worker, `moons task-run` clones `repo` into a temporary folder, runs the moon on the worker's own provider CLI login, and after each turn commits (after the secret check) and pushes the task's branch `moons/task-<id>`, never another branch and never with force. The worker needs moons (same version), git access to `repo` and its provider CLI logged in.
- The moon comes from the project's committed `.moons` or the worker's global moons. API-key moons don't run remotely, and nothing asks for approval there: a script, MCP server or tool permission that would ask is refused. That includes every shell command: a remote task edits files with its file tools.
- Your commit must be pushed first: the task starts from it, and is refused with `base_not_pushed` otherwise.
- `/approve` fetches the branch, checks it is the commit the worker last pushed (`fetch_mismatch` otherwise), runs the secret check again on everything fetched, then merges as usual. The branch on `repo` stays for you to delete.
- A lost connection fails the task and keeps what was pushed; `/resume` (or `moons tasks resume <id>`) starts it again from there. Quitting moons does the same to remote tasks.
- An unknown `--on` host is refused with `unknown_worker`.

#### Open a PR for approved work

moons can push what you approve and open a pull request for it, if the project's `moons.yaml` says so:

```yaml
remote:
  pr: true            # push approved work and open a PR
  merge: on_green     # also merge it on GitHub once every check passes (optional)
  repo: origin        # default origin
  base: develop       # default: the upstream of the branch you have checked out
  wait: 2h            # how long merge waits for the checks (10m–24h)
```

- After `/approve` merges a task into your branch, moons pushes that merge as `moons/pr-<id>` and opens a PR with `gh` into `base`. The PR's link goes to the chat you delegated from. It never pushes the base branch, never forces, and never pushes anything else. Work on a branch other than `base`: approving on `base` itself opens no PR. If moons stopped after pushing `moons/pr-<id>`, the next approval of the same work finds that PR, or opens it if there is none; a `moons/pr-<id>` at another commit is refused. Waiting for green checks (`merge: on_green`) doesn't carry over a restart: merge that PR yourself.
- A goal opens one PR, when all its steps are merged; its steps open none.
- With `merge: on_green`, moons checks the PR every 30 seconds and merges it (`--match-head-commit`, so a later push isn't merged) once every check passed, no review requested from a person is pending, and none asked for changes. A red check, a change request or a moved branch stops it, and after `wait`, or when you quit, it stops too. The PR then stays open for you.
- `/remote` shows what is set; `/remote off` stops all pushes, PRs and merges for this run at once; `/remote on` lets them go on.
- Only the project's `moons.yaml` can turn this on: a global `remote:` is refused, and no flag (not even `--auto-approve`) turns it on. moons runs only `git` and `gh`, with your own login, and never reads gh's credentials.
- Each push, PR and merge is logged in `.moons/state/approvals.jsonl` with `"by":"auto"` and the PR link.
- Branch protection on GitHub is still the real guard: require the checks and reviews you need there.

#### Tasks from the command line

`moons tasks` works without the app:

```bash
moons tasks                       # open tasks (--all for ended ones, --json for scripts)
moons tasks show t_1a2b3c4d5e6f   # prompt, report, branch and commits
moons tasks log t_1a2b3c4d5e6f    # the task's chat
moons tasks prune --dry-run       # ended tasks older than 30 days (--older-than)
```

With `moons serve` running, you can also answer a task from a shell, as `/approve` and the other chat commands do:

```bash
moons tasks approve t_1a2b3c4d5e6f "looks good"
moons tasks reject  t_1a2b3c4d5e6f "keep the old API"
moons tasks cancel|discard|resume t_1a2b3c4d5e6f
```

Without a running `moons serve`, these exit with a message. Use the chat commands in the app instead: the plain `moons` app doesn't take requests from other terminals. `prune` refuses to run while `moons serve` is running.

### Give the orchestrator a goal

An orchestrator splits a goal into tasks for you. Create one with `moons new` and pick the role orchestrator. It runs on a claude or openai subscription (or a local model): it works through tools, and a provider that can't call tools is refused. A project may have several orchestrators, for example one per area (see [Several orchestrators](#several-orchestrators)).

```
/goal Add a login page; the spec is in docs/login.md
```

`/goal` opens the orchestrator's chat and sends it the goal; typing there works too. With several orchestrators, `/goal --to <name> <text>` picks one. Point it to a file, a Notion page (with a Notion MCP server in its moon file) or an Atlana plan: it reads them with its own tools.

- It lists the moons that can do the work and proposes a numbered plan in its chat: each step a title, the moon that does it, and its prompt.
- `/approve` stores the plan as a goal (`.moons/state/goals/<id>/goal.json`) and the orchestrator goes on.
- `/reject <text>` stores nothing; the orchestrator gets your words and proposes again.
- `/edit` puts the steps in the prompt as `n. moon | title | prompt` lines: change them and send.
- With `--auto-approve` the plan is approved at once. Every answer is logged in `approvals.jsonl`.
- No orchestrator, or one that can't call tools: `/goal` says how to fix it.

Once the plan is approved, the orchestrator delegates it one step at a time:

- Each step asks you first, in its chat: the step, the moon and the prompt, marked "changed from the plan" when it differs. `/approve` starts the task in its own worktree; `/approve-rest` also approves the goal's later steps (each is still logged); `/reject <text>` sends it back with what to change.
- The task's reports come to the orchestrator's chat, and you approve or reject its merge as usual. Once it is merged (or it failed, or you cancelled it), the orchestrator gets the report, marked as untrusted, and writes the next step from it. It may change a step or add one: you see each change before it starts.
- A step rejected or failed twice stops the goal: the orchestrator asks you what to do, and `/resume <goal id>` lets it go on.
- A goal can have a token budget: `/goal --budget 200k <text>`, or `tasks.goal_budget` in `moons.yaml` for every goal. When its tasks have used it, the goal stops: a task that runs finishes its turn and reports, and no new step starts. The budget is a soft limit: every task running at that moment finishes its turn, so a goal can end above its budget, by up to one turn per running task (`tasks.max_running` caps how many run at once). Moons can't reserve tokens ahead: providers report usage after a turn. Every token still counts in the goal's total. `/resume <goal id> --budget 400k` gives it more. `moons tasks show <task>` prints the goal's tokens and budget.
- When every step is merged, the goal is done and the orchestrator tells you.

When no moon fits a step, the orchestrator may propose a new one, a worker or a watcher: its name, provider, purpose, tasks and access show in its chat. `/approve` opens the `/new` wizard on its review, prefilled, so Enter writes `.moons/moons/<name>/moon.yaml`; `/edit` opens it at the first step; `/reject <text>`, or leaving the wizard, turns it down. A name in use opens the wizard on the name. Only you create an orchestrator. From `moons attach`, `/approve` writes the moon as proposed on the server.

### Several orchestrators

A project may have more than one orchestrator, for example `backend-lead` and `frontend-lead`. Each runs its own goals: a goal's tasks, their reports and the watcher's alerts on them reach only its own orchestrator. `/goal` gives a goal to:

1. the orchestrator `--to` names: `/goal --to frontend-lead Add a settings page`;
2. else the orchestrator whose chat is open;
3. else `orchestrator.default` in `moons.yaml`;
4. else the only one. With several and none of these, `/goal` asks you to pick.

```yaml
# .moons/moons.yaml
orchestrator:
  default: product-lead
```

`moons validate` refuses a default that isn't a valid orchestrator (`unknown_orchestrator`). Plans and approvals name their orchestrator, and `moons tasks` shows a task's goal as `goal g_… (frontend-lead)`.

**Sub-goals.** An orchestrator can give a step of its plan to another orchestrator: `list_templates` lists the other orchestrators with `kind: orchestrator`. Delegating that step (after your `/approve`, as usual) makes it a sub-goal of the other orchestrator, which plans it: its plan shows as `… for sub-goal g_parent › g_child`, and you approve it like any plan. Then:

- When every step of the sub-goal is merged, the parent's step is done and the parent orchestrator gets the sub-goal's reports, marked as untrusted.
- A sub-goal's tokens count toward its own budget and every parent goal's. A goal that stops (two failures, or its budget) stops its sub-goals; `/resume` on the parent lets them go on. A sub-goal that stops on its own counts as a failed step for the parent, and the step goes back to the parent orchestrator.
- A chain goes at most 3 goals deep (`goal_too_deep`), and never back to an orchestrator already in it (`orchestrator_cycle`).
- With `remote:` set, a sub-goal opens no PR of its own: the goal at the top opens one when it is done.
- Only you create an orchestrator; an orchestrator can't propose one.

If the project has no watcher, the orchestrator may add one, read only, without asking: its chat says so, and the tasks started from then on are watched (the moons already running, after a restart). An alert on a step's task reaches the orchestrator as rule, severity and task, never the text found, and it decides whether to go on, change the next steps or ask you. A leaked secret still pauses the task, and only you resume it (`moons resume <task>`), even with `--auto-approve`.


From any moon, type:

```
/group "Settings page layout on mobile" @moon-ui @moon-dev #frontend
```

The group tab opens. The moons take turns, each seeing the topic and the last turns, and the status bar counts turns and tokens against the limits. Add `--max-turns 6` to keep it short.

- At a limit the group stops: `/extend [turns]` continues it, `/close` ends it.
- A moon ends its reply with `RESOLVED: <decision>` when it thinks the topic is settled. The group closes when every member agrees, or as soon as a moon with `lead: true` says so.
- `/close` ends it yourself at any time.

### Run steps in order with a workflow

A workflow runs known operations, tasks and your approvals in order, without a model deciding the order. Write `.moons/workflows/ship.yaml`:

```yaml
apiVersion: moons/v1
kind: workflow
name: ship
steps:
  - {id: look, op: git.summary}
  - {id: fix, task: moon-dev, prompt: "Fix what the last review found", needs: [look]}
  - {id: check, op: git.diff, needs: [fix]}
  - {id: ok, gate: "Ship it?", needs: [check], require: [check]}
```

Then type `/workflow run ship`. Each step starts when the steps it `needs` are done. A task step is done when you `/approve` its merge. The gate asks you once the diff is checked again against the files as they are. Answer it with `/workflow approve <run> ok`, or `/workflow reject <run> ok <why>`. `--auto-approve` never answers a gate.

- `/workflow status [run]` shows each step, and `/workflow cancel <run>` stops it; task branches stay.
- After a restart the run comes back. An operation that may have changed something waits for `/workflow resume <run>`; it doesn't run again on its own.
- `moons workflow validate` checks the files.

### Cap what the project spends

`moons.yaml` can cap every model call the project makes:

```yaml
budget:
  max_tokens: 2000000   # the project's calls together
  max_calls: 500
tasks:
  task_budget: 200000   # one task
```

Before each call moons checks these caps, and for a task its goal's budget too. Once one is reached, the next call isn't made. A call already running finishes and counts, so a cap can be passed by one call: these are not hard limits. After 2 rate-limited calls in a row, no call is made until you type `/budget project resume`. `/budget project` shows what was used (estimates marked) and `/budget project raise <tokens> [calls]` gives more. See [ADR 0006](adr/0006-workflows-and-budgets.md).

### Run operations yourself

To run moons' operations without a model, start the Go pack or roll back, see [Deterministic first](deterministic-first.md). [docs/operations.md](operations.md) lists the operations.

### Shorten a task's follow-up turns

A task's moon resends its whole conversation on each turn. With this in `moons.yaml`, a follow-up turn (after `/reject`, a conflict or your message) sends every message the moon was sent and its last reply, and the task's manifest in place of its other replies:

```yaml
tasks:
  context: manifest   # default: history
```

The manifest is moons' records of the task: its state, its limits and the saved runs about its files. If it can't be built, the turn sends the whole history and the task's chat says so. The first follow-up is bigger than with `history`; later ones grow more slowly. It isn't yet measured to save tokens. See [ADR 0007](adr/0007-manifest-fed-task-turns.md).

## 5. Read the decision

When the group closes, the first member's provider writes a decision summary: the decision, the next steps, the open points and the tokens used. It shows at the end of the group tab and is posted to `#frontend` as a `group_decision` message. Every moon in `#frontend` gets the channel's summary in its context on its next turn.

If the summary fails (a provider error, for example), the transcript is still saved; type `/summarize` in the group tab to retry.

Closed groups stay in the sidebar as read-only history, also after you restart. A group that was still open when you quit comes back paused: `/resume` or `/close`.

## Where things are kept

| What | Where |
| --- | --- |
| Moon files | `.moons/` (project) or `~/.config/atlana-moons/` (global) |
| Chats, channels, groups | `.moons/state/` (project) or `~/.local/share/atlana-moons/` |
| Delegated tasks | `.moons/state/tasks/<id>/`; their worktrees in `.moons/state/worktrees/` |
| Log | `~/.local/state/atlana-moons/moons.log` |
| API keys | the OS keychain only |

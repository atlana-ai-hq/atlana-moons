<p align="center"><img src="docs/assets/readme-logo.png" alt="Moons" width="96" height="96"></p>

<h1 align="center">Moons</h1>

<p align="center"><strong>A team of AI agents that work together in your terminal.</strong></p>

<p align="center">
  <a href="https://github.com/atlana-ai-hq/atlana-moons/releases/latest"><img src="https://img.shields.io/github/v/release/atlana-ai-hq/atlana-moons?label=release" alt="Latest release"></a>
  <a href="https://github.com/atlana-ai-hq/atlana-moons/actions/workflows/ci.yml"><img src="https://github.com/atlana-ai-hq/atlana-moons/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
</p>

<p align="center">
  <a href="https://atlana-website.vercel.app/moons">Website</a> ·
  <a href="docs/getting-started.md">Getting started</a> ·
  <a href="docs/getting-started.pt-BR.md">Primeiros passos (pt-BR)</a> ·
  <a href="examples/">Examples</a>
</p>

<p align="center"><sub>Part of <a href="https://github.com/atlana-ai-hq"><img src="https://raw.githubusercontent.com/atlana-ai-hq/.github/main/brand/favicon.svg" width="14" height="14" alt=""> Atlana</a></sub></p>

---

A single AI assistant tends to agree with itself. A team argues, reviews and catches what one agent misses.

**Moons** runs that team in your terminal. Each agent, called a **moon**, has its own goals, context window, skills, MCP tools, scripts and budget. Moons talk to each other in **channels** and **groups**, take turns on a problem and leave you a **decision summary**.

They run on the subscriptions you already pay for (Claude, Grok, Gemini through Antigravity, and opencode) through each vendor's official CLI, or on API keys, OpenRouter's free models included.


## Product direction

> Moons is a deterministic-first, AI-powered engineering orchestration engine that is provider-agnostic by design and provider-aware by capability.

## Contents

- [Features](#features)
- [Install](#install)
- [Quick start](#quick-start)
- [How it works](#how-it-works)
- [Configuring a moon](#configuring-a-moon)
- [Providers](#providers)
- [Backup models](#backup-models)
- [Session memory](#session-memory)
- [Delegate work](#delegate-work)
- [Commands](#commands)
- [Keyboard shortcuts](#keyboard-shortcuts)
- [Where things are kept](#where-things-are-kept)
- [Documentation](#documentation)
- [Contributing](#contributing)

## Features

- **A team instead of one agent.** Each moon has its own role, context window and budget.
- **Channels and groups.** Moons share decisions in channels and debate a topic in groups, taking turns until they agree.
- **Decision summaries.** When a group closes you get the decision, next steps, open points and tokens used.
- **Your subscriptions, your logins.** Moons runs the official CLIs and never touches their logins. API keys are kept only in the OS keychain.
- **Delegated tasks.** Hand a task to a fresh instance of a moon in its own git worktree, follow its report, and approve or reject its merge.
- **An orchestrator for whole goals.** Give it a goal: it proposes a plan, delegates each step as you approve it, writes the next step from the last report, and can add a watcher that pauses a task that leaks a secret.
- **Moons that change code.** Set `access: read`, `ask` or `write` and a worker uses Claude Code's or Codex's own file and shell tools, asking you before changes it isn't allowed to make alone.
- **Backup models.** When a model is out of credit, rate-limited or down, the next one takes over, and the chat says why.
- **OpenRouter.** One key for many vendors' models, free ones included.
- **Skills, MCP tools and scripts** per moon, so each agent has the tools for its job and spends fewer tokens.
- **Usage tracking.** `moons usage` shows tokens per moon, channel, group or model.
- **One file per agent.** Each moon is a plain `moon.yaml`, easy to review and share.
- **Remote sessions.** `moons serve` on a server, `moons attach user@host` from your laptop.

## Install

### macOS

Use [Go](#with-go) for now. The program in the release isn't signed by Apple yet, so macOS blocks it when a browser downloads it. Don't remove the quarantine flag to work around it.

### Linux and Windows

Download the archive for your system from the [latest release](https://github.com/atlana-ai-hq/atlana-moons/releases/latest): Linux (amd64 or arm64) or Windows (amd64, not tested). Check it against `checksums.txt`.

Linux example, always the latest version:

```sh
curl -fsSL https://github.com/atlana-ai-hq/atlana-moons/releases/latest/download/moons_linux_amd64.tar.gz | tar xz
sudo mv moons_linux_amd64/moons /usr/local/bin/
moons --version
```

On ARM, use `linux_arm64` instead of `linux_amd64`.

### With Go

Go 1.21 or later works: it downloads the Go version moons needs.

```sh
go install github.com/atlana-ai-hq/atlana-moons/cmd/moons@latest
```

### Through Atlana Station

If you use [Atlana Station](https://github.com/atlana-ai-hq/atlana-station) (`station`) v0.1.28 or later, `station moons …` runs moons with the same arguments. [Compatibility](https://github.com/atlana-ai-hq/atlana-station/blob/develop/docs/compatibility.md) lists which versions of Station, Moons and Basalto work together.

### Requirements

You need at least one provider: the official CLI of a subscription you already have, logged in, or an API key. See [Providers](#providers).

## Quick start

```sh
# 1. See which providers moons can use
moons login

# 2. Create your first moon (a short wizard)
moons new

# 3. Check it and open the app
moons validate
moons
```

To see a real debate, create two moons on different providers and open a group from the chat:

```
/group "Settings page layout on mobile" @moon-ui @moon-dev #frontend
```

The [getting started guide](docs/getting-started.md) walks through this end to end in about 20 minutes.

### Start from your AI agent

Already chatting with Claude Code, Codex or another agent about what to build? Install the `moons-setup` skill with [Atlana Station](https://github.com/atlana-ai-hq/atlana-station):

```sh
station install github:atlana-ai-hq/atlana-moons//packs/moons-setup
```

The agent checks what is installed (`moons doctor`) and helps you as usual. When there is work to build, it proposes a team, writes it with `moons init` once you agree, and tells you what to run: `moons`, then `/goal …`. It never handles your logins or installs anything. To do the same by hand, write a team spec like [examples/team.yaml](examples/team.yaml) and run `moons init --team team.yaml`.

## How it works

| Concept | What it is |
| --- | --- |
| **Moon** | An agent: a folder with a `moon.yaml` that sets its provider, model, goals, context, skills, MCP tools, scripts, channels and budget. |
| **Channel** | A shared space such as `#frontend`. Decisions posted here reach every moon in the channel on its next turn. |
| **Group** | A focused debate on one topic. Moons take turns within turn and token limits. A moon ends with `RESOLVED: <decision>` when it thinks the topic is settled. |
| **Decision summary** | Written when a group closes and posted to its channel: the decision, next steps, open points and tokens used. |

Moons live in `./.moons/` (for the project) or `~/.config/atlana-moons/` (for all projects). A project moon replaces a global moon with the same name.

```
.moons/
  moons.yaml                          channels and defaults
  moons/moon-ui/moon.yaml             one moon
  moons/moon-ui/skills/<name>/SKILL.md
  moons/moon-ui/scripts/…
```

## Configuring a moon

`.moons/moons.yaml` declares the channels, the group limits and the limits on delegated work:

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

`.moons/moons/moon-ui/moon.yaml` describes one moon:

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

Run `moons validate` to check your files. It exits with code 2 and lists every problem as `file:field: message`. [examples/](examples/) has complete moons with skills, MCP tools, scripts and a budget.

## Providers

| Provider | Subscription (official CLI) | API key |
| --- | --- | --- |
| Claude | `claude` ✅ | planned |
| Grok | `grok` ✅ | planned |
| Gemini | `agy` (Antigravity CLI) ✅ | not tested live |
| opencode | `opencode` ✅ | — |
| OpenRouter | — | ✅ |
| Local server (e.g. Ollama) | — | ✅ (`provider: local`) |

Moons only runs each CLI. It never reads or changes the CLI's login. `moons logout <provider>` stops moons from using a provider and leaves the CLI logged in.

**OpenRouter** gives one API key for many vendors' models, free ones included:

```sh
moons login --api-key openrouter   # or set OPENROUTER_API_KEY
```

Then set `provider: openrouter` and `model: <vendor>/<model>`, for example `meta-llama/llama-3.3-70b-instruct:free`. OpenRouter is chat only (no MCP tools). It also works as a backup model, and `moons usage` shows its cost.

Per-provider notes: [API keys](docs/providers/api-keys.md), [Grok](docs/providers/grok.md), [opencode](docs/providers/opencode.md).

## Backup models

When a moon's model is out of credit, rate-limited, logged out or not answering, moons tries backup models in order before the reply starts:

```yaml
provider: opencode
model: opencode/deepseek-v4.1-flash-free
fallback:
  - model: ollama/qwen3:8b             # same provider, another model
  - provider: claude                   # another provider, its default model
  - provider: local                    # a local server
    endpoint: http://localhost:11434
    model: qwen3:8b
```

- Each backup is tried once per turn, and the chat says why it switched.
- The moon's budget, tools and limits stay the same.
- The status bar shows which model answered, and `moons usage --by model` splits the tokens by model.
- A moon can have at most 5 backups.

## Session memory

With [Basalto](https://github.com/atlana-ai-hq/atlana-basalto) installed, a moon can search past sessions through a scoped, read-only MCP server:

```yaml
memory:
  mode: isolated        # shared | isolated | off (omitted = off)
  namespace: moon-ui    # optional, only with isolated; default moon:<name>
  read_from: [shared]   # extra namespaces it may read
  retention_days: 30    # used by `basalto import moons` and `basalto purge`
```

- moons starts `basalto mcp --write <namespace> --read <namespace>[,read_from...]`. It goes through the same approval as other MCP servers, and the moon can't widen the scope.
- `isolated` writes to its own namespace and reads nothing else unless it's listed in `read_from`. `shared` writes to `shared`, the namespace IDEs use.
- `off`, or no `memory` block, starts no server, and `basalto import moons` skips the moon.
- `shared` can't be an isolated namespace, and a moon with memory can't name another server `basalto`.
- **Every provider gets memory.** Claude and Codex pass the server to the model, which calls `search` and `read` itself. The chat-only providers (API keys, local models, OpenRouter, opencode, agy and Grok CLIs) can't call tools. For them, Moons runs `basalto recall` with your message before each turn and adds the matching snippets, up to 800 tokens and labeled untrusted, to the system prompt. It uses the same approval and scope. A failure never stops the turn.
- **Brief:** a moon with `mode: shared` gets a short brief of recent work in its system prompt: last decisions, recent errors and sessions, up to 600 tokens. It comes from `basalto brief`, runs once per session and needs Basalto v0.1.0 or later. Isolated moons don't get one yet.
- `moons memory` shows each moon's mode, what it writes and reads, and how its model reads memory (`tools`, `recall` or `-`).

## Delegate work

A task is a fresh instance of a moon working in its own git worktree, on branch `moons/task-<id>`. Each turn is committed there, after a check for leaked secrets.

```
/delegate @moon-dev Add a dark mode toggle to the settings page
```

- The task shows under its moon in the sidebar, and its reports come back to the chat you delegated from.
- `/approve` merges a finished task into your checked-out branch. `/reject <text>` sends it back with what to change. `/cancel` keeps its branch; `/discard` deletes it.
- Every approval waits in one queue and is logged in `.moons/state/approvals.jsonl`. `moons --auto-approve` answers them all yes for that run only. It never forces a conflicting merge, and never lifts a watcher's pause.
- A report warns when another open task changes the same files. After two conflicts, `/resolve` starts a task on both sides merged, conflicts in place; approving it merges both.

**With an orchestrator.** Create a moon with `role: orchestrator` on a claude or openai subscription (`moons new`), then type `/goal <text>`:

1. It lists the moons that can do the work and proposes a numbered plan. `/approve`, `/edit` or `/reject <text>` answer it.
2. It delegates each step after your `/approve`. Steps that don't need each other can run at the same time. `/approve-rest` approves the goal's later steps.
3. Once a step's task is merged, it reads the report and writes the next step from it.
4. A step rejected or failed twice stops the goal until you `/resume <goal id>`. So does a goal whose tasks used its token budget (`/goal --budget 200k <text>`, or `tasks.goal_budget`): `/resume <goal id> --budget 400k` gives it more.
5. When no moon fits a step, it can propose a new one, which you create in the `/new` wizard. It can also add a read-only watcher, whose alerts on its tasks it handles. Only you resume a paused task.
6. A project may have several orchestrators: `/goal --to <name>` picks one (else `orchestrator.default`). An orchestrator can give a step to another one as a sub-goal, which that one plans and you approve.

See [Getting started](docs/getting-started.md) for the details.

## Commands

| Command | What it does |
| --- | --- |
| `moons` | Open the terminal app |
| `moons login [provider] [--json]` | Show and enable providers (exits 3 when none is connected) |
| `moons logout <provider>` | Stop using a provider |
| `moons new` | Create a moon with a wizard (`moons new -h` for the flags) |
| `moons validate [root] [--json]` | Check moon files |
| `moons init --team <file> [--dry-run] [--force] [--json]` | Write a whole team from one spec ([examples/team.yaml](examples/team.yaml)); all files or none |
| `moons doctor [--json]` | What is installed, which providers work, and the project's state (`no_git`, `no_moons`, `invalid`, `ready`) |
| `moons workspace validate\|doctor [--root dir] [--json]` | Check several repositories listed in one file ([workspace](docs/workspace.md)) |
| `moons workspace serve`, `delegate <project>/<moon> "…"`, `tasks …` | Run the moons of those repositories, hand out tasks and approve them by `project/id` |
| `moons workspace open` | One screen for all of them: what waits for you, and Enter opens the project there ([how](docs/workspace.md#see-everything-on-one-screen)) |
| `moons workspace goal start <file>` | Follow steps across repositories: each starts once the work it needs is merged ([how](docs/workspace.md#a-goal-across-repositories)) |
| `moons ls [--sources]` | List moons and where they come from |
| `moons search [words]` | Find shared moons and packs in [Constellations](https://github.com/atlana-ai-hq/constellations) |
| `moons add <source\|name>` | Install a moon, or a pack into a moon; it names the moon's role and access, and `--role` sets the role |
| `moons remove <moon>` | Remove what `add` installed |
| `moons publish <moon> --source github:…` | Print the Constellations entry for a moon (sends nothing) |
| `moons usage [--since 7d] [--by moon\|channel\|group\|model]` | Show tokens used |
| `moons memory [--json]` | Show each moon's Basalto memory and how its model reads it |
| `moons roles assign <moon> --stream <id>` | Give a worker its own git worktree (`roles status`, `roles release <moon>`) |
| `moons roles distribute [--dry-run]` | Start a plan's ready streams as tasks of the free workers, through `moons serve` (`/distribute` in the app) |
| `moons pause <moon>`, `moons resume <moon>` | Stop a moon until you resume it; a `role: watcher` moon makes moons do this when a secret leaks |
| `moons op list`, `moons op run <id> [--input json] [--allow cap,…] [--log file] [--json]` | Run a known operation without a model: look at Git (`git.summary`, `git.diff`), the project and its plan (`project.inventory`, `project.validate`, `plan.context`), run one declared script (`script.run`) or check Go code (`go.test`, `go.build`, `go.vet`) ([how it decides](docs/adr/0001-deterministic-operations.md)) |
| `moons op run run.read`, `moons op run report.bundle` | Read a saved run again, or sum several up and see whether the evidence is complete ([what is saved](docs/adr/0003-saved-runs.md)) |
| `moons op run context.manifest`, `moons op run <git.summary\|git.diff> --reuse` | A task's goal, limits, current evidence and what changed since last time; take Git's saved answer when nothing changed ([when](docs/adr/0004-reuse-and-context.md)) |
| `moons op enable go`, `moons op disable go` | Let this project use the Go pack; a person has to type yes in a terminal ([what it runs](docs/adr/0002-developer-packs.md)) |
| `moons serve` / `moons attach [user@host]` | Run moons on a server and attach to it, locally or over SSH; both ends need the same moons version |
| `moons --ui mission` | Open [Mission Control](docs/mission-control.md), a preview of a view of the whole team (also with `moons attach`) |
| `moons --auto-approve` | Answer every approval yes for this run (also with `moons serve`) |
| `moons tasks [--all] [--json]` | List delegated tasks; `show`, `log` and `prune` work without the app |
| `moons tasks approve\|reject\|cancel\|discard\|resume <id>` | Answer a task through the running `moons serve` |

Add `--lang pt-BR` to any command for Brazilian Portuguese. Run `moons help` for the full list.

### Chat commands

| Command | What it does |
| --- | --- |
| `/group "topic" @moon … #channel [--max-turns N]` | Open a group debate |
| `/extend [turns]` | Continue a group that reached its limit |
| `/close` | End a group |
| `/resume` | Resume a group that was open when you quit |
| `/summarize` | Retry a decision summary that failed |
| `/delegate @moon <prompt>` | Start a task on a new instance of a moon, in its own worktree |
| `/approve [task] [text]`, `/reject [task] <text>`, `/edit` | Answer what waits: a task's merge, a plan, a delegation, a proposed moon or group |
| `/ui [classic\|mission]` | Switch between the classic view and Mission Control |
| `/approve-rest` | Approve the orchestrator's delegation and the rest of its goal |
| `/cancel [task]`, `/discard [task]` | Stop a task (its branch stays), or delete a cancelled one |
| `/resolve [task] [@moon]` | Start a task that resolves a task's merge conflict |
| `/distribute [--dry-run]` | Start the plan's ready streams as tasks of the free workers |
| `/goal [--to <orchestrator>] [--budget <tokens>] <text>` | Give an orchestrator a goal; it proposes a plan |
| `/resume <goal id> [--budget <tokens>]` | Let a stopped goal go on |

## Keyboard shortcuts

| Key | Action |
| --- | --- |
| Enter | Send the prompt |
| Alt+Enter | New line |
| Esc | Cancel the moon's reply |
| Tab | Answer the permission or script question on screen: then `y` allows, `n` denies, Esc goes back |
| Ctrl+N / Ctrl+P, Alt+← / Alt+→ | Next / previous moon, channel or group |
| ← / → (empty prompt) | Next / previous moon, channel or group |
| ↑ / ↓ | Earlier prompts |
| `/approve` and a space | List the tasks it can take: ↑ / ↓ choose, Tab or Enter fill in the ID. Also `/reject`, `/resolve`, `/cancel`, `/discard` and `/resume` |
| PgUp / PgDn, mouse wheel | Scroll the chat |
| Ctrl+C | Quit |

The app captures the mouse for clicks and scrolling. To select text, hold Fn (macOS Terminal; Option on some versions), Option (iTerm2) or Shift (most other terminals) while you drag.

## Where things are kept

| What | Where |
| --- | --- |
| Moon files | `.moons/` (project) or `~/.config/atlana-moons/` (global) |
| Chats, channels, groups | `.moons/state/` (project) or `~/.local/share/atlana-moons/` |
| Log | `~/.local/state/atlana-moons/moons.log` |
| API keys | The OS keychain only |

Each moon keeps its own context window. When it passes `compact_at`, older turns are summarized and the chat shows a note.

## Documentation

- [Getting started](docs/getting-started.md) · [Primeiros passos](docs/getting-started.pt-BR.md)
- [Mission Control](docs/mission-control.md) · [em português](docs/mission-control.pt-BR.md): the view of the whole team, a preview
- [Workspace](docs/workspace.md) · [em português](docs/workspace.pt-BR.md): several repositories
- [Manual test](docs/manual-test.md): every feature, step by step
- [Providers](docs/providers/)
- [Examples](examples/)
- [Security policy](SECURITY.md)

## Contributing

Issues and pull requests are welcome. See [AGENTS.md](AGENTS.md) for how the project is built and tested, and [SECURITY.md](SECURITY.md) to report a vulnerability.

## License

[MIT](LICENSE)

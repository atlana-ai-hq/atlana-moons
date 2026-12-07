<p align="center"><img src="docs/assets/logo.png" alt="Moons logo" width="128" height="128"></p>

<h1 align="center">Moons</h1>
<p align="center"><sub>Part of <a href="https://github.com/atlana-ai-hq"><img src="https://raw.githubusercontent.com/atlana-ai-hq/.github/main/brand/favicon.svg" width="14" height="14" alt=""> Atlana</a></sub></p>

**AI agents that work together in your terminal.** A team of AI agents (**moons**) with their own goals, context, skills, MCP tools and scripts work together through **channels** and **groups**, and leave you a decision summary. Moons use the Claude, Grok, Gemini (through Antigravity) and opencode logins you already have, or API keys.

> Status: **MVP** complete (US-1 to US-9). Tested live with Claude, Grok, Gemini (Antigravity) and opencode.

[Website](https://atlana-website.vercel.app/moons) · [Getting started](docs/getting-started.md) · [Manual test](docs/manual-test.md)

## Install

**Binary.** Download the archive for your system from the [latest release](https://github.com/atlana-ai-hq/atlana-moons/releases/latest) (macOS, Linux and Windows; check it against `checksums.txt`), then put `moons` on your `PATH`:

```sh
# macOS on Apple silicon; swap darwin_arm64 for darwin_amd64, linux_amd64 or linux_arm64
curl -fsSL https://github.com/atlana-ai-hq/atlana-moons/releases/latest/download/moons_0.1.0_darwin_arm64.tar.gz | tar xz
sudo mv moons_0.1.0_darwin_arm64/moons /usr/local/bin/
moons --version
```

**With Go** (1.27 or later):

```sh
go install github.com/atlana-ai-hq/atlana-moons/cmd/moons@latest
```

You also need at least one provider: the official CLI of a subscription you already have (logged in), or an API key (see below). API keys are kept in your system keychain.

## Providers

| Provider | Subscription (official CLI) | API key |
| --- | --- | --- |
| Claude | `claude` ✅ | planned |
| Grok | `grok` ✅ | planned |
| Gemini | `agy` (Antigravity CLI) ✅ | not tested live |
| opencode | `opencode` ✅ | — |

moons never touches a CLI's login: it only runs the CLI.

**OpenRouter** gives one API key for many vendors' models, free ones included. Run `moons login --api-key openrouter` (or set `OPENROUTER_API_KEY`), then use `provider: openrouter` with `model: <vendor>/<model>`, for example `meta-llama/llama-3.3-70b-instruct:free`. It is chat only (no MCP tools), works as a backup model, and `moons usage` shows its cost.

New here? Start with [docs/getting-started.md](docs/getting-started.md).

## Moons

A moon is a folder with a `moon.yaml`. Moons live in `./.moons/` (project) or `~/.config/atlana-moons/` (global); a project moon replaces a global one with the same name.

```
.moons/
  moons.yaml                     channels and defaults
  moons/moon-a-ui/moon.yaml      provider, model, context, goals, skills, MCP tools, scripts, channels, budget
  moons/moon-a-ui/skills/…/SKILL.md
  moons/moon-a-ui/scripts/…
```

See [examples/](examples/) for two complete moons.

### Backup models

When a moon's model is out of credit, rate-limited, logged out or not answering, moons can try backup models, in order, before the reply starts:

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

Each backup is tried once per turn, and the chat says why it switched. The moon's budget, tools and limits stay the same. The status bar shows the backup that answered, and `moons usage --by model` splits the tokens by model. At most 5 backups.

## Usage

```bash
go run ./cmd/moons                # open the TUI with the moons in ./.moons and ~/.config/atlana-moons
go run ./cmd/moons login          # show which providers moons can use
go run ./cmd/moons login --json
go run ./cmd/moons logout claude  # stop moons from using Claude (the CLI's login is kept)
go run ./cmd/moons validate examples # check moon files (exit 2 if invalid)
go run ./cmd/moons ls              # list moons from ./.moons and ~/.config/atlana-moons
go run ./cmd/moons new              # create a moon with the wizard
go run ./cmd/moons new hello --provider claude --purpose "A first moon to try." --task "Say hello"
                                   # the same without the wizard (moons new -h lists the flags)
go run ./cmd/moons --lang pt-BR login
```

`moons login` exits 3 when no provider is connected.

`moons new <name>` takes the same flags as `atlana new moon` and writes the same `moon.yaml`: `--provider`, `--purpose` and at least one `--task` are required; `--auth`, `--endpoint` (only for `local`), `--model`, `--fallback provider[/model]` (repeat for more), `--channel`, `--budget`, `--max-tokens`, `--force`, `--global` and `--json` are optional. Nothing is written when an answer is wrong.

If you use atlana, `atlana moons …` runs moons with the same arguments (atlana v0.1.14 or later), for example `atlana moons usage`.

## In the TUI

| Key | Action |
| --- | --- |
| Enter | send the prompt |
| Alt+Enter | new line |
| Esc | cancel the moon's reply |
| ← / → (empty prompt), Alt+← / Alt+→, Ctrl+N / Ctrl+P | previous / next moon, channel or group |
| Click in the sidebar | select that moon, channel or group |
| ↑ / ↓ | bring back earlier prompts (on the prompt's first / last line) |
| PgUp / PgDn, mouse wheel | scroll the chat |
| Ctrl+C | quit |

The mouse is captured for clicks and the wheel; to select text with the mouse, hold Option (macOS Terminal, iTerm2) or Shift (most other terminals).

Each moon keeps its own context window: when it passes `compact_at`, older turns are summarized and the chat shows a note. Logs: `~/.local/state/atlana-moons/moons.log`.

## Development

See [AGENTS.md](AGENTS.md).

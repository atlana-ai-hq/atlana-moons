# atlana-moons

A terminal app where a team of AI agents (**moons**) with their own goals, context, skills, MCP tools and scripts work together through **channels** and **groups**.

> Status: early development (MVP: US-1 and US-3 done).

## Providers

| Provider | Subscription (official CLI) | API key |
| --- | --- | --- |
| Claude | `claude` ✅ | planned |
| Grok | planned | planned |
| opencode | planned | — |

moons never touches a CLI's login: it only runs the CLI.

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

## Usage

```bash
go run ./cmd/moons login          # show which providers moons can use
go run ./cmd/moons login --json
go run ./cmd/moons logout claude  # stop moons from using Claude (the CLI's login is kept)
go run ./cmd/moons validate examples # check moon files (exit 2 if invalid)
go run ./cmd/moons ls              # list moons from ./.moons and ~/.config/atlana-moons
go run ./cmd/moons --lang pt-BR login
```

`moons login` exits 3 when no provider is connected.

## Development

See [AGENTS.md](AGENTS.md).

# atlana-moons

A terminal app where a team of AI agents (**moons**) with their own goals, context, skills, MCP tools and scripts work together through **channels** and **groups**.

> Status: early development (MVP, story US-1).

## Providers

| Provider | Subscription (official CLI) | API key |
| --- | --- | --- |
| Claude | `claude` ✅ | planned |
| Grok | planned | planned |
| opencode | planned | — |

moons never touches a CLI's login: it only runs the CLI.

## Usage

```bash
go run ./cmd/moons login          # show which providers moons can use
go run ./cmd/moons login --json
go run ./cmd/moons logout claude  # stop moons from using Claude (the CLI's login is kept)
go run ./cmd/moons --lang pt-BR login
```

`moons login` exits 3 when no provider is connected.

## Development

See [AGENTS.md](AGENTS.md).

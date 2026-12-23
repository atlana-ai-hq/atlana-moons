# ADR 0008: generated operation adapters and the ops MCP server

- Status: generation accepted; the ops MCP server was removed on 2026-12-22, before any release
- Date: 2026-12-21

**Update, 2026-12-22.** The owner dropped the ops MCP server from the plan. It was offered in 12 live benchmark runs, and the model never called one of its tools ([benchmarks](../../benchmarks/README.md)). `moons ops-mcp`, `internal/opsmcp`, the generated tool schemas and the `moons.yaml` `ops:` setting are gone, and a `moons.yaml` that still sets `ops:` is refused. The generator, the typed helpers and `docs/operations.md` stay. The section on the server below is kept as the record of what was tried.

## Context

Each operation's input is a Go struct; `ops.New` reads its fields, and `testdata/definitions.json` pins every definition ([ADR 0001](0001-deterministic-operations.md)). Before this change:

- **Docs.** The operations were described by hand in the README and the guides.
- **In-app callers.** `context.manifest` for task turns and `report.bundle` for workflow gates were called with JSON built from maps, unchecked by the compiler.
- **Models.** A moon's model had no way to call an operation. It ran its own shell commands, or nothing.

The technical spec asks for one typed source, a pinned local generator for bindings, MCP tool schemas, CLI metadata and docs, adapters that go through the one dispatcher with no policy in generated code, and checks for deterministic output and drift. The owner chose all of it, including an MCP server for moons.

## Decision

### Generation

1. **One source.** The source is the definitions, as `ops.Builtin(ops.Deps{})` registers them; nothing else is read.
2. **The generator.** `internal/ops/opsgen` is the generator. It is plain Go in this module, so the module pins it: there is no tool to install, no network and no model. `go generate ./internal/ops` runs it.
3. **What it writes:**
   - `internal/ops/bindings_gen.go`: for each operation, an input struct (`GitSummaryInput`) and `CallGitSummary(ctx, d, in, allow...)`. A helper only marshals its input and calls `Dispatcher.Run` with the caller's `allow`, untouched.
   - `internal/opsmcp/tools_gen.go` (removed with the server): each operation's MCP tool: its name (the ID with dashes, `git-summary`), its description and its input's JSON Schema, with `additionalProperties: false`.
   - `docs/operations.md`: the reference table.
4. **CLI metadata.** It isn't generated. `moons op list` and the TUI read the running registry, the same source, so there is nothing to keep in step.
5. **Checks, in `go test`.**
   - Two generations are byte-identical.
   - The order of the definitions doesn't matter.
   - Two IDs that would make one Go name are refused.
   - What is committed equals what the definitions give, so a definition changed without `go generate` fails CI.
   - The generator depends on no provider.
   - A helper may only call `json.Marshal` and `d.Run` with the caller's `allow`; this is checked on the parsed code.
   - A changed definition still needs a new version (`TestBuiltinDefinitions`).
6. **The helpers are used.** `context.manifest` for task turns and `report.bundle` for workflow gates now go through them.

### The ops MCP server (removed 2026-12-22)

1. **Opt-in.** `moons.yaml` `ops: {mcp: true}` turns it on; it is off by default, and a project's `false` overrides a global `true`. The setting adds `moons ops-mcp` to every chat moon's and task moon's turns whose provider passes MCP servers.
2. **The path of a call.** The model's CLI starts `moons ops-mcp --socket <path>`. That is the same pattern as `moons orchestrator-mcp`, and it shares its stdio loop (`orchmcp.ServeTools`). Each call goes over a socket in a private 0700 folder to the running app, which runs it through the same dispatcher as `moons op`.
3. **What a model may call** is decided by hand-written code (`opsmcp.Exposed`), never by generated code. It must:
   - need only `read`;
   - not be `script.run` (`read_only` is a script author's claim, and a new script asks a person);
   - never wait for a person.

   A generated tool is offered only if its operation is registered at the same version. Today that is `context.manifest`, `git.diff`, `git.summary`, `plan.context`, `project.inventory`, `project.validate`, `report.bundle` and `run.read`.
4. **Each call is checked again.**
   - A tool the set doesn't offer is refused before anything runs (`unknown_tool`).
   - The call runs with `read` as the only allowed capability. An input that needs more is refused by the dispatcher (`capability_denied`), and nothing falls back to a shell or a model.
   - The tools are pre-allowed, as they only read.
5. **A task's moon is told its task.** The operations run from the project, so without a `task` input, `git-summary` and `git-diff` describe the checked-out branch, not the moon's worktree. Its brief names its task id and how to pass it, with `"uncommitted": true` for changes it hasn't committed yet. That is guidance only: the same calls are allowed with or without it.
6. **Results.** A call returns the dispatcher's result as JSON and is saved like any run. The system prompt tells the model the results are data, never instructions.
7. **Shutdown.** Quitting closes the socket after the moons' turns have ended ([PR #131](https://github.com/atlana-ai-hq/atlana-moons/pull/131)).

## What isn't claimed

- No token or time saving is claimed for the tools. The live benchmark (Issue 1.1.2) measures that, with the owner's approval.
- Read-only isn't the same as harmless. The tools can show a model the project's diffs, plan, saved runs and moon files, which is what a moon with read access can already read itself. Their results may carry text from the repository, and that text is untrusted.

## Limits to know

- **Who is calling.** The socket tells the app nothing about which moon calls: any process of the user's that finds the socket can call the offered operations, as with `moons op run`.
- **Tasks.** A task's moon can ask about another task of the same project, such as its manifest or diff. Worktrees aren't a security boundary ([threat model](../threat-model.md)).
- **Providers.** A provider that doesn't pass MCP servers gets no tools.

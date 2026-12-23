# ADR 0002: developer operations and the Go pack

- Status: proposed, for review with US-2 of the deterministic-first plan
- Date: 2026-12-19
- Builds on: [ADR 0001](0001-deterministic-operations.md)

## Context

Checking a change takes a model many turns: `git status`, `git diff`, `go test`, reading the output, running the failed test again. Code can do all of that in a few calls and return a small, exact result. Two things make it delicate. A repository can make `git` run programs, and `go test` runs whatever code is in the project, including code an agent has just written.

## Decision

1. `internal/gitinspect` is the one read-only view of a repository. It follows the contract of the Mission Control plan (plan PR #4), so its TUI and MCP server can use it later. It doesn't merge, and `internal/worktree` keeps every Git write.
2. Four operations only read: `git.summary`, `git.diff`, `project.inventory` and `plan.context`.
3. A **pack** is a set of operations that run the project's code through a toolchain. The first is `go`: `go.test`, `go.build` and `go.vet`.
4. A pack is off until a person types yes to `moons op enable <pack>` in a terminal, once per project. The approval is stored where script approvals are, outside the project. It covers the pack's definitions, its commands and the content of the toolchain's program (the `go` file), so a change to any of them turns the pack off.
5. Each call still says what it allows: `--allow build` for `go.build` and `go.vet`, `--allow test,network` for `go.test`. moons can't keep a test off the network, so it refuses to start without that permission instead of claiming it is blocked.
6. Packs are Go code inside moons. No pack is loaded from a file, so there is no pack format and no third-party pack to trust. Other languages start as [declared scripts](#another-language).

As with US-1, ecosystem US-2 (Moons execution safety) hasn't landed. The owner started this story anyway. It changes no merge, task state or recovery code, and US-4 still waits for that story.

## Git: what is turned off

A repository's config, attributes and hooks can make ordinary Git commands run programs or write. The inspector:

- turns off hooks, fsmonitor, external diffs, text conversion and credential helpers;
- turns off content filters defined in the repository's own config, and lists them in `filters_off`. Files they cover may then look changed. Filters in the user's own config, such as git-lfs, stay on;
- allows no transport and no lazy fetch, takes no lock and doesn't refresh the index;
- passes `PATH`, `HOME` and `XDG_CONFIG_HOME` only;
- takes a full commit SHA or an existing local branch, never a revision expression. A path must be one of the changed files.

`head` makes an operation refuse (`stale_snapshot`) when the commit isn't the one the caller reviewed.

## What a result says

The envelope of ADR 0001 gains optional fields; the version stays 1.

| Field | Meaning |
| --- | --- |
| `task_id` | the task it was about |
| `snapshot` | repository ID, commit, whether files differ from it, and `state`, a digest of the commit and the changed files' sizes and times |
| `counts` | tests passed, failed, skipped and unfinished, subtests included; absent when no test ran |
| `diagnostics` | at most 50 problems with package, test, file, line and message |
| `log` | size of the raw output. The text isn't in the JSON; `--log <file>` writes it |

`snapshot.state` tells two states apart on one machine. It isn't a digest of content, so don't use it as a cache key.

### When tests count as passed

`go.test` is a `success` only if Go exited 0, its report is complete, at least one test passed, none was skipped and the project's files didn't change meanwhile. Otherwise:

| Case | Result |
| --- | --- |
| a test failed | `failed`, `tests_failed`, with `output.rerun`: the input that runs only those tests |
| a package doesn't compile | `failed`, `build_failed` |
| tests were skipped | `unknown`, `tests_skipped`; `allow_skips` accepts them, and they are still counted |
| no test ran | `unknown`, `no_tests` or `no_packages` |
| the report is cut or unreadable | `unknown`, `tests_incomplete` |
| files changed during the run | `unknown`, `snapshot_changed` |
| the Go version or a module is missing | `blocked`, `toolchain_unsupported` or `missing_dependency` |

Go runs with `GOPROXY=off`, `GOTOOLCHAIN=local` and its own `GOFLAGS`, whatever the user's `go env -w` says. It gets the variables a script gets, plus where Go's caches are. Results from Go's test cache aren't used.

## Another language

A language becomes a pack when someone needs it and can show it on a real project. It has to provide:

1. Operations with a typed input. No field may carry a command, a flag, a folder outside the project or a variable.
2. The program, its exact arguments, its environment, its time and output limits, and the platforms it works on.
3. The capabilities of each operation. Whatever runs project code needs `test` or `build`, and `network` too unless something really blocks it.
4. A parser for the tool's machine-readable report that fills `counts` and `diagnostics`. When the report is missing, cut or says nothing ran, the status is `unknown`.
5. No downloads: a missing dependency or toolchain is `blocked`.
6. Tests on a real disposable project: passing, failing, skipped, not compiling, wrong toolchain, timeout, cancel, refused permission, and a tool that prints garbage.

Until then, declare a script and run it with `script.run`. It has its own approval, but no counts: only its exit code and output.

```yaml
scripts:
  - {name: check-elixir, run: "sh -c 'mix test && mix format --check-formatted'", timeout_s: 300}
  - {name: check-rust, run: "sh -c 'cargo test --offline && cargo clippy --offline'", timeout_s: 300}
```

These two are examples and haven't been run. Candidates for the parsers are ExUnit formatters and `cargo test`'s text output, since its JSON format isn't stable; check both again before building on them.

## Limits to know

- An approved pack isn't a sandbox. Tests run as the user: they can read and change files and use the network.
- The approval covers the `go` file, not the rest of the Go installation, the module cache or the C compiler cgo calls.
- Code under test can lie. A test binary can print false results or exit 0 early from `TestMain`. moons reports what Go reported.
- An agent that controls a terminal could type the yes. moons can't tell it from a person.
- A patch over 4 MiB is cut, and `complete` is false. Read that one with Git.
- Redaction knows the watcher's high-confidence key shapes only. A diff can show other private data, so don't send one to a model without thought.
- Results are saved in the project for a while ([ADR 0003](0003-saved-runs.md)), patches and test output included.
- Tested on macOS and Linux. Windows isn't.

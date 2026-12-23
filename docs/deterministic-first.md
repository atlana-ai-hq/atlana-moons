# Deterministic first: using, adopting and rolling back

Since v0.11.0, moons runs known work without a model: checks, Git and plan lookups, evidence and workflows. This page shows how to use that work from the command line, how to start the Go pack, what changes when you update, how to go back, and what has to be true before moons is trusted with real work again.

## Run checks without a model

`moons op` runs one known operation from a terminal. It calls no provider, needs no login and spends nothing. [operations.md](operations.md) lists every operation, its input and its limits.

```sh
moons op list                      # what can run
moons op run git.summary           # the branch, its commits and changed files
moons op run git.diff              # what changed, file by file
moons op run project.validate      # check the moon files
```

- **Input.** Use `--input '{"task":"t_…"}'` to point an operation at a task's branch instead of the checked-out one.
- **Saved runs.** Each result is saved under `.moons/state/runs/` (`saved as op_…`), which Git ignores, and kept for up to 14 days.
- **Exit code:**
  - `0` when the operation succeeded;
  - `1` when it ran but failed, or its evidence is incomplete (`unknown`);
  - `2` when it didn't run: blocked, denied or bad input.

  A script can trust a `0` only.

To read saved runs again, or to ask whether they add up:

```sh
moons op run run.read --input '{"run":"op_…"}'
moons op run report.bundle --input '{"runs":"op_… op_…"}'
```

`report.bundle` says `complete: false`, and exits `1`, when a run is missing, failed, was cut, or is about other files than the ones there now. It never treats missing evidence as a success.

## The Go pack

The Go pack runs `go test`, `go build` and `go vet` for you and returns structured results: counts, and each failure with its file and line. It runs only in projects where a person has turned it on:

```sh
moons op enable go       # in a terminal: it shows what it will run and asks you to type yes
moons op run go.test --allow test,network
moons op run go.build --allow build
moons op run go.vet --allow build
```

- **Turning it on.** There's no flag that turns the pack on. Until a person has run `moons op enable go`, `go.test` is blocked with `pack_not_enabled`. It is blocked again when the pack or your Go version changes, so updating Go means enabling it once more.
- **Capabilities.** `--allow` lists what the call may do, and nothing is implied. `go.test` needs `test` and `network` (Go may download modules); without them it is denied before anything runs.
- **Test results.** A run whose results aren't complete reports `unknown`, never a pass: for example a test that never finished, or output that was cut. Skipped tests count as unknown unless you pass `"allow_skips": true`.
- **Turning it off.** `moons op disable go`.

How the pack works, and the contract for other languages, is in [ADR 0002](adr/0002-developer-packs.md).

## Turn on the rest, one setting at a time

Apart from the rate-limit stop (see [Updating from v0.10.0](#updating-from-v0100)), everything that changes how moons runs with a model is off until `moons.yaml` turns it on. Turn on one setting at a time, so you can tell what each one changed.

| Setting | What it does | Guide |
| --- | --- | --- |
| `.moons/workflows/<name>.yaml` | Runs operations, tasks and your approvals in a fixed order | [Run steps in order](getting-started.md#run-steps-in-order-with-a-workflow) |
| `budget:` and `tasks.task_budget` | Checks the caps before each model call, as soft limits | [Cap what the project spends](getting-started.md#cap-what-the-project-spends) |
| `tasks.context: manifest` | Sends a task's records in place of its older replies on follow-up turns | [Shorten a task's follow-up turns](getting-started.md#shorten-a-tasks-follow-up-turns) |

No token saving is claimed for `tasks.context` until a measured comparison exists ([benchmarks](../benchmarks/README.md)).

## Updating from v0.10.0

- **Almost nothing changes until you turn it on.** Your moon files and `moons.yaml` keep working as they are, and `moon.yaml` didn't change. One thing is on by default: after 2 rate-limited calls in a row, moons makes no call until you type `/budget project resume` (`budget.rate_limit_trips` changes the count). Every call is also counted in `.moons/state/budget.json`.
- **Both ends of `moons attach` must match.** The session protocol is now v12; an older client or server is refused with a message saying which side to upgrade.
- **New folders under `.moons/state/`.** `runs/`, `budget.json` and `workflows/` appear as they're used. They're never committed.

## Going back

To turn one feature off, remove its setting from `moons.yaml`. Restart `moons` or `moons serve` after changing `tasks.context`: a session reads them when it starts. Turn the Go pack off with `moons op disable go`.

To go back to v0.10.0:

1. Stop every `moons` and `moons serve` of the project.
2. Remove these keys from every `moons.yaml`, project and global: `budget`, `tasks.context` and `tasks.task_budget`. v0.10.0 refuses a file with any of them. It was checked against a v0.10.0 build: it reports `additional properties … not allowed`.
3. Leave `.moons/workflows/` and `.moons/state/` as they are: v0.10.0 doesn't read them, and validates the project with them in place. A newer moons picks them up again after an upgrade.
4. Run `moons validate` with the older binary before starting it.

## Before trusting moons with real work again

The owner decides when moons is used on real work again ("dogfood"). Before that, each of these should be true, with a link to the evidence:

- [ ] **No model on the deterministic path.** The deterministic-only scenario makes no provider call (`TestOpBenchmarkScenario`, `TestOpPackScenario`).
- [ ] **Measured, not assumed.** The paired live runs of the mixed scenario are recorded in [benchmarks/results](../benchmarks/results/), with every single run, the medians and ranges, the versions, and any usage that wasn't reported.
- [ ] **Quality parity.** The deterministic setup passes the same acceptance tests as the baseline, with no weakened test.
- [ ] **Targets.** The benchmark protocol's targets are met, or the owner has deferred the rollout in writing. A missed target isn't redefined.
- [ ] **Safety.** No security regression: the tests named in [the threat model](threat-model.md) pass, and recovery after a restart (ADR 0005, ADR 0006) still holds.
- [ ] **Ways back.** Each feature can be turned off by a setting, and the v0.10.0 rollback above works.
- [ ] **The owner's yes.** The owner approves a live dogfood explicitly. Nothing in moons starts one.

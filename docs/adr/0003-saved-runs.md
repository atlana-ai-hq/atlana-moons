# ADR 0003: saved runs and report.bundle

- Status: proposed, for review with US-3 (Issue 1.1.1) of the deterministic-first plan
- Date: 2026-12-20
- Builds on: [ADR 0001](0001-deterministic-operations.md), [ADR 0002](0002-developer-packs.md)

## Context

An operation's result is gone once it is printed. To review a task, someone runs the checks again or trusts what an agent wrote about them, and a long log has to be pasted whole into a conversation. The plan asks for small results that point to evidence kept elsewhere, and its pack list has `report.bundle`, which no issue covered. The owner chose to build it with this issue.

## Decision

1. The dispatcher saves every run of a known operation, refused ones included. The result then has `artifacts`, with the run's ID. When saving fails, the result is the same and `not_saved` says why.
2. A run is one file, `.moons/state/runs/<run id>.json`, readable only by the user: the input, the result and the raw output. Known secret shapes are cut out first.
3. Each file is sealed with the key that seals approvals, which lives outside the project. The seal covers the ID, the time and the project, so a file that was edited, renamed or copied from another project is refused.
4. `run.read` pages through a saved result, or its raw output with `log`. It takes a run ID, never a path.
5. `report.bundle` sums up 1 to 20 runs. It reads saved runs and Git's state only, and runs no check itself.
6. The folder has its own `.gitignore`. Otherwise saving a run would change the state the run is about, and a task's commit would include it.

Runs of `run.read` and `report.bundle` aren't saved: they only repeat what is there.

## What is kept

The oldest runs go first, when a new one is saved: after 14 days, beyond 200 runs, or beyond 64 MiB. A run past 14 days no longer counts, even if its file is still there. A removed run reads as `run_not_found`, the same as one that never was.

## What a bundle says

`require` names operations that must be among the runs. `head` makes it refuse when the commit isn't the one the caller reviewed.

| Status | When |
| --- | --- |
| `success` | every run succeeded, is whole and is about the files as they are now, and nothing required is missing |
| `failed`, `checks_failed` | a run about the current files failed. `complete` still says whether anything else is unknown |
| `unknown`, `evidence_incomplete` | nothing is known to fail, and something isn't known |

`blockers` lists the failures first, then what is unknown:

| Code | Meaning |
| --- | --- |
| `run_not_found`, `run_expired`, `run_invalid` | there is no such run, it is too old, or it was changed |
| `run_missing` | a required operation has no full run here |
| `stale_snapshot`, `other_scope`, `other_definition` | it is about other files, another task, or was made by another version of the operation |
| `no_snapshot` | it doesn't say which files it saw, such as `script.run` |
| `evidence_cut` | the result or the raw output was cut when it was saved |
| any other | the run's own reason, such as `tests_skipped` or `timed_out` |

A Go run limited to some tests, packages or a module, or one that accepted skips, is `narrowed`. It counts for what it covers and doesn't satisfy `require`.

The output is at most 16 KiB, about 4,000 tokens by estimate. When the blockers don't all fit, `total_blockers` has the real number and `truncated` is true.

## Limits to know

- A bundle knows only the runs it is given. A caller can leave out a failed run of the same check; use fresh runs for a decision.
- The seal stops edits made in the project. An agent that runs as the user without a sandbox can read the key and forge one.
- Saved output can hold private code and test data. Redaction knows the watcher's high-confidence key shapes only.
- For uncommitted files, "the same state" compares sizes and times, not content.
- `script.run` has no snapshot, so a bundle with one is never complete.
- A saved run is evidence, not a cache: nothing skips a check because of one. Caching and context deltas are Issue 1.1.2.
- Moving the project folder makes its saved runs unreadable.

# ADR 0004: reused results and the context manifest

- Status: proposed, for review with US-3 (Issue 1.1.2) of the deterministic-first plan
- Date: 2026-12-21
- Builds on: [ADR 0003](0003-saved-runs.md)

## Context

An agent asks for the same `git.summary` many times in a task, and each answer goes into its context again. After a break, it rebuilds what it knew by replaying its chat. The plan asks for two things: reuse a result only when it is certainly still true, and describe a task's state from records, sending only what changed.

The owner chose: reuse only for read-only Git, only when the caller asks; and the manifest as an operation that sends nothing to a model.

## Decision

1. `--reuse` (`Request.Reuse`) lets a saved result stand for a new run. The answer says `reuse.hit`, the run it came from, or why it couldn't (`reuse.why`). Without the flag, nothing changes.
2. Only `git.summary` and `git.diff` can be reused. `project.inventory` reads global moons and the Go pack's approval, which Git doesn't see; the Go pack runs code; scripts and the plan folder can change without a trace.
3. The key covers everything the answer depends on: the operation's definition, the input as sent, the repository, commit and files' state, the branch and its upstream counts, Git's program, version, config in every scope and `info/attributes`, and for a task its record, base, worktree and the project's commit. For `git.diff`, a named base is resolved to its commit.
4. Uncommitted files are never reused: their state is only sizes and times. Only a success saved for exactly the state of its key is kept for reuse, and only for 24 hours.
5. A reused result is saved as its own run that names the original. `report.bundle` lists it as `reused_result` and never counts it, so a gate always needs a fresh run.
6. `context.manifest` takes a task and returns, from moons' records alone: its goal (cut at 4 KiB, said so), status, branch and base; its moon's role, access and scripts, and whether the Go pack is on, with a digest of these limits; the saved runs about the files as they are now; and `missing`, which names what it can't say: no current `git.diff` (and `go.test`, `go.vet` with the Go pack), no worktree, no moon file, a cut goal.
7. With `since`, the run of an earlier manifest of the same task, it adds `delta`: the commits and files that changed, the earlier status, whether the goal or the limits changed, and which runs are new or no longer current. When the earlier manifest can't be read, there is no delta and `missing` says to use the whole manifest.

Neither changes what a moon sends to its model. Using the manifest in moon turns waits for a later story and live runs.

## Why these choices

The cache is opt-in and narrow because a wrong reuse is silent: the answer looks right. The key is checked by tests that change each part in turn, and by deliberate breaks of the code that leave a part out.

The manifest reads no chat, so the same records give the same manifest in any process, after a restart or a provider reconnect.

## Limits to know

- Reuse saves little time for `git.summary`: making the key runs most of what it runs. The gain is for `git.diff` patches, and the `reuse.from` provenance.
- The manifest lists saved runs; it doesn't run anything. It knows the task's record, not what the moon has in its context.
- `delta` can't list uncommitted changes: it says `git.diff` shows them.
- A goal or limit change is reported as changed, not as the difference.

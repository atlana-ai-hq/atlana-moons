# ADR 0014: running the projects of a workspace

- Status: accepted (US-55)
- Date: 2027-01-02

## Context

[ADR 0013](0013-workspace.md) says how a workspace finds its repositories and which lock protects each one. This one says how their moons run, and how a person hands out and approves work in several repositories without hitting the wrong one.

## Decision

### One process per project

1. `moons workspace serve` starts today's `moons serve`, once for each project that can be used and has moons of its own. They share no memory: a mixed-up folder, budget or approval isn't possible, and a crash stays in one project.
2. The process that serves a project takes the repository's lock alone. So a crash frees exactly that project, and there is nothing to clean up.
3. Each process stops when its standard input closes. The system closes it when `workspace serve` ends in any way, also when it was killed.
4. A project that is refused, busy or without moons is left out with a reason, and the others start. Nothing is restarted by itself. Running `workspace serve` again starts only what is missing.
5. A second sign is used for moons versions that don't know the lock: a server on the project's socket, or someone else on `goals.lock` when the project has an orchestrator.

### Names

6. `project/moon` and `project/task`. A name without a project is refused, even when only one fits: that could change with the next line added to the file.
7. `delegate` and the task commands talk to the project's own server, over the same socket and protocol as `moons attach`. They refuse a server that no workspace started.

### Approving

8. `tasks show` prints what would be merged and where. It also keeps that commit and target in a private file, outside the repository. `tasks approve` needs `--commit`, compares it with that file, and sends both to the merge, which already refuses a commit or target that moved.
9. So the command stays short, and nothing can be approved that wasn't shown. After one approval the branch has moved, so the next one in that project needs a new `show`.
10. `moons tasks approve`, without a workspace, stays as it was.

### Before each write

11. The holder checks that the lock file is the one it locked, that the folder and its Git folder are the same ones, and that the repository ID and `origin` are those it started with. It happens inside the one function that runs Git for worktrees and merges: every command that isn't on a short list of reads is a write, so a new one can't skip it. Pushes for a PR are checked too.
12. Every two seconds the part without Git is checked as well. When it fails, that project's server stops, so a moon doesn't go on working for a project that was lost.
13. Stopping our own unfinished merge isn't held back: it puts the checkout back as it was.

## Limits

- Separate processes aren't a sandbox. A moon with `write` access has the person's rights, in every folder.
- All projects use the same provider logins, and several can spend tokens at the same time. Budgets are per project; there is no total.
- Between a check and the write after it, someone can still change the repository. The merge's own checks, and Git's, are the last line.
- Goals and dependencies across projects, one screen for all of them and a shared memory are later stories (US-56 to US-58).

## Alternatives

- **One process for all projects:** lighter, but the folder is used in many places, and one mistake there would write in the wrong repository.
- **Approving whatever a task offers at that moment,** as `moons tasks approve` does: too easy to get wrong with several projects.
- **The target in the command too** (`--into main@9f8e7d6`): the same protection with more to copy.

# ADR 0015: a goal across the repositories of a workspace

- Status: accepted (US-56)
- Date: 2027-01-02

## Context

[ADR 0014](0014-workspace-projects.md) runs the moons of several repositories and lets a person hand out tasks one by one. Work often has an order: one repository changes a contract, another uses it. Someone had to watch the first merge and then type the second task. An orchestrator plans goals inside one project only.

## Decision

### Who plans

1. A person writes the steps in a file, or has any assistant draft it, and confirms them: `goal start` prints every step with its whole prompt. moons only follows the file. No model sees or plans all repositories.
2. A step is a task of one worker in one project. An orchestrator isn't accepted: its plans and delegations are answered in the app of its project, so its steps would wait where nobody looks. (Since [ADR 0016](0016-workspace-screen.md) they are seen, and [ADR 0017](0017-workspace-orchestrators.md) accepts them.)
3. The confirmed steps are copied to moons' private state folder. Editing the file changes nothing, and nothing is written in the workspace folder or the repositories.

### When a step starts

4. `moons workspace serve` looks every second and starts what is ready. The person confirmed the steps, and every merge still waits for them.
5. Where a step stands isn't stored. It is read each time from the step's task and from Git. A needed step counts only when its task was approved, made a merge commit, and its branch still has that commit. With `tag`, that local tag has to contain it too. What a report says is never used for this.
6. An approved task that changed nothing isn't a merge, so a step that needs it waits.
7. The next prompt gets the commits and reports of the needed steps. Reports are wrapped as untrusted, as an orchestrator gets them, and cut to fit.

### Never twice

8. moons chooses the task's ID and saves it in the goal before it asks the project to start that task (`task_start`). A project refuses an ID it has.
9. If moons died in between, the next look finds the task and follows it, or doesn't find it. Then the step stops and asks the person: trying again could pay for the work twice.
10. One lock per workspace covers a look and the starts that follow from it, so two `workspace serve`, or a `cancel` at that moment, take turns.

### Budget

11. A goal's budget is a soft cap, as elsewhere ([ADR 0006](0006-workflows-and-budgets.md)): past it no step starts, and a running one finishes. Each task is counted once, also the earlier tries of a step. When a task's count can't be read, no step starts.

## Limits

- A revert commit leaves the merge in the history, so it isn't noticed. Steps that started before a merge was taken out go on; `goal` shows the merge as undone.
- There is no undo across repositories. Each merge is its own.
- A merged change may need a release before another repository can use it. Only the person can know that, and say it with `tag`.
- The wrapper around a report lowers the risk that it gives orders to the next moon. It doesn't remove it. Each merge is still reviewed.
- Tasks a person starts by hand for a step, such as one that resolves a conflict, aren't in the goal's count. Neither is what a task used in the last second before it was discarded inside the app.

## Alternatives

- **An AI lead over all projects:** it would read reports from every repository and spend tokens to do what a short file says. It can come later and write this same file.
- **Asking before each step:** a second yes for what was already confirmed.
- **Asking again with the same ID after a crash:** the ID makes it safe in most cases, but a task that was discarded in the meantime would start again.
- **A new protocol version for `task_start`:** it would stop v0.12 and v0.13 terminals and servers from working together. An older server refuses the request as unknown, and nothing starts.

# ADR 0017: a workspace step done by an orchestrator

- Status: accepted (US-57)
- Date: 2027-01-02

## Context

A step of a goal across repositories is one task of one worker ([ADR 0015](0015-workspace-goals.md)). Larger steps need a plan inside their project, and that is what an orchestrator does. It was left out because its questions would have waited where nobody looks. [ADR 0016](0016-workspace-screen.md) shows them.

## Decision

1. A step may name an orchestrator. It is then a goal in that project, like a sub-goal given by another orchestrator: the orchestrator proposes a plan, and the person answers the plan, each delegation and each merge in that project.
2. moons chooses the goal's ID and saves it before it asks the project (`goal_step`). A project refuses an ID it has, so the step never starts twice.
3. The workspace only reads the project's goal, its sub-goals and their tasks. The step is done when that goal is done and every merge its tasks made is in its branch. With `tag`, the tag has to contain all of them. Each merge is written down when it is seen, so pruning a task later loses nothing.
4. **After a restart the goal stops and says so.** The orchestrator's turn ended with the last run, and starting moons must not call a model. `goal resume` gives the same goal a new turn.
5. Budget: the goal gets what the workspace goal has left when it starts, or the project's `goal_budget` if that is lower, and stops there. `goal resume <goal> --budget` gives it the new rest. Its tasks count once, by their ID.
6. `goal cancel` stops the goal first, so that nothing new starts, and then its tasks that work.
7. The protocol version stays 13. An older server refuses the request as unknown, and nothing starts.

## Limits

- What the orchestrator itself uses to plan isn't in the workspace goal's count. It counts in the project's budget, as it does for other goals.
- Two steps that run at the same time may each use what was left when they started, so together they can pass the budget.
- If a task was approved and pruned before the workspace saw its merge, the step can't tell what was merged, and stops for the person.
- The plan is the model's. Nothing but the person's review checks that it does what the step asked.

## Alternatives

- **Typing the step as `/goal`:** such a goal has no ID until its plan is approved, so a crash before that could start it twice.
- **Approving the plan from the workspace:** a second place for approvals, refused in ADR 0016.
- **Resuming by itself after a restart:** it would call a model without being asked.

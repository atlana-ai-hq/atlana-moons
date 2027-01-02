# ADR 0016: one screen for a workspace

- Status: accepted (US-57)
- Date: 2027-01-02

## Context

[ADR 0014](0014-workspace-projects.md) runs one `moons serve` per project, and [ADR 0015](0015-workspace-goals.md) follows goals across them. Each question waits in its own project. A person had to notice it in `moons workspace tasks`, copy a command and open that project. [Mission Control](0009-mission-control-shell.md) already shows and answers one project's decisions ([ADR 0011](0011-decision-panel.md)).

## Decision

1. `moons workspace open` is a list and, behind it, one ordinary attached app per project. It shows either the list or one of the apps. There is no second place that knows what waits: the list reads each app's own decisions, so the counts agree by construction.
2. **The list answers nothing.** Enter opens the project in Mission Control, at the question of the row. Only the buttons of the decision panel answer.
3. Each message carries the project and the number of its connection. It reaches only that app, and a message of an older connection is dropped. Two projects may have moons, tasks or questions with the same names and IDs.
4. A selected question that goes away selects its project, never another question, so an Enter on its way opens nothing unexpected.
5. The project and its branch come first in the top line of every view.
6. Leaving a project hides its app. Its connection, its draft and its place stay. Esc leaves from Mission or Fleet when nothing is open; Ctrl+C and `/detach` leave from anywhere. Nothing that runs is stopped.
7. The protocol doesn't change. The screen uses the same local socket and version 13 as `moons attach`, and only servers that a workspace started.
8. The screen always opens projects in Mission Control, because the classic view has no panel for one question. Plain `moons` and `moons attach` keep their default.

## Limits

- It is for this computer. A workspace on another machine isn't supported.
- When a connection ends, the drafts in that project are lost, as with `moons attach`. The screen tries to connect again every 2 seconds.
- A project that stops answering is shown so after about 10 seconds. Until then its row may be old.
- The list of projects is read once. After editing `moons-workspace.yaml`, open the screen again.

## Alternatives

- **Answering in the list:** one key less, and a second place for approvals where it is easier to hit the wrong project.
- **Starting `moons attach` for the chosen project:** the list would be old meanwhile, and drafts would be lost each time.
- **One server for all projects:** it would undo what keeps them apart in ADR 0014.

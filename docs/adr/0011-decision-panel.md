# ADR 0011: the decision panel

- Status: accepted, with mission-control US-3
- Date: 2026-12-24
- Builds on: [ADR 0009](0009-mission-control-shell.md) and [ADR 0010](0010-mission-overview-protocol.md). Replaces item 5 of ADR 0009 and the second half of item 11 of ADR 0010.

## Context

Mission Control lists what waits for a person, but answers nothing: Enter opens a chat, where the person types a command.

- Nothing shows, before the answer, what a merge would bring in or why it would be refused. The person finds out from an error, or outside moons.
- `/approve` without an ID picks a request by rules the person must know.
- An approval names the commit the person saw, but not the branch it goes into. A rejection names neither.

The answers themselves exist, each with its own checks: `task.Supervisor`, `goal.Planner`, the workflow engine, the group bus, and the permission and script questions. So do safe Git reading (`gitinspect`) and paged, redacted diffs (`git.diff`).

## Decision

### One panel for one request

1. **Enter on a decision opens its panel.** It shows who asks, what is asked, what exactly happens on approval, and what stands in the way. Approving goes through the same call as the command, with the same checks. There is no second way to merge.
2. **It belongs to one request, by its ID.** A new request never replaces the one shown. When it is answered elsewhere or withdrawn, the panel says so and its buttons stop working. After an answer the panel closes; the next one doesn't open by itself.
3. **Only Mission Control has it.** The chat, `/approve`, `/reject`, `/workflow` and Tab then `y` stay. `--auto-approve` doesn't change.

| Request | Approving | Rejecting |
| --- | --- | --- |
| Task with commits | merges this commit into this branch, then removes the task's folder and branch | sends your text to the task, which works on |
| Task without commits | closes the task; nothing is merged | the same |
| Plan | stores the goal; its steps can start | sends your text to the orchestrator |
| Delegation | starts one task. A separate button also approves the goal's later steps | sends your text to the orchestrator |
| New moon | here: opens the wizard in the chat. Attached: writes the moon's file on the server as proposed | sends your text to the orchestrator |
| Group | opens the group, whose moons start to talk | turns it down; no text |
| Workflow gate | the run goes on | the step fails, with your text |
| Permission | allows this one call | denies it; no text |
| Script, MCP server or endpoint | trusts it as it is now; a change asks again | it doesn't run; no text |

Editing a plan or a group stays in the chat. A button opens it.

### Keys

4. **No letter answers anything.** The panel opens with the focus on **Back**. Tab, Shift+Tab, ← and → move between the buttons, ↑ ↓ PgUp PgDn scroll, Enter presses, and Esc closes without answering. So holding or repeating Enter can't approve.
5. **Rejecting asks for the reason in the panel.** That field is the only place that takes text. Enter there moves to **Send** and doesn't send. An empty reason is refused where the table asks for one. The text stays while the panel is open, also when sending fails.
6. **The buttons are always visible,** whatever the size and however long the content. A blocked **Approve** can't get the focus; the reason is next to it.

### Reviewing a task

7. **A read-only review** has the report, the commit, the branch and commit it would go into, the changed files, and one file's patch at a time, in pages. It reuses the code of `git.summary` and `git.diff`, with its limits and redaction, and saves no run. It writes nothing to the repository and uses no network.
8. **What is missing is said:** a report that was cut (the chat may have more), a patch too large to show, a secret that was hidden, content filters that were turned off.
9. **The checks come from one function,** used by the review and by the merge, so they can't disagree:

| Found | Approve |
| --- | --- |
| HEAD is detached, uncommitted changes to tracked files, or untracked files in the way (only when there are commits to merge) | blocked |
| The branch moved since the report, or the task's folder has unsaved work | blocked |
| The task is paused | blocked |
| moons doesn't know which commit it reported (a task from an older moons) | blocked; `/approve` still works |
| It runs on another machine: its changes aren't here before the approval | blocked; `/approve` still works |
| Something couldn't be read | blocked, as unknown |
| It would conflict | allowed; the panel says that approving sends the conflict to the task, as today |

10. The conflict check is a trial merge whose objects go to a temporary folder, never into the repository. Git may refresh the time of an object file the repository already has; no content changes. If it can't run, for example because git is set to use a merge driver (a program), the panel says "conflicts: not checked".
11. The secret check stays part of approving. The review doesn't claim that it passed.
12. **moons never** stashes, resets, commits or switches branches to clear a blocker. The panel names the blocker, and a button checks again.

### An answer names what was seen

13. Approving from the panel sends the task's commit, and the branch and commit it would go into. moons compares them while it holds the merge lock. If the task reported again it refuses with `reported_again`; if the destination changed, with `target_moved`. Nothing is merged, and the panel loads the review again.
14. `/approve` doesn't name the destination and works as before: the chat never showed it.
15. **Rejecting names the commit too,** from the panel and from the chat, and is refused with `reported_again` in the same way. The text isn't lost. `moons tasks reject` names what the task offers when it connects.
16. A clean review is no promise. The merge checks everything again, and hooks can still stop it.

### Protocol

17. **It goes into v13,** which isn't released yet, so people upgrade once:
    - `task_review`: a task, and optionally a file and where its page starts. The answer is the same struct for a local and an attached session.
    - `task_approve` gains the destination's branch and commit; `task_reject` gains the commit.
    - `workflow` can carry one gate's answer with the ID of its question. A gate whose run is resumed asks again under a new ID, so an answer to the old question doesn't reach it.
18. So US-2 and US-3 ship in the same release. If a release goes out before US-3 is done, these fields become v14.

## Consequences

- Approving from Mission takes a few more keys than `y`. That is intended.
- Each merge moves the destination, so a second task that was already on screen has to be looked at again.
- Builds of `develop` from before and after this both say v13 and don't fully understand each other. This affects only people who run unreleased builds.
- Reports, names and diffs come from agents. They are cleaned as elsewhere, and can't draw outside the scrolling part or change a button's text.
- Nothing new is stored: answers are logged where they are today.

## Order

1. Review data, the shared checks, and the commit on a rejection.
2. The panel, read-only: every request, the review, and buttons only for Back, the chat and checking again.
3. Approving and rejecting from the panel.

## Checked by

- Every printable key, and Enter repeated, answers nothing, for each kind of request.
- Several requests at once; new, withdrawn and already answered ones while a panel is open. The answer reaches the one shown, or none.
- The task reports again, the destination moves, or a file changes between the review and the answer: nothing is merged.
- Each blocker, in the review and in the merge, with the same code.
- The repository is byte for byte the same after a review, the trial merge included.
- Local and attached give the same review. Frames at 80x24, 120x40 and 160x48, in English and pt-BR.

## Left out

- A separate Approvals view: Mission lists every decision and the header counts them.
- A new kind of request for design questions that moons ask in chat. It needs its own record and proposal.
- Browsing Git beyond the task under review (US-4), GitHub, and any Git MCP.

## Alternatives

- **One-letter answers in the panel.** Faster, but a letter typed for the chat a moment too late would merge.
- **A typed "yes".** Safer still, but it trains people to type it without reading.
- **Reuse the text of `/approve` errors as the check.** The person would have to try a merge to learn that it can't work.
- **Fetch another machine's branch for the review.** It uses the network and writes to the repository, so it isn't read-only. It can be proposed later.

# ADR 0012: activity, reports, Git and evidence in Mission Control

- Status: accepted, with mission-control US-4
- Date: 2026-12-24
- Builds on: [ADR 0009](0009-mission-control-shell.md), [ADR 0010](0010-mission-overview-protocol.md) and [ADR 0011](0011-decision-panel.md)

## Context

Mission Control says who works and what waits, but not what happened:

- The event log only says "used a tool". The tool's input and output are in the chat, cut to 8 lines, and the rest can't be opened.
- An attached terminal knows nothing from before it connected. moons doesn't keep tool calls anywhere: a moon's log has only messages and replies.
- A task's report is cut to 8 KiB. The whole reply is in the task's log, and nothing in the app shows it.
- Changes can be seen only while a task waits for its merge. The project's own changes and a working task's can't.
- Saved operation runs, older alerts and what a moon may do are in files or other commands.

The parts to read them exist: moon events, the task's log, `git.summary`, `git.diff`, `run.read` with their limits and redaction, the watcher's alerts and `moons usage`.

## Decision

### Rules for every view

1. **They only read.** No view changes a file, a branch or a request, calls a model or uses the network. Answers stay in the decision panel and the chats.
2. **They read when a person opens or refreshes them.** Only an open Activity view asks again by itself, every second. Nothing is added to the overview that goes out every 2 seconds.
3. **What is missing is said:** cut, hidden because it looked like a secret, not reported by the provider, no longer kept, or on another machine. Nothing is filled in by guessing.
4. **Text is untrusted.** Output, reports, names and patches are cleaned of terminal codes, and stay inside the scrolling part.
5. **The same result here and attached.** One function answers both.

### Where they open

6. The details of a moon or a task get buttons: **Open the chat**, **Activity**, and for a task **Full report** and **Git**. The focus starts on the chat, so Enter twice still opens it. Tab moves between them, as in the decision panel.
7. `l` shows everyone's activity in place of the event log. `g` opens Git for the project, with its tasks below. `e` opens Evidence. Esc goes back to the same row and scroll position.

### Activity

8. **The running moons keep it, in memory only.** It isn't written to disk and is gone when moons stops; the view says since when it has been kept. An attached terminal reads the server's, so it sees what happened before it connected.
9. **One row for each** turn, tool call, question and warning, with its time. A tool call and its result are one row, joined by the provider's call ID. A result with no known call gets its own row; a result that comes twice is kept once.
10. A tool call says how long it took when both its start and its end were seen, and **failed** when the provider says so. There is no exit code: providers don't send one separately. A failed tool isn't a failed task. A call without a result when its turn ends shows as "no result".
11. **Which providers report tool calls:** Claude and OpenCode, today. OpenCode sends only the result, so there is no duration. For the others the view says "this provider doesn't report tool calls" and shows the turns.
12. **Limits:**

| What | Limit | Past it |
| --- | --- | --- |
| Rows of one moon or task | 500 | the oldest go; the view says how many |
| Input of one call | 4 KiB | the end is left out |
| Output of one call | 64 KiB | the middle is left out, as in a report |
| All of it together | 16 MiB | the oldest outputs go first; their rows stay, as "no longer kept" |

13. **Known secrets are cut out before anything is kept,** with the patterns the watcher uses. Unknown kinds get through. Chats show tool output as they do today; this doesn't change them.
14. Discarding a task drops its activity.
15. The view follows the newest row. Scrolling up stops that, and End starts it again. New rows never move the selection.

### Full report

16. It shows the task's last reply from its log, in pages of 32 KiB, with known secrets cut out. The record and what the orchestrator gets stay at 8 KiB.
17. If the log is gone, or the task ran on another machine, it shows the report moons has and says that it may be cut. A person can ask the task for the rest in its chat.

### Git

18. **The project and each task that has a worktree or a branch here:** the branch, the commit, how far it is from where it would merge, its newest commits (at most 50), the changed files, and one file's patch at a time. For a task, committed and uncommitted changes are separate.
19. It runs the code of `git.summary` and `git.diff`, with their limits and redaction, and saves no run. The list of commits is new code in `gitinspect`, under the same rules: fixed arguments, no shell, no pager, no hooks, no external diff. A task's ID is the only way to name another folder. Nothing accepts a path or a revision that isn't from the lists shown.
20. The contents of untracked files aren't shown, only their names.
21. A page belongs to the commit that was on screen. If the branch moved, the view says so and loads again. Uncommitted changes can move between two pages, and the view says that too.
22. Seeing a change here isn't a review for a merge. Approving still opens the decision panel, which checks again.

### Evidence and safety

23. **Saved runs:** the newest 50, with the operation, its status, when it ran and on which commit; Enter shows the result or the raw output in pages, through `run.read`. A saved result is history: it says what was true then. A run whose seal doesn't match shows as unreadable.
24. **Alerts:** the newest 100, with the rule, who caused it and what moons did. They can't be marked as read: moons has no record for that.
25. **Access:** for each moon, the access its file sets, and whether its provider can enforce it: by asking a person (Claude), only with a sandbox (Codex), or not at all, because moons gives it no built-in file or shell tools. It comes from the table moons already checks files against. It says nothing about tools the provider's own settings add, because moons doesn't know them.
26. **Tokens** for each moon come from the report behind `/usage`, with its same gaps. Costs a provider didn't report are unknown, not zero.

### Protocol

27. It goes into **v13**, which isn't released. Four read-only requests, each answered with the same struct for a local and an attached session:
    - `activity`: the rows of everyone or of one moon or task that changed after a revision number; or one row's input and output.
    - `task_report`: a task and where the page starts.
    - `git`: the project or a task, and optionally committed or uncommitted, a file, a page and the commit on screen.
    - `evidence`: the lists of runs and alerts, or one run's page.
28. If a release goes out before US-4 is done, these become v14.

## Consequences

- An attached terminal can now read the project's uncommitted changes to tracked files. It could already see them by asking a moon, and attaching needs this user's account on the machine. The threat model will say so.
- moons uses up to 16 MiB more memory.
- After a restart, earlier activity is gone. The chats still have the messages and replies.
- The repository's own content filters aren't run, as in `git.diff`. A file that needs one can look changed; the view names the filters that were off.

## Order

1. Activity: keeping it, the request and the view.
2. Full report.
3. Git.
4. Evidence and safety.

## Checked by

- A result that is late, repeated or without its call; two moons at once; a turn that ends in the middle of a call.
- Output of many megabytes, a secret at a cut's edge, terminal codes, and each limit.
- A client that attaches in the middle, and one that reconnects: the same rows, once each.
- The repository is byte for byte the same after using every Git view. Detached HEAD, a missing worktree, a branch that moves between pages, odd file names.
- No provider is called and nothing is written while the views are used.
- Selection and scroll stay while rows arrive. Frames at 80x24, 120x40 and 160x48, in English and pt-BR.

## Left out

- GitHub, pushing, opening pull requests, and a Git MCP for agents. Each needs its own proposal.
- Buttons to cancel or retry. `/cancel` and `/resume` stay in the chats, and Mission Control never acts on silence. The provider layer has one limit for a CLI that prints nothing at all: see [ADR 0010](0010-mission-overview-protocol.md).
- Marking alerts as read, and exact exit codes.
- Checking whether a provider or a model answers.

## Alternatives

- **Save tool output to disk.** History would survive a restart, but it holds the most private data moons sees, and the patterns can't find every secret.
- **Build the activity in each terminal from the live events.** Less to send, but an attached terminal would start empty, and each one would hold its own copy.
- **Put activity in the overview.** It would go to every terminal every 2 seconds, also when nobody looks.
- **A free Git command line in the app.** Flexible, but it could write, and it would need its own rules for what is safe.

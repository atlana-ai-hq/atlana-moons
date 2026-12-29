# ADR 0010: mission overview and session protocol v13

- Status: accepted, with mission-control US-2
- Date: 2026-12-23
- Builds on: [ADR 0009](0009-mission-control-shell.md)

## Context

Mission Control can't show a goal's progress, a task's goal or commit, or a waiting workflow gate, because the app isn't told about them. moons does keep them, in `goal.json`, `task.json`, `run.json` and `budget.json`.

- An attached terminal knows even less: it gets no pauses and no alerts.
- Events carry no time, so nobody can say how long a worker has been quiet.
- An approval names a task, not a commit. If the task reports again while a person decides, the approval merges a version they didn't review.
- Both sides of an attached session need the same protocol version, so every bump makes users upgrade both. The fields go into one bump: v13.

## Decision

### The overview

1. **One read-only overview.** `mission.Overview` is a plain struct: what the records say about goals, workflow runs, the project's budget, pauses and alerts. The app fills it from the existing stores. Nothing new is saved, no record changes, and no model is called. (Amended before the release: `task.json` also keeps one changed file and their number, `file` and `files`, so that a list can tell two reviews apart.)
2. **Read on a timer, not from events.** The app reads it every 2 seconds, away from the UI loop, as it reads pauses today. The task and goal channels keep their single reader.
3. **Always whole.** Each overview replaces the one before. A lost, repeated or late message can't leave a half-updated view, and a reconnect needs no replay.
4. **Attached terminals get the same struct:** in the welcome, then as an `overview` message when it changed. When nothing changed, the message carries only the time of the reading, so a terminal can tell "nothing new" from "no longer read".

### What v13 carries

| Where | Added |
| --- | --- |
| Overview: goals | ID, orchestrator, first 200 characters of the request, status, stop reason, budget and tokens spent, parent goal; for each step its number, title, moon, status, task or sub-goal, and failures |
| Overview: workflows | run ID, name, status, the chat it started in; for each step its status, task, code and note; for a waiting gate its request ID and question |
| Overview: project | tokens and calls used, how many are estimates, the caps, and the rate-limit stop with its reason |
| Overview: safety | each moon's pause (who, why) and the newest 20 alerts |
| Tasks | parent (who delegated it), reported commit, merge approval ID, created and updated times, first 200 characters of the request, one changed file and how many there are, whether nothing changed |
| Moon events | the time each one happened, and its number |
| Welcome | the server's time, and each moon's and task's last event: kind, tool name, time. For one in the middle of a turn, that turn's request, reply so far and tool calls |
| `task_approve` | the commit the person saw |

- **Limits:** every open goal and run, plus the 20 newest finished ones of each. The overview says how many it left out.
- **Left out on purpose:** step prompts, file contents, diffs, script output and tool arguments. Exit codes too: drivers don't report them in one way, so they wait for US-4's timeline.
- **Trust:** an attached terminal already gets every chat, so this shows it nothing more private. Alerts and pause reasons never quote the secret they found.
- *Amended 2026-12-29:* the welcome carries the turn a moon is on. Before, a terminal that attached in the middle of a reply showed an empty chat until the turn ended, because it draws a reply only after it saw the turn start. The reply is whole. Of the tool calls it has the newest 200, each cut at 8 KiB of input and of output. The events are numbered, so that a terminal shows none twice when it attaches while they arrive. A turn that ended isn't kept.
- The protocol of remote workers (`task-run`) stays at v9. Their events get the time this machine received them.

### Unknown and stale

5. **Each part stands alone.** A record that can't be read makes its part `unknown`, with the reason. The other parts still show.
6. **Stale after 10 seconds** without a reading, as for pauses. The last values stay, marked as possibly out of date.
7. **Ages don't trust two clocks.** An attached terminal takes the age of an event from the server's own time, then counts on with its own clock.

### Activity

Worked out from the events, never from what a worker writes about itself. The newest event decides:

| Last event | Shown |
| --- | --- |
| A permission question | needs an answer |
| Your yes to it | the tool's name, and for how long since then |
| Your no to it | working, no output yet |
| A tool call without its result | the tool's name, and for how long |
| A piece of the reply | replying |
| The turn started, or a tool ended | working, no output yet |
| None for 60 seconds | adds "no events for 2 min" |
| The turn ended | the task's or moon's status |
| None known | unknown |

Some providers report a tool only once it ended, or not at all. So quiet is shown as quiet: the view never says that a worker is stuck, thinking or finished without an event or record that says so. The view cancels or restarts nothing because of silence.

*Amended 2026-12-27:* an answer counts as an event, on the server and in the terminal that gives it. The quiet time starts over with it.

*Amended 2026-12-27:* the provider layer has one limit of its own, older than Mission Control. A Codex, Gemini, Grok or OpenCode CLI that prints nothing at all in the first 5 minutes of a turn is stopped, and the turn ends with an error (`FirstOutputLimit` in `internal/provider/cliproc`). The error is `unavailable`, so a backup model gets the same request, and a workflow step with `retries` may try again. The owner keeps this limit, fixed, because it ends a CLI that hangs. Once a CLI printed anything, silence never stops it.

### Goals and gates

8. **Steps are counted, not turned into a percentage:** "3 of 6 steps approved". Only a step's `done` counts. Skipped steps are named apart.
9. A finished goal says "all registered steps approved". That isn't a claim that the wider work is complete. Changing or continuing a goal after its last step isn't part of US-2.
   - *Amended 2026-12-27:* a step asked for before the last approval does count. The goal stays open until a person answers it, and closes once the orchestrator's turn is over with nothing left. A done goal still never reopens. The wait is kept in memory: after a restart the request is gone and the goal closes, without a turn for the orchestrator. That also closes a goal whose approved step hadn't started yet.
   - *Amended 2026-12-28:* only when no other moons runs on the project, because the goal may wait there. Each moons that runs the project's orchestrators holds a shared lock on `.moons/state/goals.lock`, an empty file; the system lets go of it when moons quits or dies. If moons can't tell, it closes nothing.
10. A stopped goal shows why it stopped. Links between goals, steps, tasks and sub-goals come only from recorded IDs. Where there is none, the view shows none.
11. **A waiting gate is a decision like the others.** Enter shows its question and the `/workflow approve` command; Enter again opens the chat where the run started, or the current chat if that one is gone. Only a person answers a gate, as before.

### An approval names its commit

12. A task's report and its commit travel in the same message, so a terminal always knows which commit it shows. `/approve` sends that commit.
13. moons refuses the approval when the task has reported another commit since, merges nothing, and asks the person to read the new report. The terminal gets the task's state again, in case it missed the update. An attached approval without a commit is refused too.
14. `moons tasks approve` connects for one command, so it can only name the commit the task offers at that moment. `--auto-approve` doesn't change: it answers each report as it arrives.
15. The check is its own PR, right after v13 and before any release that has v13. The commit field comes with it, so no build accepts the field and ignores it.

### The Fleet view

16. `f` opens Fleet: orchestrators with their goals' tasks and sub-goals, tasks you delegated yourself, templates, watchers, and moons that are proposed but not created. A proposed moon never looks active.
17. `s` opens a filter. While it is open, letters go to it, and Esc closes it. Details opened over it have the keys until they close, as everywhere. As in Mission, no key approves, rejects, sends or cancels.
18. "Configured" and "ready" stay apart. A moon's file sets its provider and model; whether they answer isn't checked, and the view says so.

## Consequences

- An older moons on either side of `attach` is refused with the message that says which side to upgrade. Going back means the older moons on both sides. No file needs converting.
- moons reads a few small files every 2 seconds. `moons serve` skips the reading while no terminal is attached.
- What happened between two readings and was undone again isn't seen. The event log is for that.
- An approval can still name a report that arrived just before Enter: the check knows what the terminal showed, not what the person read.

## Checked by

- The overview is the same for a local and an attached session on the same records.
- No goal, several goals, sub-goals, rejected, skipped, failed and cancelled steps, stopped goals, a waiting gate, unreadable records.
- Repeated and missed messages, reconnecting mid-turn, clocks that differ, and a server that stops reading.
- Two workers from one moon, a tool with no result, and a long silence.
- An approval after a second report merges nothing.
- v12 on either side is refused.

## Alternatives

- **A message for each change.** Smaller, but every client would need ordering, replay and repair after a gap.
- **Clients read the files.** An attached terminal can't, and two readers could disagree.
- **Let the views ask when they open.** Mission needs the data all the time, and a request per view adds a way to be out of date.
- **Several smaller bumps.** Each one makes everyone who attaches upgrade both sides.

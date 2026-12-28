# ADR 0009: Mission Control shell

- Status: accepted, with mission-control US-1
- Date: 2026-12-23

## Context

The app shows one chat at a time. What the team is doing, and what waits for a person, is spread over a sidebar of moons, notes in several chats and one-line badges. Mission Control is a second view that starts from those two questions. It must not become a second runtime.

What the code allows today:

- One `tui.Model` holds the chats, drafts, streams and waiting answers. `Moon.Events()`, `Delegator.Updates()` and `Goals.AskUpdates()` allow one reader each, so a second model beside it would lose events.
- `session` imports `tui`, and local and attached sessions reach the model through the same interfaces.
- The model isn't told a goal's status or steps, a task's commit or parent goal, exit codes, or when an event happened. An attached session also has no pauses or alerts.
- Attach needs the same protocol version on both sides (v12), so each new field costs every user an upgrade.

## Decision

1. **One model, two views.** The new shell draws the existing `Model`. It adds only view state: the open view, focus, selection, open layers and scroll. Switching keeps drafts, streams and waiting answers, because nothing is copied.
2. **A pure projection.** `internal/mission` turns a plain input into what the views show. It imports no Bubble Tea, provider, session, task or goal package, reads no file or Git, and writes nothing (tested). The TUI fills its input.
   - Everything has the ID the runtime gave it. Waiting answers without one (permission and script questions) get a number for the run.
   - What the app can't know is `unknown`; what it hasn't read lately is `stale`. Neither is guessed, and a missing value is never shown as fine.
   - Providers show only how many moons use them. Nothing says a provider or model is ready, since nothing checked it.
3. **Opt-in and reversible.** `moons --ui mission` and `moons attach --ui mission` start in the shell; `classic` is the default. `/ui` switches at any time. The choice is for the run, is stored nowhere and doesn't reach the server. Rolling back is leaving out the flag.
4. **Views.** Mission (tasks, and the next decision), and Communications (the classic screen under a header, with every command). A view gets a menu entry when its story ships, not before.
5. **Decisions stay where they are.** The shell counts what waits and opens the chat that answers it. Approving is still `/approve`, or Tab then `y` on a question. No key in the Mission view approves, rejects, sends or cancels. US-3 may change this.
6. **Layers.** A help modal, an event drawer and an inspector stack over a view. The top one has the keys, Esc closes it, and focus returns to where it was. Below 120 columns the inspector takes the whole body; below 100 columns or 30 rows the drawer does too.
7. **Colours.** The brand palette stays, under names that say what a colour means: identity, active, decision, critical, idle, border and text. A state always has a word and a mark too, and a selected row starts with `›`, so nothing depends on colour. Terminals with fewer colours get the nearest from Lip Gloss. When the locale isn't UTF-8, the shell draws its own lines and marks in ASCII.
8. **No protocol, schema or storage change.** Goal progress, task commits and exit codes come in one reviewed v13 at the start of US-2, not here.
9. **What waits is seen, and takes no key** (added in US-5, after the first trial). The open chat shows a card for its own decision, in both views, and a toast says for 8 seconds that one came in elsewhere. The toast comes back for what still waits, when another decision was answered and once a minute (added after the first measurement with a person, who lost sight of the older of two reviews). Neither opens a panel or moves the focus: the person may be typing, and an Enter meant for a message must not land on an answer. Shift+Tab from a chat that waits opens Mission on that decision.
10. **What waits draws the eye, as strongly as the person wants** (added after two measurements with a person, who found that nothing caught their attention). A row that waits is filled with the decision colour and says "waiting for you"; a closed group shows it too. On arrival and with each toast it pulses once a second for 5 seconds, then stays still: longer movement tires, and WCAG 2.2.2 asks for a way to stop it. The row with the focus keeps the selection's colour. `attention` is `pulse`, `highlight` or `neutral`, in `screen.yaml` next to the person's global moons. It isn't in `moons.yaml`, which a team shares, nor in `config.json`, which moons writes. A mistake in it is told and never stops the app.

### Keys

| Where | Key | Does |
| --- | --- | --- |
| Mission | Tab, Shift+Tab | Move between the sidebar and the main pane |
| | ↑ ↓, PgUp PgDn | Move, or scroll the open layer |
| | Enter | Open the selected row; on a decision, its chat |
| | `m`, `c` | Mission, Communications |
| | `b`, `l`, `?` | Sidebar, event log, help |
| | `/` | Communications, with a command started |
| | Esc | Close the top layer |
| Communications | Shift+Tab | Back to Mission; the draft stays |
| | everything else | As in the classic app |
| Both | Ctrl+C | Quit |

Letters are shortcuts only in the Mission view, which has no text input. In Communications they always go to the prompt. Esc cancels a running reply only there, with nothing open.

## Consequences

- The classic app's frames don't change with the flag off; its golden files are the guard.
- `tui.go` still mixes state and drawing. The shell calls it, so a change there affects both views.
- US-1 can't show goal progress or a waiting workflow gate: the app isn't told about either. It says so, and never claims that nothing waits.
- The event log starts when the app does and holds names and kinds, never message text. Its times are when this terminal received each event. [ADR 0012](0012-engineering-views.md) replaces it with the Activity view.

## Alternatives

- **A second Bubble Tea model.** It needs fan-out for every event channel, and two copies of each draft and waiting answer.
- **Replacing the classic view.** There would be no way back while the new one is unproven.
- **Extending the protocol now.** v13 would ship before the views that need it say what they need.

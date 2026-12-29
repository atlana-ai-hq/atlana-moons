# Mission Control

*[Português (Brasil)](mission-control.pt-BR.md)*

Mission Control is a second view of the same moons: what waits for you, what the team is doing, and what each answer would change. It is a preview and you turn it on. The classic view stays the default, and everything it does still works.

## Open it

```sh
moons --ui mission                      # here
moons attach --ui mission               # a `moons serve` on this machine
moons attach --ui mission user@host     # one on another machine
```

`/ui` switches between the two views at any time. A draft, a running turn and anything that waits stay as they are. The choice isn't saved: the next `moons` opens the classic view again.

It works from 80 columns by 24 lines. Under 60 columns the sidebar is hidden. With `NO_COLOR` set there is no color, and with a locale that isn't UTF-8 the marks are plain ASCII. Every state has a word, so color is never the only sign.

## Find your way

| Key | What it does |
| --- | --- |
| Tab | Move between the sidebar and the main pane, or between the buttons of what is open |
| ↑ ↓ | Move, or scroll |
| Enter | Open the selected row, or press the button. On the sidebar's row of the view that is open, go to that view: in Mission, to the next decision |
| Esc | Close what is on top |
| `m` `f` `c` | Mission, Fleet, Communications |
| `l` `g` `e` | Activity, Git, Evidence and safety |
| `s` | Filter, in Fleet |
| `b` | Hide or show the sidebar |
| `/` | Type a command in the chat |
| `?` | List every key |

Communications is the classic chats, with every command. Shift+Tab goes back from it.

## Answer a decision

1. The top right corner says how many decisions wait. **Next decision** in Mission lists them: merges, plans, delegations, proposed moons and groups, workflow gates, permissions and scripts. Under a task's merge it says which files the task changed and what it was asked.
2. Press Enter on one. Its panel says who asks, what for, and what each answer would do. It opens on **Back**, so a second Enter only closes it.
3. Move to **Approve** or **Reject** with Tab and press Enter. No letter answers a decision. The buttons answer that request and no other.
4. **Reject** asks for your reason. Enter goes to the Send button, and Enter again sends it.

For a task's merge the panel also shows:

- **its report**, the commit it offers and the branch it would go into;
- **what blocks it**, such as uncommitted changes in your folder. Approve is off while something does. Fix it and press **Check again**;
- **likely conflicts**, which don't block: a merge that conflicts is undone and goes back to the task;
- **the changed files**: **Next file** shows each patch.

In a chat, a yellow card above the prompt says when that chat waits for you, for as long as it does. When something comes in elsewhere, a small notice shows for 8 seconds and the counter stays. The notice comes back for what still waits: when you answer something else, and once a minute. Neither takes a key, so you can go on typing. From a chat that waits, Shift+Tab goes to Mission with that decision selected, and Enter opens it. `/approve` in the chat works too, without the review. In the task's own chat it needs no ID. Elsewhere, type `/approve` and a space: the tasks that wait are listed, ↑ and ↓ choose one, and Tab or Enter writes its ID. Another Enter approves it.

Reviewing changes nothing in your repository. Approving merges the commit you reviewed into the branch you saw. If the task reported again or the branch moved since, nothing is merged and the panel shows the new state.

A task that only reported has nothing to merge. You can approve it even with uncommitted changes in your folder.

Some answers are still given in the chat (**Open the chat** takes you there): editing a plan or a group with `/edit`, the wizard for a new moon, and `/approve` for a task that ran on another machine.

### Choose how strongly it shows

What waits for you is highlighted in the counter, the sidebar and the lists, with the words "waiting for you". When it comes in, and when the notice comes back, the highlight pulses for up to 5 seconds and then stays still.

To change that, create `~/.config/atlana-moons/screen.yaml` with one line:

```yaml
attention: highlight
```

- `pulse`: the highlight, with the short pulse. This is the default.
- `highlight`: the highlight, and nothing moves.
- `neutral`: no highlight, and Mission Control's states in neutral colors. The words and the marks stay.

The file is yours, not the project's: `moons.yaml` doesn't have this, so your team can choose differently. moons reads it when it starts and never writes it. With `moons attach`, the file that counts is the one on the machine you type on. If it has a mistake, moons says so and uses the default. With `NO_COLOR` set nothing pulses.

## See what is going on

### Mission

- **Goals** show how many of their steps are approved and which one is at work. "All registered steps approved" means just that, not that the wider work is finished.
- **Tasks** show what the worker is doing. After a minute without anything from the provider, the row says for how long. That isn't a failure: some models think for minutes, and some providers say nothing until they are done. One case does end by itself: see [the question below](#questions) about a silent task.
- **Workflows, the budget and the three newest alerts** come below.
- **Details:** Enter on a row shows them. A task's have **Activity**, **Full report** and **Git**.
- **Full report** shows the whole last reply. The chats get at most 8 KiB of it: its start, its end and a note of what was left out. When only that shorter one is left (the task ran on another machine, or its log is gone), the view says so.

### Fleet

Each orchestrator with its goals, sub-goals and open tasks, then the tasks you delegated yourself, the other moons, the watchers, and the moons an orchestrator proposed but nobody created. `s` filters by any part of a row. The provider and model are the ones in each moon's file; moons doesn't check here whether they answer.

### Activity

Each turn, tool call, question and warning of the team, with how long it took. Enter shows a call's input and output. The list follows the newest row until you move up; End follows it again.

- It is kept in memory only, and is gone when moons stops.
- It keeps the last 500 rows of each moon or task, the first 4 KiB of an input, and both ends of an output over 64 KiB.
- **failed** means the provider said the tool call failed, not that the task did.
- Only the Claude and OpenCode CLIs report tool calls, and OpenCode only once they end. For the other providers you see the turns.

### Git

The project's branch, how far it is from its upstream as of the last fetch, what changed, the names of untracked files, the tasks with a branch here and the newest 50 commits. Enter on a file shows its patch. For a task, committed and uncommitted changes are separate.

It only reads and never fetches. It is read when you open it; `r` reads it again. It isn't a review for a merge: the decision panel and `/approve` check everything again.

### Evidence and safety

Tab goes from one part to the next.

- **Saved runs:** the newest 50 results of `moons op` and workflow operations. A saved run says what was true then. One that was edited or copied from another project shows as unreadable.
- **Alerts:** the watcher's newest 100, with what moons did. They can't be marked as read.
- **What each moon may do:** the `access` its file sets and how its provider enforces it. It doesn't cover tools that your provider's own settings add.
- **Tokens:** the same report as `/usage`. A cost the provider didn't report shows as unknown, not zero.

moons reads all this every 2 seconds. What it can't read shows as unknown, and what it hasn't read for 10 seconds as maybe out of date. Known secrets are cut out of activity, reports, patches and evidence; a secret of a shape moons doesn't know can still show.

## Go back

**To the classic view:** type `/ui`, or start `moons` without `--ui mission`. Nothing needs to be converted or cleaned up.

**To v0.11.0:**

1. Stop every `moons` and `moons serve` of the project, on every machine you attach from.
2. Install v0.11.0 on all of them: `go install github.com/atlana-ai-hq/atlana-moons/cmd/moons@v0.11.0`. Both ends of `moons attach` need the same version.
3. Start it. Your moon files, `moons.yaml` and `.moons/state/` are the same: v0.12.0 moves no file, and adds only an empty `.moons/state/goals.lock`. v0.11.0 ignores it and your `screen.yaml`. Tasks at work come back paused, as after any restart.

What you lose is in the [changelog](../CHANGELOG.md), its safety fixes included. In v0.11.0 a `y` typed in the middle of a message can answer a permission question, and `/approve` can delete work a task didn't commit.

## Questions

**Approve says "blocked". What now?** The panel lists each reason. Most often your folder has uncommitted changes: commit or stash them, then press **Check again**.

**A task has said nothing for ten minutes. Is it stuck?** moons can't tell: it only knows that the provider sent nothing. Open the task's **Activity** to see the last thing it did, and `/cancel <task>` if you don't want to wait. Its branch stays.

**Does moons ever stop a silent turn?** In one case. When the Codex, Gemini, Grok or OpenCode CLI prints nothing at all in the first 5 minutes of a turn, moons stops it and shows an error. If the moon has a backup model, the same request goes to it, and a workflow step with `retries` may try again. A CLI that printed something is never stopped for going quiet, and Claude and API keys don't have this limit. The 5 minutes can't be changed.

**The task's report ends in a question. Where do I answer?** Open **Full report** to read it all, then answer with **Reject** and your text: the same task goes on with it.

**I closed the terminal while something waited.** With `moons serve`, attach again and it still waits. The chat of a moon at work shows what it was asked and its reply so far, and goes on from there. Chats of turns that ended start empty: read a task's last reply in its **Full report**. Without it, tasks at work come back paused, and a merge that waited still waits. A permission question ends with its turn.

**How do I select text with the mouse?** moons uses the mouse for clicks and scrolling, so hold a key while you drag: Fn in the macOS Terminal (Option on some versions), Option in iTerm2, Shift in most others.

**Two terminals are attached. Who answers?** The first one. The other sees the decision leave the list.

**Does Mission Control call a model?** No. It shows what moons already knows. Only your messages, tasks and goals call models.

**A moon says it has no access to a tool my provider has.** moons doesn't pass on what you set up in the provider's own app. A moon gets the tools its own file gives it.

**It says "may be out of date".** The connection or the server is slow. The view keeps what it last read. Nothing is approved on old data: an answer is always checked again.

More: [ADR 0009](adr/0009-mission-control-shell.md) (the view), [ADR 0010](adr/0010-mission-overview-protocol.md) and [ADR 0011](adr/0011-decision-panel.md) (what a server sends and how a review is checked), [ADR 0012](adr/0012-engineering-views.md) (Activity, Git, Evidence).

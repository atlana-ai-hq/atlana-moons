# ADR 0007: manifest-fed task turns

- Status: proposed, for review with deterministic-first US-6 (manifest-fed task turns)
- Date: 2026-12-21

## Context

A moon sends its whole conversation on every turn: the system prompt, a summary if it has compacted, every earlier turn, then the new message. A delegated task's first turn has no history. Its follow-up turns do: after `/reject`, a merge conflict, a person's message or `/resume`. They resend every earlier reply the moon wrote.

US-3 added `context.manifest` ([ADR 0004](0004-reuse-and-context.md)). From moons' records alone, it says:
- what a task is about;
- what its moon may do;
- which saved runs show its files as they are now;
- what is missing.

ADR 0004 left feeding it to moon turns for a later story. Adding it on top of the history can only make a request bigger, so it can save tokens only by standing in for something.

## Decision

1. **Opt-in.** `moons.yaml` `tasks.context: manifest` turns it on; `history`, the default, keeps today's behaviour. It is a project setting; `moon.yaml` doesn't change. A global `moons.yaml` may set it, and a project's overrides it.
2. **What a follow-up turn sends.** It sends, in order:
   - the summary, if the moon has compacted;
   - every earlier message the moon was sent, in full, oldest first: the task's prompt, a person's notes, rejections and conflict prompts. They are the instructions, so none is dropped.
   - the moon's last reply, as the moon's own turn: never inside a user message, so text it quoted from a file or a tool doesn't come back with a person's weight;
   - the task's manifest;
   - the new message.

   The moon's other earlier replies are left out. The system prompt is unchanged, plus a short note on what the turn holds.
3. **The manifest is data.** It goes in a `<manifest>` block marked as records, never instructions. Its copy of the goal is removed, since the prompt is already there in full, so a goal cut at 4 KiB never stands in for the prompt.
4. **When it isn't used.** The turn sends its whole history, as with `history`, and adds neither the manifest nor the note, when:
   - it is a first turn (there is nothing to replace);
   - the manifest can't be built (the task can't be read, the operation is refused or fails, or the manifest is about another task); a warning in the task's chat says so;
   - the shortened request wouldn't fit the moon's context window (it compacts as usual).

   The whole history still compacts whenever it is over the limit, also while each shortened turn fits: it is what a turn falls back to, so it never grows past the window.

   A manifest that is `unknown` only lists what it misses, such as no current `git.diff`. It is still used.
5. **How it is built.** The app runs `context.manifest` through the same dispatcher as `moons op`, read-only, with no one to ask. A manifest built for a turn isn't saved: the store keeps the newest 200 runs of every operation, and one per follow-up turn would push out the `go.test` or `git.diff` runs that `report.bundle` and workflow gates require. It still reads every saved run. The hook is `moon.Config.Context` with `TurnContext.Replace`. A context that comes with an error never replaces anything.
6. **Budgets.** The manifest is part of the request, so the project's ledger and every budget check count it, estimate included.

## What isn't claimed

No token saving is claimed. The fake-driver test logs the estimated size (characters ÷ 4) of the same rejected turn in both modes. These estimates aren't billed tokens. Here is what a scratch run of that fixture showed, with replies of about 1.2 KB each:

| Follow-up | `manifest` | `history` |
| --- | --- | --- |
| 1 | 730 | 452 |
| 2 | 744 | 766 |
| 5 | 785 | 1709 |

So the first follow-up is **bigger** in `manifest` mode: the manifest is added, and the one earlier reply stays as the last reply. Later follow-ups grow by about 14 instead of about 314 per turn in this fixture. Real replies, real manifests and what providers bill will differ. Prompt caching may also change the picture: a history that only grows caches well, and a manifest that changes each turn doesn't.

Whether it saves anything is to be measured with an A/B run on the pinned benchmark, only with the owner's approval because it spends usage. Until then the default stays `history`.

## Limits to know

- **Memory.** The moon no longer sees its own earlier replies, except the last. What it said before, and didn't repeat in its last reply, is gone from the turn; the records and the messages it was sent remain.
- **Remote tasks.** Tasks on a remote worker (`/delegate --on`) aren't affected: their moon runs on the worker.
- **Saved runs.** Each follow-up turn saves one manifest run. They are kept like other runs (14 days, 200 runs, 64 MiB).

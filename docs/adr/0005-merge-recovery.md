# ADR 0005: merging what was reported, once

- Status: proposed, for review with ecosystem US-2 (Moons execution safety and durable task lifecycle)
- Date: 2026-12-21

## Context

Approving a task touches three records that aren't written together: the merge in Git, `task.json`, and `approvals.jsonl`. Before this change:

- **A stop in the middle:** a stop after `git merge` and before the worktree went made `/approve` close the task with no merge recorded, so no PR opened. A stop after the branch went and before `task.json` was saved failed the task, though its work was merged.
- **Concurrent merges:** nothing serialized merges into the project folder. Two approvals at once could make git refuse one of them, and that one's clean-up could run `git merge --abort` on the other's merge.
- **A moving branch:** an approval merged whatever the task's branch held at that moment, including commits made after the report, outside the task's turns and its secret check.

## Decision

1. When a local task reports, `task.json` `tip` records its branch's commit. `MergeTask` merges that commit, by hash, and nothing newer. A branch somewhere else is refused with `branch_moved`; the approval keeps waiting, and `/reject` sends the task back. Tasks reported before this change have no `tip` and merge as before. Remote tasks keep their own check of the fetched commit.
2. Merges into a project folder run one at a time in a process. A merge that stops aborts only a merge of its own commit: someone else's merge in progress is left alone.
3. Git is the source of truth for whether a task was merged. A merge counts as the task's when its second parent is the reported `tip` and its subject starts with `Merge task <id> `, the message moons writes. Another merge of the same commit doesn't count.
4. On restore, a reported task whose merge is found waits paused, with a note naming the merge commit. The owner chose that nothing records it on its own: `/approve` records the merge, logs the person, removes the branch if it is still at `tip`, and opens the PR as usual. `--auto-approve` leaves it to the person. A pause someone made is kept. A task whose worktree is gone with no merge found still fails.
5. If `moons/pr-<id>` is already on the remote at the same commit, publishing looks for its PR (`gh pr list --head`) and opens one only if there is none. At another commit it is refused, as before.

## Limits to know

- The lookup checks only the branch checked out now. If you switched branches after the merge, the task fails as before.
- The lock covers one moons process. Two processes on one project rely on git's own lock, and on the abort rule above.
- `merge: on_green` watching isn't restored after a restart; nothing merges, and the PR waits for a person.
- A commit made inside a turn by the agent itself is part of the report, and the secret check sees only what moons staged.

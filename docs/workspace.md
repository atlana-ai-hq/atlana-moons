# Workspace: several repositories

[Português](workspace.pt-BR.md)

If you keep several repositories side by side, list them in one file and moons tells you which ones it can use. It can also run the moons of all of them from one terminal.

## Write the file

Put `moons-workspace.yaml` in the folder above your repositories:

```yaml
apiVersion: moons/v1
kind: Workspace
id: acme
projects:
  app:
    path: app
    remote: github.com/acme/app    # optional: refuse another repository in its place
    plan: plans/app-plan           # optional: the project's Atlana plan folder
  site:
    path: site
```

Names have small letters, digits and dashes. Paths stay below this folder. The folder itself doesn't have to be a Git repository, and moons never makes it one.

## Check it

```sh
moons workspace validate   # the file and the folders; exits 2 when something can't be used
moons workspace doctor     # also each project's branch, changed files, moons and plan
```

Both take `--root <dir>` and `--json`. They only read: nothing is cloned, fetched or changed, and no model is called.

| It says | What to do |
| --- | --- |
| it is the same repository as … | Two names lead to one repository, often a worktree. Keep one |
| one of it and … is inside the other | Keep one |
| … leads outside the workspace folder | Move the repository, or leave it out |
| this repository's origin is another one | Fix `remote`, or check what is in that folder |
| warning: … is another copy of the same remote | Fine if you meant to list two clones |
| plan: for people only | The plan has no `plan.yml`, so moons won't hand out its work |

`ok` means that moons found the repository and can read it. `doctor` can't see whether the moons app is open there, and doesn't try the providers: run `moons doctor` in the project for that.

## Run the moons

```sh
moons workspace serve
```

It starts one separate moons for each project that can be used and has moons, and says which ones it left out and why. Leave that terminal open; Ctrl+C stops them all. Nothing works until you hand out a task, from another terminal in the same folder:

```sh
moons workspace delegate app/dev "Fix the typo in the help text"
moons workspace tasks                                      # every project's tasks, as app/<id>
moons workspace tasks show app/<id>                        # what would be merged, and where
moons workspace tasks approve app/<id> --commit 1a2b3c4    # the commit that show printed
```

`reject <project>/<id> <text>`, `cancel`, `discard` and `resume` work the same way. A name always has its project: `dev` alone is refused, even if only one project has a `dev`.

**Approving needs `show` first.** It is refused if the task, your branch or the repository changed since, and then you look again. So after you approve one task, run `show` again before you approve the next one in that project.

## See everything on one screen

```sh
moons workspace open
```

It lists what waits for you in every project, the projects, and the goals that run. Press Enter on a question to open its project at that question. You answer there, with the buttons you know from [Mission Control](mission-control.md#answer-a-decision); the list itself answers nothing.

- **Esc** in a project's Mission or Fleet brings you back to the list. Ctrl+C does it from anywhere in the project, also from a chat. What you were typing stays there.
- **The top line** says which project and branch you are in.
- **q** leaves the screen. Your moons go on working, because `moons workspace serve` runs them.
- A project that stops shows as "not connected", and comes back by itself when it runs again.

To open only one project, use the usual app: `moons attach --root app`.

## A goal across repositories

When work in one repository has to wait for another, write the steps in a file:

```yaml
# rename-flag.yaml
apiVersion: moons/v1
kind: WorkspaceGoal
title: Rename the --root flag
budget: 300k                     # optional: tokens for all steps together
steps:
  contract: {moon: app/dev, prompt: "Add --dir and keep --root working"}
  client:   {moon: site/dev, needs: [contract], prompt: "Use --dir when calling app"}
```

```sh
moons workspace goal check rename-flag.yaml     # finds mistakes, starts nothing
moons workspace goal start rename-flag.yaml     # shows every step and asks you
moons workspace goal                            # where each step stands, and what to do next
moons workspace goal resume <goal>              # try stopped steps again, wake paused ones
moons workspace goal cancel <goal>
```

While `moons workspace serve` runs, it starts each step once the steps it needs are merged. Here `contract` starts at once, and `client` after you approve `contract` with `tasks show` and `tasks approve`, as above. The step's moon also gets the commits and reports of the steps it waited for.

- **Only a merge counts,** never what a report says. If you take the merge out of the branch before the next step starts, the step waits. A `git revert` isn't noticed.
- **To wait for a release too,** write `needs: [{step: contract, tag: v0.2.0}]`. The tag has to be in your copy of the repository and contain the merge. moons doesn't fetch, tag or publish anything.
- **A step that failed, was cancelled or was discarded** holds back only the steps that need it. `resume` tries it again as a new task; `resume <goal> <step>` only that one. Nothing that was merged is undone.
- **If moons stopped while it asked for a step** and can't tell whether it started, the step stops and waits for you, so that no work is done and paid for twice.
- **At the budget, no new step starts.** One that runs isn't cut off, so a goal can end a little above it. `resume <goal> --budget 500k` raises it, and `none` removes it.
- **A moon may ask for a permission,** and its step waits until you answer. `moons workspace open` shows it.
- **A step can be for an orchestrator,** as in `moon: app/lead`. It proposes a plan, and you approve the plan, its steps and its merges in that project. The step is done when all its merges are in the branch. What it uses to plan isn't in the goal's tokens. If moons restarts meanwhile, the step stops and waits for `resume`.
- `start` keeps its own copy of the steps: a later edit of the file changes nothing.
- `cancel` stops the steps that work. What already reported is still yours to approve or not.

### What to know

- While a workspace has a project, plain `moons` and `moons serve` don't open there, and the other way round. Use `moons attach`.
- If a project's moons crash, the others go on. Run `moons workspace serve` again in another terminal to start the missing one. Its tasks come back.
- Each project keeps its own tasks, budget and permissions: a script you allowed in one is asked for again in the other. All of them use the Claude, Codex or other login of your computer.
- **Projects aren't sealed off from each other.** A moon with `write` access runs with your rights, and a worktree isn't a sandbox.
- `--auto-approve` isn't accepted.
- An older moons doesn't know the lock. A workspace notices an older `moons serve`, and an older app if the project has an orchestrator. Close any other.
- It is tested on macOS and Linux. Windows isn't tested.

Everything else in moons works as before and ignores this file. Why it works this way: [ADR 0013](adr/0013-workspace.md), [ADR 0014](adr/0014-workspace-projects.md), [ADR 0015](adr/0015-workspace-goals.md), [ADR 0016](adr/0016-workspace-screen.md) and [ADR 0017](adr/0017-workspace-orchestrators.md).

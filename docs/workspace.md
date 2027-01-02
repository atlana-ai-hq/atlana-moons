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

To chat with a project's moons, answer a permission or use goals, open the usual app on it: `moons attach --root app`.

### What to know

- While a workspace has a project, plain `moons` and `moons serve` don't open there, and the other way round. Use `moons attach`.
- If a project's moons crash, the others go on. Run `moons workspace serve` again in another terminal to start the missing one. Its tasks come back.
- Each project keeps its own tasks, budget and permissions: a script you allowed in one is asked for again in the other. All of them use the Claude, Codex or other login of your computer.
- **Projects aren't sealed off from each other.** A moon with `write` access runs with your rights, and a worktree isn't a sandbox.
- `--auto-approve` isn't accepted.
- An older moons doesn't know the lock. A workspace notices an older `moons serve`, and an older app if the project has an orchestrator. Close any other.
- It is tested on macOS and Linux. Windows isn't tested.

Everything else in moons works as before and ignores this file. Why it works this way: [ADR 0013](adr/0013-workspace.md) and [ADR 0014](adr/0014-workspace-projects.md).

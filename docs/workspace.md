# Workspace: several repositories

[Português](workspace.pt-BR.md)

If you keep several repositories side by side, list them in one file and moons tells you which ones it can use. This is the first step: a workspace doesn't run moons yet.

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

Everything else in moons works as before and ignores this file. Why it works this way: [ADR 0013](adr/0013-workspace.md).

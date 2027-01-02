# ADR 0013: a workspace of several repositories

- Status: accepted; US-54 has the file, the checks and the lock, and since US-55 the app, `moons serve` and `moons roles` share the lock, and a workspace takes it alone ([ADR 0014](0014-workspace-projects.md))
- Date: 2027-01-02

## Context

moons works in one project folder. People with several repositories side by side start moons in each one, and nothing connects them. US-54 to US-58 add a workspace over those repositories without turning their parent folder into one. This first step has to fix three things that are hard to change later: the file, how a repository is recognised, and who may write to it.

## Decision

### The file

1. `moons-workspace.yaml`, in the folder above the repositories, with `apiVersion: moons/v1` and a new `kind: Workspace`. A new version of `moons/v1` would touch every existing file and gain nothing.
2. It has an `id` and `projects`, each with a name, a `path`, and optionally a `remote` and a `plan`. Paths are relative and stay below the workspace folder. Unknown fields are refused.
3. **Only `moons workspace …` commands read it,** in the current folder or `--root`. `moons` never looks for it, so nothing changes for a single project.

### Which folders are accepted

4. Only the listed ones. Nothing is searched, cloned, fetched or created.
5. Refused, with both projects named when there are two: a path that is absolute or has `..` past the workspace; a link that leads outside; a folder that isn't the top of a repository; a worktree whose Git folder is outside; one repository inside another; the same repository twice, also as a worktree, through a link or in another letter case.
6. A second clone of the same remote is allowed, with a warning.
7. One refused project never hides another.

### How a repository is recognised

8. By its name in the file, the Git folder its worktrees share (`gitinspect.RepositoryID`) and its `remote`, when set. The ID comes from the folder's path, so a repository that was replaced by another one in the same place has the same ID: only `remote` tells them apart.
9. `remote` is compared with `origin` as host and path, whatever the protocol. A user or password in the address is never printed.

### What the commands do

10. `validate` checks the file and the folders. `doctor` adds the branch, the number of changed files, the moons, the plan and whether `moons serve` runs there. Both only read: no model, no network, no file written, no Git lock.
11. A plan folder without `plan.yml` is "for people only". It is never work to hand out.
12. `doctor` doesn't say that the moons app is open. The only sign today is `goals.lock`, and testing that lock, even for a moment, can make a moons that starts right then skip closing its old goals. It says that it didn't check.

### One writer per repository

13. A lock file per repository, `locks/<repository ID>.lock` in moons' state folder, so that all its worktrees share it. Ordinary sessions hold it **shared**, because several can run side by side: the app, `moons serve`, and `moons roles assign`, `release` and `done` while they run. A workspace needs it **alone**.
14. Taking it never waits: it works or says that another moons has the repository. The system frees it when the process ends, also after a crash, so there is no old lock to take over and no process is ever stopped for one.
15. Before each write, the holder checks that the file is still the one it locked. A deleted and recreated lock file counts as lost.
16. Where the lock can't work (a disk that can't lock files, no Git 2.38), a workspace is refused. An ordinary session logs a warning and goes on as before: people without a workspace don't need the lock.
17. `goals.lock` stays as it is. It is per worktree, and an older moons waits on it without a message, so a workspace must not hold it alone.

## Limits

- A task on another machine takes no lock: it works in its own new clone and only pushes its branch.
- `moons pause`, `resume`, `tasks prune` and the other commands that only write moons' own files don't take it: they are meant to work beside a session.
- moons up to this version doesn't know the lock and can't be stopped by it. Nor can Git, an editor or another tool.
- The lock is per user and machine: two accounts, or a folder shared over a network, aren't covered.
- "ok" means that the folder was found and can be read. It isn't permission to work there, and a worktree is still not a sandbox.

## Alternatives

- **Finding the file by itself:** `moons` in a parent folder would start to behave differently.
- **A lock inside the repository's Git folder:** it would put moons' files where Git keeps its own.
- **A file with the process number:** after a crash someone has to decide whether it is old, and numbers are used again.

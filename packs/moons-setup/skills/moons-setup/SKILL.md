---
name: moons-setup
description: Sets up a moons team (an orchestrator and workers that run in the terminal) for the current project when development work is ready, then tells the person how to start it. Use when the person wants to build something and moons is installed, when a development plan is ready to run, or when they ask to set up or use moons. Do not use for questions about an existing moons project's code.
license: MIT
metadata:
  pack: moons-setup
  version: "0.1.0"
---

# Set up moons for a project

moons runs a team of AI agents ("moons") in the terminal: an orchestrator turns a goal into a plan and hands each step to a worker in its own git worktree. Your job is only to set the team up. The team does the building.

## 1. Check the ecosystem (once, at the start)

Run `moons doctor --json` in the project folder.

- Command not found: moons isn't installed. Tell the person to install it from https://github.com/atlana-ai-hq/atlana-moons/releases/latest (or `go install github.com/atlana-ai-hq/atlana-moons/cmd/moons@latest`), then stop using this skill. Don't install it yourself.
- `unknown command "doctor"`: moons is older than v0.10.0. Tell the person to update it the same way, then stop.
- `tools.station.found` is false (`tools.atlana` in moons up to v0.12.0, which misses a newer Station): mention that Atlana Station adds shared packs and moons, and that it is optional.
- Keep `providers`: only the ones with `"connected": true` can be used. If none is usable, tell the person to run `moons login` and stop.
- If you run in a sandbox (Codex `workspace-write`, a container), the provider CLIs may not see the person's login and look unusable. Then ask the person to run `moons doctor` in their own terminal and tell you which providers are usable, or to let the command run outside the sandbox.
- `project.state`:
  - `ready`: a team already exists (`project.moons`). Don't make another; go to step 5.
  - `invalid`: show `project.issues` and offer to fix them with `moons new … --force` or `moons init --force`.
  - `no_git` or `no_moons`: go on.

## 2. Work with the person as usual

Help with the idea, the requirements and the plan the normal way. Don't set up moons yet. Wait until there is development work ready to start: a plan to run, or the person says something like "let's build it".

## 3. Propose a team

Size it to the work. Most projects need:

- one `orchestrator` (provider `claude` or `openai`, since it needs tools);
- one `worker` per area of the work (for example frontend, backend, content), with `access: write`;
- optionally a `watcher` with `access: read` that runs the tests and reports.

Use only usable providers from step 1. Names are 2–41 lowercase letters, digits and dashes. Give each moon a one-line `purpose` and two or three `tasks`.

Show it as a short list (name, role, provider, purpose) and ask the person to confirm. Change it until they say yes. Write nothing before that.

## 4. Write it with moons init

1. Write the team spec to a temporary file outside the project, in the format of [references/team.yaml](references/team.yaml). If the work comes from an Atlana plan folder, set `plan:` to its path relative to the project.
2. Run `moons init --team <file> --dry-run --json`. If `ok` is false, fix the spec from `issues` (each has a `field` and a `code`) and run it again.
   - `provider_unavailable`: pick another usable provider, or ask the person to run `moons login <provider>`.
   - `moon_exists`: ask before adding `--force`.
3. Run `moons init --team <file> --json`, then `moons validate`.
4. Delete the temporary spec file.

## 5. Hand off

Tell the person, in a few lines:

- what was created (the moons, their roles, and that a git repository was started if `git_init` is true);
- the next step, from `next` in the init result: open a terminal in the project, run `moons`, then `/goal <what to build>` (or `/distribute` when a plan is linked);
- that each step's work comes back for their approval before it is merged.

Then stop. The work happens in moons, not in this chat.

## Rules

- Write moon files only through `moons init` or `moons new`. Never write `moon.yaml` or `moons.yaml` by hand.
- Never read, copy or print credentials, API keys or account details, and never run `moons login` for the person.
- Never install software. Say what to install and let the person do it.
- Ask before writing anything, and touch only the project folder (and your temporary spec file).
- Every command goes through your normal approval. Ask for no extra permissions.

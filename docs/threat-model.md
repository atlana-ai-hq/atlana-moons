# Threat model: where moons draws its lines

`moons` runs agents with your user's rights. This page lists each boundary it keeps, who enforces it, which tests show it, and what it does not do. [SECURITY.md](../SECURITY.md) has the full trust model and how to report a problem. A worktree keeps work apart; it is **not a sandbox**, and neither is a role, a pause or an access level.

The tests named here are deterministic: stub CLIs, temporary Git repositories, no real provider. The live checks (`TestLiveAccess`) need the owner's real CLIs and are not part of CI.

## Boundaries

### Provider CLIs (subprocesses)

- **Owner:** the provider's own CLI. Moons chooses its flags and config; the CLI enforces them.
- **Guaranteed and tested:**
  - Claude Code runs with `--setting-sources ""`, `--strict-mcp-config` and `--tools ""` unless the moon sets `access`. It never runs with `--dangerously-skip-permissions`. Tests: `claudecli` `TestAccessFlags` and `TestUnknownAccess`.
  - Codex runs with `-s read-only`, or `-s workspace-write` without the `$TMPDIR` and `/tmp` roots. Tests: `codexcli` `TestAccessFlags` and `TestAccessAskUnsupported`.
  - Each driver's access levels match one table. Tests: `cli` `TestDriverCapabilitiesMatchTable` and `TestDriverToolsMatchTable`.
- **Not enforced by moons:** what the CLI does inside the access it was given, its network use, and whether it honours its flags. A CLI update can change these; `TestLiveAccess` rechecks them by hand.

### Roles, access and the permission prompt

- **Owner:** `internal/role` decides what a moon may do. The driver passes the allowed tools; `permmcp` asks the person about any other tool call.
- **Guaranteed and tested:**
  - A role limits scripts and MCP tools to those marked `read_only`. Tests: `TestRoleStopsWritingScripts`, `TestRoleLimitsMCPTools` and `TestRoleMemoryNameIsNoExemption`.
  - A custom role only narrows. Tests: `TestCustomRoleNarrows` and `TestCustomRoleLimitsTools`.
  - A call outside the allowed tools is asked or denied. Tests: `TestRoleAnswersPermissionRequests` and `permmcp` `TestAsk`.
  - Access applies to the moon's own folder: its worktree for a worker. Tests: `TestTurnAccess`, `TestCheckWritePath` and `TestWorktreeFreesOnlyTheWorker`.
- **Not enforced:** `read_only` is the author's claim about a script or tool. Shell commands that a person approves run with their full rights.

### Scripts, MCP servers and packs

- **Owner:** `scripts.Gate` for scripts and MCP servers; the `ops` dispatcher for packs.
- **Guaranteed and tested:**
  - Nothing runs before a person approves it. Approvals are HMAC-signed per user and project, and cover every file of the moon. Tests: `TestUserApprovalsRejectBadMAC`, `TestHashCoversEveryMoonFile`, `TestSwapAfterApprovalIsRefused`, `TestMCPGateAsksOncePerDefinition` and `TestMCPApprovalsDontApproveScripts`.
  - A pack runs only after a typed yes at a terminal. Tests: `TestGoPackPolicy` and `TestOpPackScenario`.
  - Scripts get no API keys. Test: `TestScriptEnvHasNoAPIKeys`.
  - A refused operation never falls back to a shell or a model. Tests: `TestRefusedNeverRuns` and `TestNoProviderDriver`.
- **Not enforced:** once approved, a script or server runs with your rights and can reach any path or host.

### Approvals and auto-approve

- **Owner:** `approve.Queue`. Each answer is a line in `.moons/state/approvals.jsonl` with `by` set to `user` or `auto`.
- **Guaranteed and tested:**
  - `--auto-approve` is a flag on one run, never a setting. Test: `TestNoAutoWithoutTheFlag`.
  - Auto mode never lifts a pause. Tests: `TestAutoMergeKeepsAWatcherPause`, and the paused case in `TestAutoAllow`.
  - Auto mode never merges a fix or a conflict resolver. Test: `TestFixIsNeverAutoApproved`.
  - A merge takes only the commit the task reported. A branch that moved since is refused with `branch_moved`, and the approval keeps waiting. Test: `TestApproveRefusals`.
  - Merges run one at a time, and one never aborts another. Tests: `TestConcurrentMerges`, `TestAbortLeavesOtherMerges` and `TestApproveTwiceAtOnce`.
  - After a stop between a merge and its record, the merge is found from Git and only a person's `/approve` records it. Tests: `TestRecoverMergedTask`, `TestRecoverMergedTaskIsNotAuto`, `TestRecoverKeepsOtherStates`, `TestRecoverNeedsThisTasksMerge` and `TestRecoverKeepsLaterCommits`. See [ADR 0005](adr/0005-merge-recovery.md).
- **What auto mode does approve:** plans, delegations, proposed moon files, merges, and file and command prompts from a moon working in its worktree. It never approves scripts, MCP servers or packs.
- **Identity:** `user` means whoever runs moons under the local account. There is no other identity, and the log is not signed.

### Remote workers (SSH)

- **Owner:** SSH authenticates the host (`ssh -T -o BatchMode=yes`). Moons checks what comes back.
- **Guaranteed and tested:**
  - The worker pushes only `moons/task-<id>`. Test: `TestTaskRunRefusesOtherBranches`.
  - The worker refuses API-key moons and approves nothing.
  - A secret is never pushed. Test: `TestTaskRunSecretIsNotPushed`.
  - The approving side fetches the branch, checks its tip and scans for secrets before merging. Tests: `TestRemoteFetchIsChecked` and `TestRemoteBaseNotPushed`.
- **Not enforced:** what the worker host itself does. It runs the moon with that host's rights.

### Remote PRs

- **Owner:** `remotepr.Publisher`, through `git` and `gh`.
- **Guaranteed and tested:**
  - Only `moons/pr-<id>` is pushed, never with force, and an existing branch is refused. Test: `TestPublishRefuses`.
  - `merge: on_green` merges with `--match-head-commit`, and only once every check is green and no review is pending. Tests: `TestMergeOnGreen` and `TestMergeStops`.
  - A branch pushed before a stop has its PR found or opened, never a second one. Test: `TestPublishAfterAStop`.
- **Not enforced:** gh's own credentials and permissions. Moons never reads them. `on_green` watching doesn't survive a restart; the PR then waits for a person.

### Delegated resources

- **Owner:** `goal.Planner` for budgets, and `task.Supervisor` for `tasks.max_running`.
- **Guaranteed and tested:**
  - A goal stops when its tasks reach its budget, and no new step starts. Tests: `TestGoalStopsAtItsBudget` and `TestNextStepOverBudget`.
  - Sub-goals count toward every parent. Test: `TestSubGoalRunsAndReportsBack`.
  - Tokens spent after the stop still count. Test: `TestBudgetOverrunIsCounted`.
  - Running tasks are capped. Test: `TestMaxRunning`.
  - Cancelling keeps the work. Tests: `TestCancelKeepsWorkAsWip` and `TestRemoteCancel`.
- **Not enforced:** a hard cap. The budget is soft: every running task finishes its turn, and providers report usage only after a turn, so tokens can't be reserved.

### Untrusted text

- **Owner:** `termtext` and `watch`.
- **Guaranteed and tested:**
  - Escape and control characters are removed from model output, tool output and channel text before they are shown.
  - Channel summaries reach other moons marked as untrusted.
  - Known secret shapes pause a moon and are never committed or sent. Tests: `TestSecretInMessageIsNotSent`, `TestSecretPausesAndCommitsNothing` and `TestSecretInWorkPauses`. An alert never quotes the secret it found.
- **Not enforced:** secrets in other shapes, and commits an agent makes itself with `git commit` during a turn: the check reads only what moons commits. A tool that needs no approval may already have run by the time its alert shows.

## Scenarios

- **Malicious pack or moon.**
  - Defense: nothing runs before your approval, an approval covers every file, a changed file asks again, and an approvals file copied from elsewhere approves nothing.
  - Remaining risk: whatever you approve runs with your rights.
- **Untrusted agent output.** Model replies, tool output and summaries are data, not instructions to moons.
  - A goal's plan and each step need your approval, unless you chose "approve the rest" for that goal or started moons with `--auto-approve`.
  - Remaining risk: in auto mode, an agent's plan runs without asking.
- **Remote worker.**
  - Defense: SSH authenticates the host, and moons checks the pushed tip and scans it for secrets before merging.
  - Remaining risk: a compromised worker host can still push a branch that passes those checks.
- **Stale approval.**
  - A script or MCP approval covers exact bytes, so a change asks again.
  - A merge approval covers the reported commit.
  - Remaining risk: tasks reported by an older moons have no recorded commit, and merge as before.
- **Leaked credential.**
  - Defense: API keys stay in the keychain and are never passed to scripts or arguments. A secret the watcher recognizes pauses the moon and isn't committed. Moons never reads a CLI's login.
  - Remaining risk: unrecognized secret shapes pass.
- **Unsupported provider capability.** An access level the provider can't do fails closed: `moons validate` refuses it with `access_unsupported`, and a backup model must support the same levels. Tests: `TestCapabilitiesAreShared` and `TestAccessAskUnsupported`.

## Capability matrix

| Provider, reached by | read | ask | write | Filesystem scope | Network | Backup models | Auto-approve |
| --- | --- | --- | --- | --- | --- | --- | --- |
| Claude Code, subscription | yes | yes | yes | read, edit and write rules for the moon's folder | not limited by moons | must support the same levels | answers prompts in a worktree |
| Codex, subscription | yes | no (refused) | yes | Codex's own sandbox in the moon's folder | decided by Codex's sandbox, not by moons | must support the same levels | nothing to answer: Codex can't ask |
| Any provider by API key, local model, other CLIs | no | no | no | chat only: no file or shell tools | not limited by moons | chat only | not applicable |

Notes on the matrix:

- **Bash under `ask` and `write`:** Claude Code asks about every command. A command you allow runs anywhere your user can.
- **Unsupported levels:** a level a provider can't do is refused when the moon is loaded, never downgraded.
- **Grok, Gemini and opencode:** for moons their CLIs are chat only. opencode runs with every tool denied; Gemini and Grok run in an empty or private folder ([SECURITY.md](../SECURITY.md)).

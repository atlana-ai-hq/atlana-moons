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
  - A denied call doesn't run. When the person gives no reason, the model is told it didn't run, not to make it again, and to go on only with the tools it's allowed (`permmcp.Denied`); the text gives the model no new tool. Test: `permmcp` `TestDenyMessage`.
  - In the app, a permission or script question takes `y` or `n` only after the person presses Tab on it, once per question, in a chat that shows it. Text being typed never answers one. Tests: `TestTypingNeverAnswersAPermission`, `TestEachQuestionNeedsItsOwnTab` and `TestScriptQuestionOfAnotherMoon`.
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
  - Approving removes the task's folder, so it is refused (`unsaved_work`) while that folder has uncommitted changes or a commit its branch lacks. Files git ignores are deleted. Tests: `TestApproveKeepsUnsavedWork` and `TestRecoveredMergeKeepsUnsavedWork`.
  - The review of a merge (mission-control US-3) uses the same check as the merge and writes nothing to the repository: the trial merge keeps its objects in a temporary folder and isn't tried when git has a merge driver set. An approval made from a review names the task's commit, and the branch and commit it goes into; if either changed, nothing is merged (`reported_again`, `target_moved`). Like the merge itself and the commit after each turn, the check runs `git status`, which can run content filters set in the repository's git config. Tests: `TestReviewAndApproveAgree`, `TestApproveIntoNamesTheTarget`, `TestTrialMerge` and `TestReviewTaskThroughTheApp`.
  - `/approve` and `/reject` with a task's ID answer that task or nothing. Test: `TestAnswerNamedTask`.
  - Merges run one at a time, and one never aborts another. Tests: `TestConcurrentMerges`, `TestAbortLeavesOtherMerges` and `TestApproveTwiceAtOnce`.
  - After a stop between a merge and its record, the merge is found from Git and only a person's `/approve` records it. Tests: `TestRecoverMergedTask`, `TestRecoverMergedTaskIsNotAuto`, `TestRecoverKeepsOtherStates`, `TestRecoverNeedsThisTasksMerge` and `TestRecoverKeepsLaterCommits`. See [ADR 0005](adr/0005-merge-recovery.md).
  - A workflow gate is answered only by a person, never by auto mode, and keeps its request id across a restart. `moons workflow approve` takes a typed yes on a terminal. Tests: `TestGateIsForAPerson`, `TestWorkflowThroughTheApp` and `TestWorkflowCommand`.
  - A gate isn't asked on evidence that is out of date. Tests: `TestGateNeedsCurrentEvidence` and `TestWorkflowGateRefusesStaleEvidence`.
  - A workflow operation that writes and was running at a stop is never run again on its own. Test: `TestRestore`.
  - Raising, resetting or resuming the project's budget is a person's act, logged `by: user`. `moons budget` takes a typed yes on a terminal. Tests: `TestProjectBudgetThroughTheApp` and `TestBudgetCommand`.
- **What auto mode does approve:** plans, delegations, proposed moon files, merges, and file and command prompts from a moon working in its worktree. It never approves scripts, MCP servers, packs or workflow gates, and never changes a budget.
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

- **Owner:**
  - `budget.Guard` and `budget.Ledger` for every model call: project caps, the breaker, and a task's goal budgets.
  - `budget.Meter` for a moon's own and a task's budget.
  - `goal.Planner` for stopping a goal's steps.
  - `task.Supervisor` for `tasks.max_running`.
- **Guaranteed and tested:**
  - A goal stops when its tasks reach its budget, and no new step starts. Tests: `TestGoalStopsAtItsBudget` and `TestNextStepOverBudget`.
  - Sub-goals count toward every parent. Test: `TestSubGoalRunsAndReportsBack`.
  - Tokens spent after the stop still count. Test: `TestBudgetOverrunIsCounted`.
  - Running tasks are capped. Test: `TestMaxRunning`.
  - Once a cap is reached, the next model call is refused before it reaches the provider. This covers the project's tokens and calls, a task's goal and the goals above it, and a task's own budget. Tests: `TestGuardCaps`, `TestGoalBudgetStopsTaskCalls`, `TestTotalBudget` and `TestProjectBudgetThroughTheApp`.
  - Rate limits in a row open a breaker that survives a restart and a reset, and only a person closes. Test: `TestBreaker`.
  - A call with no usage reported, or cut short, counts an estimate, never nothing. Test: `TestGuardEstimatesMissingUsage`.
  - A `budget.json` that can't be read stops every call. Test: `TestLedgerFile`.
  - Cancelling keeps the work. Tests: `TestCancelKeepsWorkAsWip` and `TestRemoteCancel`.
- **Not enforced:**
  - A hard cap. Every cap refuses the next call, but a call already running finishes. Providers report usage only at the end, so one call may end past a cap, and cancelling doesn't stop the provider's billing. See [ADR 0006](adr/0006-workflows-and-budgets.md) for each driver.
  - Calls on remote workers, and a second moons process on the same project, aren't checked against this project's ledger.

### Workspace (several repositories)

- **Owner:** `internal/workspace` for the folders and the lock ([ADR 0013](adr/0013-workspace.md)), `cli/workspaceserve.go` and `cli/workspacetasks.go` for running the projects ([ADR 0014](adr/0014-workspace-projects.md)), and `cli/workspacegoal.go` and `cli/workspacegoalrun.go` for goals ([ADR 0015](adr/0015-workspace-goals.md)).
- **Guaranteed and tested:**
  - Only listed folders below the workspace are opened. Links and worktrees that lead outside, a repository inside another and the same repository twice are refused. Tests: `TestResolveRefusesFolders`, `TestResolveRefusesTwice` and `TestResolveIgnoresCaseWhereTheDiskDoes`.
  - With `remote` set, another repository in the same place is refused, and a password in its address isn't printed. Tests: `TestResolveReplacedRepository` and `TestNormalRemote`.
  - `validate` and `doctor` change no file, also while `moons serve` runs. Tests: `TestWorkspaceDoctor` and `TestWorkspaceDoctorWhileServing`.
  - The lock for one writer per repository lets one process have it alone, never waits, ends with its process and notices when its file was replaced. Tests: `TestLockBetweenProcesses`, `TestLockRace`, `TestLockNoticesItWasReplaced`, `TestWorkspaceKeepsSessionsOut` and `TestSessionsKeepAWorkspaceOut`.
  - Each project runs in its own process and folder. A task, its worktree, merge, log and script permissions stay there, and a name without its project is refused. Tests: `TestWorkspaceKeepsProjectsApart`, `TestWorkspaceRefusesNames` and `TestWorkspacePermissionsStayInTheirProject`.
  - An approval merges only what `show` printed: that commit, into that branch at that commit. Test: `TestWorkspaceApprovesWhatWasShown`.
  - A workspace and other sessions never have a project together, also when several start at once or one crashes. Tests: `TestWorkspaceAndSessionsExcludeEachOther` and `TestWorkspaceStartRace`.
  - The workspace screen answers nothing in its list. An answer, an event and a question's ID belong to one project and one connection ([ADR 0016](adr/0016-workspace-screen.md)). Tests: `TestWorkspaceScreen`, `TestWorkspaceOpensTheRightQuestion`, `TestWorkspaceListAnswersNothing`, `TestWorkspaceQuestionGoes` and `TestWorkspaceProjectGoes`.
  - A step for an orchestrator ([ADR 0017](adr/0017-workspace-orchestrators.md)) is planned, delegated and merged only with the person's answers, and its goal never starts twice, nor by itself after a restart. Tests: `TestGoalLeadStep`, `TestGoalLeadRestartAndCancel` and `TestGoalLeadBudget`.
  - Before each Git command that writes, moons checks the lock, the folder, the repository and its origin. A lost lock or folder also ends that project's moons within seconds. Tests: `TestWorkspaceStopsWritingWhenItLosesTheProject`, `TestWorkspaceNoticesAnotherOrigin` and `TestGuardStopsWrites`.
  - A step of a goal starts only after the merges it needs are in their branches, and in the named tag. A report never counts. Tests: `TestGoalFollowsTheMerges`, `TestGoalWaitsForTheRelease` and `TestGoalNeedsAMergeNotAWord`.
  - A step is never started twice by itself, also after a crash or with several moons looking. A goal merges nothing. Test: `TestGoalNeverStartsAStepTwice`.
- **Not enforced:** the report of a step reaches the moon of the next one, in another repository. It is marked as untrusted, and a model may still follow it. Projects aren't sealed off from each other: a moon with `write` access runs with the person's rights and could reach another project's folder. Without `remote`, a repository that was replaced before the workspace started isn't noticed. The lock can't stop an older moons, Git or any other program, and the check before a write can't cover the instant between the two.

### Untrusted text

- **Owner:** `termtext` and `watch`.
- **Guaranteed and tested:**
  - Escape and control characters are removed from model output, tool output and channel text before they are shown.
  - Channel summaries reach other moons marked as untrusted.
  - With `tasks.context: manifest`, a task's manifest reaches its moon marked as records, never instructions, without its copy of the goal. The prompt and every other message the moon was sent are still sent in full. The moon's last reply goes back as its own turn, never inside a user message. A manifest that can't be built, or one about another task, is never used. Tests: `TestManifestFedTaskTurns`, `TestManifestFallsBackToHistory` and `TestContextReplacesEarlierReplies`.
  - Known secret shapes pause a moon and are never committed or sent. Tests: `TestSecretInMessageIsNotSent`, `TestSecretPausesAndCommitsNothing` and `TestSecretInWorkPauses`. An alert never quotes the secret it found.
  - A known secret in a commit the agent made itself with `git commit` pauses the task, even if a later commit removed it, and is never merged by `/approve` or pushed by a remote worker's moons. Tests: `TestSecretInOwnCommitPauses`, `TestApproveChecksOwnCommits` and `TestTaskRunOwnCommits`.
- **Not enforced:** secrets in other shapes, in commit messages, or in files git treats as binary. An agent that can run `git push` can push its commits before the check at the end of the turn. A tool that needs no approval may already have run by the time its alert shows.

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
- **Attached terminal.** Attaching needs this user's account on the machine, over a private socket or SSH.
  - Defense: Mission Control's Git view only reads. A file must be one of the changed files and another folder can be named only by a task's ID; the contents of untracked files are never sent, and known secrets are cut out of patches and commit subjects. Test: `TestGitThroughTheApp`.
  - Remaining risk: an attached terminal can read the project's and the tasks' uncommitted changes to tracked files, with any secret in a shape the patterns don't know. It can read saved runs and their raw output too, which were cleaned of known secrets when they were saved.
- **Stale approval.**
  - A script or MCP approval covers exact bytes, so a change asks again.
  - A merge approval covers the commit your terminal showed. If the task has reported another one since, nothing is merged (`reported_again`), also from an attached terminal. Tests: `TestApproveNamesTheCommitSeen` and `TestApprovalSendsTheCommitShown`.
  - `moons tasks approve` can't know which report you read: it approves the commit the task offers when it connects.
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

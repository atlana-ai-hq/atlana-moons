package task

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// US-40: approving merges a reported task into the checked-out branch;
// rejecting sends it back to work with the user's words.

// reported starts a task on prompt and waits for its report.
func (f *fixture) reported(t *testing.T, prompt string) *Run {
	t.Helper()
	r, err := f.sup.Start(context.Background(), f.tpl(template()), prompt, FromChat("moon-a-ui"))
	if err != nil {
		t.Fatal(err)
	}
	drain(r)
	u := nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	if u.Task.Status != Reported || !u.Pending || !r.TaskPending() {
		t.Fatalf("not waiting: %+v pending %v", u.Task, u.Pending)
	}
	return r
}

func codeOf(err error) string {
	var we *worktree.Error
	var te *Error
	var ae *approve.Error
	switch {
	case errors.As(err, &we):
		return we.Code
	case errors.As(err, &te):
		return te.Code
	case errors.As(err, &ae):
		return ae.Code
	}
	return ""
}

func branchExists(t *testing.T, root, id string) bool {
	t.Helper()
	return gitT(t, root, "branch", "--list", worktree.TaskBranch(id)) != ""
}

func TestApproveMerges(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "changed\n")
		return "Changed a.txt"
	})
	f.sup.cfg.Approvals = approve.New(f.state, nil)
	r := f.reported(t, "change a.txt")
	head := gitT(t, f.root, "rev-parse", "HEAD")
	m, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "looks good")
	if err != nil {
		t.Fatal(err)
	}
	if m.Into != "main" || m.Commit == "" || m.Note != "" || m.Commit != gitT(t, f.root, "rev-parse", "HEAD") {
		t.Fatalf("%+v", m)
	}
	// --no-ff: a merge commit on top of the old HEAD.
	if parents := strings.Fields(gitT(t, f.root, "rev-list", "--parents", "-n1", "HEAD")); len(parents) != 3 || parents[1] != head {
		t.Errorf("parents %v", parents)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "a.txt")); string(b) != "changed\n" {
		t.Errorf("a.txt %q", b)
	}
	if msg := gitT(t, f.root, "log", "-1", "--format=%s"); msg != "Merge task "+r.Name()+" (moon-dev): change a.txt" {
		t.Errorf("message %q", msg)
	}
	if branchExists(t, f.root, r.Name()) {
		t.Error("branch kept")
	}
	if _, err := os.Stat(r.Tree().Path); !os.IsNotExist(err) {
		t.Errorf("worktree kept: %v", err)
	}
	u := nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Task.Status == Approved })
	if u.Pending || r.TaskPending() {
		t.Error("still pending")
	}
	if err := r.Send(context.Background(), "more"); err == nil {
		t.Error("an approved task took a turn")
	}
	log, err := approve.Log(f.state)
	if err != nil || len(log) != 1 || log[0].Answer != approve.Yes || log[0].By != approve.ByUser || log[0].TaskID != r.Name() ||
		log[0].Kind != approve.KindMerge || log[0].Note != "looks good" || log[0].AskedAt.IsZero() {
		t.Errorf("log %+v %v", log, err)
	}
	// Nothing waits any more.
	if _, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); codeOf(err) != approve.CodeGone {
		t.Errorf("approve again: %v", err)
	}
}

func TestApproveWithoutChangesJustCloses(t *testing.T) {
	f := setup(t, func(provider.Request) string { return "Nothing to do" })
	r := f.reported(t, "look around")
	head := gitT(t, f.root, "rev-parse", "HEAD")
	m, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "")
	if err != nil || m.Commit != "" {
		t.Fatalf("%+v %v", m, err)
	}
	if gitT(t, f.root, "rev-parse", "HEAD") != head || branchExists(t, f.root, r.Name()) || r.Task().Status != Approved {
		t.Error("not just closed")
	}
}

// A refused merge touches nothing, and the approval still waits.
func TestApproveRefusals(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "changed\n")
		write(t, req.Dir, "new.txt", "from the task\n")
		return "done"
	})
	r := f.reported(t, "change")
	head := gitT(t, f.root, "rev-parse", "HEAD")
	untouched := func(what string) {
		t.Helper()
		if gitT(t, f.root, "rev-parse", "HEAD") != head || !branchExists(t, f.root, r.Name()) || !r.TaskPending() || r.Task().Status != Reported {
			t.Errorf("%s: something changed", what)
		}
		if _, err := os.Stat(r.Tree().Path); err != nil {
			t.Errorf("%s: worktree gone", what)
		}
	}
	// Changes to a tracked file.
	write(t, f.root, "a.txt", "mine\n")
	if _, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); codeOf(err) != worktree.CodeDirtyCheckout || !strings.Contains(err.Error(), "commit or stash") {
		t.Errorf("dirty: %v", err)
	}
	untouched("dirty")
	if b, _ := os.ReadFile(filepath.Join(f.root, "a.txt")); string(b) != "mine\n" {
		t.Error("the user's change was touched")
	}
	gitT(t, f.root, "checkout", "--", "a.txt")
	// An untracked file where the task adds one.
	write(t, f.root, "new.txt", "mine\n")
	if _, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); codeOf(err) != worktree.CodeDirtyCheckout || !strings.Contains(err.Error(), "new.txt") {
		t.Errorf("untracked: %v", err)
	}
	untouched("untracked")
	if err := os.Remove(filepath.Join(f.root, "new.txt")); err != nil {
		t.Fatal(err)
	}
	// Detached HEAD.
	gitT(t, f.root, "checkout", "-q", "--detach")
	if _, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); codeOf(err) != worktree.CodeDirtyCheckout || !strings.Contains(err.Error(), "check out a branch") {
		t.Errorf("detached: %v", err)
	}
	untouched("detached")
	gitT(t, f.root, "checkout", "-q", "main")
	// A hook of the user's that stops the merge.
	hook := filepath.Join(f.root, ".git", "hooks", "pre-merge-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho no merges today >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); codeOf(err) != worktree.CodeMergeFailed {
		t.Errorf("hook: %v", err)
	}
	untouched("hook")
	if st := gitT(t, f.root, "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Errorf("merge left behind: %q", st)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	// A commit made after the report, outside the task's turns: approving
	// it would merge what nobody saw and the secret check never read.
	tip := r.Task().Tip
	if tip == "" || tip != gitT(t, r.Tree().Path, "rev-parse", "HEAD") {
		t.Fatalf("tip %q", tip)
	}
	write(t, r.Tree().Path, "later.txt", "unseen\n")
	gitT(t, r.Tree().Path, "add", "later.txt")
	gitT(t, r.Tree().Path, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "-m", "later")
	if _, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); codeOf(err) != worktree.CodeBranchMoved || !strings.Contains(err.Error(), "/reject") {
		t.Errorf("moved: %v", err)
	}
	untouched("moved")
	gitT(t, r.Tree().Path, "reset", "-q", "--hard", tip)
	// An untracked file elsewhere is fine.
	write(t, f.root, "notes.txt", "mine\n")
	if _, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); err != nil {
		t.Fatal(err)
	}
}

// A conflict aborts the merge and becomes the task's next turn.
func TestApproveConflict(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "task\n")
		return "turn: " + req.Messages[len(req.Messages)-1].Text
	})
	r := f.reported(t, "change a.txt")
	write(t, f.root, "a.txt", "user\n")
	gitT(t, f.root, "commit", "-qam", "user change")
	head := gitT(t, f.root, "rev-parse", "HEAD")
	_, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "")
	var c *worktree.ConflictError
	if !errors.As(err, &c) || c.Into != "main" || strings.Join(c.Files, ",") != "a.txt" {
		t.Fatalf("%v", err)
	}
	if gitT(t, f.root, "rev-parse", "HEAD") != head || gitT(t, f.root, "status", "--porcelain", "--untracked-files=no") != "" {
		t.Error("the merge wasn't aborted")
	}
	if _, err := os.Stat(filepath.Join(f.root, ".git", "MERGE_HEAD")); !os.IsNotExist(err) {
		t.Error("MERGE_HEAD left")
	}
	nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Task.Status == Working && !u.Pending })
	u := nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	if !strings.Contains(u.Report.Reply, "conflicts in: a.txt") || !strings.Contains(u.Report.Reply, "git merge main") || !u.Pending {
		t.Errorf("the conflict didn't reach the task: %+v", u.Report)
	}
}

func TestReject(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		return "turn: " + req.Messages[len(req.Messages)-1].Text
	})
	f.sup.cfg.Approvals = approve.New(f.state, nil)
	r := f.reported(t, "write the docs")
	if err := f.sup.Reject(context.Background(), r.Name(), r.TaskFacts().Commit, "  "); codeOf(err) != CodeInvalidTask {
		t.Errorf("empty: %v", err)
	}
	if err := f.sup.Reject(context.Background(), r.Name(), r.TaskFacts().Commit, "shorter, please"); err != nil {
		t.Fatal(err)
	}
	nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Task.Status == Working })
	u := nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	if u.Report.Reply != "turn: shorter, please" || !u.Pending {
		t.Errorf("%+v", u.Report)
	}
	// Same instance: the first turn is in its context.
	f.drv.mu.Lock()
	last := f.drv.reqs[len(f.drv.reqs)-1]
	f.drv.mu.Unlock()
	if len(last.Messages) < 3 || !strings.Contains(last.Messages[0].Text, "write the docs") {
		t.Errorf("not the same instance: %+v", last.Messages)
	}
	log, _ := approve.Log(f.state)
	if len(log) != 1 || log[0].Answer != approve.No || log[0].Note != "shorter, please" {
		t.Errorf("log %+v", log)
	}
	// While working, nothing waits.
	r.settleFor(settleWait) // the report comes a moment before the turn ends
	if err := r.Send(context.Background(), "go on"); err != nil {
		t.Fatal(err)
	}
	nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Task.Status == Working })
	if err := f.sup.Reject(context.Background(), r.Name(), r.TaskFacts().Commit, "again"); codeOf(err) != approve.CodeGone {
		t.Errorf("working: %v", err)
	}
	// Let that turn end before the folder goes.
	nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
}

// After a restart the approval waits again, and approving needs no /resume.
func TestApprovalRebuiltAfterRestart(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "b.txt", "b\n")
		return "added b.txt"
	})
	r := f.reported(t, "add b.txt")
	f.sup.Stop()
	sup := NewSupervisor(Config{Store: f.sup.cfg.Store, Trees: f.sup.cfg.Trees, Alerts: f.state})
	stopAtEnd(t, sup)
	if failed := sup.Restore(context.Background(), func(Task, moonspec.Moon) Template { return f.tpl(template()) }); len(failed) != 0 {
		t.Fatal(failed)
	}
	back, ok := sup.Get(r.Name())
	if !ok || back.Task().Status != Paused || !back.TaskPending() {
		t.Fatalf("restored %+v", back.Task())
	}
	if _, err := sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "b.txt")); string(b) != "b\n" || back.Task().Status != Approved {
		t.Error("not merged")
	}
	if _, paused := sup.cfg.Store.Moon(r.Name()).Paused("moon-dev"); paused {
		t.Error("pause.json left")
	}
}

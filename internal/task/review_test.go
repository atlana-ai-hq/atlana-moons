package task

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

func changing(t *testing.T) *fixture {
	return setup(t, func(req provider.Request) string {
		write(t, req.Dir, "new.txt", "task\n")
		return "done"
	})
}

// What the review says blocks a merge is what refuses it, with the same code.
func TestReviewAndApproveAgree(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(t *testing.T, f *fixture, r *Run)
		code string
	}{
		"clean":     {func(*testing.T, *fixture, *Run) {}, ""},
		"dirty":     {func(t *testing.T, f *fixture, _ *Run) { write(t, f.root, "a.txt", "mine\n") }, worktree.CodeDirtyCheckout},
		"untracked": {func(t *testing.T, f *fixture, _ *Run) { write(t, f.root, "new.txt", "mine\n") }, worktree.CodeDirtyCheckout},
		"detached":  {func(t *testing.T, f *fixture, _ *Run) { gitT(t, f.root, "checkout", "-q", "--detach") }, worktree.CodeDirtyCheckout},
		"unsaved":   {func(t *testing.T, _ *fixture, r *Run) { write(t, r.tree.Path, "left.txt", "x\n") }, worktree.CodeUnsavedWork},
		"moved": {func(t *testing.T, _ *fixture, r *Run) {
			gitT(t, r.tree.Path, "commit", "-q", "--allow-empty", "-m", "later")
		}, worktree.CodeBranchMoved},
		"no branch": {func(t *testing.T, f *fixture, r *Run) {
			gitT(t, f.root, "worktree", "remove", "--force", r.tree.Path)
			gitT(t, f.root, "branch", "-D", Branch(r.Name()))
		}, worktree.CodeMergeFailed},
	} {
		t.Run(name, func(t *testing.T) {
			f := changing(t)
			r := f.reported(t, "change")
			c.do(t, f, r)
			head := gitT(t, f.root, "rev-parse", "HEAD")
			v, err := f.sup.Review(context.Background(), r.Name())
			if err != nil || !v.Checked || v.Commit != r.TaskFacts().Commit || v.Into.Commit != head || v.Report != "done" {
				t.Fatalf("%+v %v", v, err)
			}
			if name == "clean" && (v.Commits != 1 || v.Into.Branch != "main") {
				t.Errorf("%+v", v)
			}
			got := ""
			if len(v.Blockers) > 0 {
				got = v.Blockers[0].Code
			}
			if got != c.code || v.CanApprove() != (c.code == "") {
				t.Fatalf("blockers %+v", v.Blockers)
			}
			_, err = f.sup.ApproveInto(context.Background(), r.Name(), v.Commit, v.Into, "")
			if codeOf(err) != c.code || r.TaskPending() != (c.code != "") {
				t.Errorf("approve: %v", err)
			}
		})
	}
}

// Every reason shows at once.
func TestReviewListsAllBlockers(t *testing.T) {
	f := changing(t)
	r := f.reported(t, "change")
	write(t, f.root, "a.txt", "mine\n")
	write(t, f.root, "new.txt", "mine\n")
	write(t, r.tree.Path, "left.txt", "x\n")
	if v, err := f.sup.Review(context.Background(), r.Name()); err != nil || len(v.Blockers) != 3 {
		t.Errorf("%+v %v", v.Blockers, err)
	}
}

// The branch the person saw moved, or another one is checked out now: the
// merge would go somewhere they didn't look at.
func TestApproveIntoNamesTheTarget(t *testing.T) {
	for name, move := range map[string][]string{
		"commit": {"commit", "-q", "--allow-empty", "-m", "newer"},
		"branch": {"checkout", "-q", "-b", "other"}, // at the same commit
	} {
		t.Run(name, func(t *testing.T) {
			f, ctx := changing(t), context.Background()
			r := f.reported(t, "change")
			v, err := f.sup.Review(ctx, r.Name())
			if err != nil {
				t.Fatal(err)
			}
			gitT(t, f.root, move...)
			head := gitT(t, f.root, "rev-parse", "HEAD")
			if _, err := f.sup.ApproveInto(ctx, r.Name(), v.Commit, v.Into, ""); codeOf(err) != worktree.CodeTargetMoved {
				t.Fatalf("%v", err)
			}
			if gitT(t, f.root, "rev-parse", "HEAD") != head || !r.TaskPending() {
				t.Fatal("merged, or the approval is gone")
			}
			if _, err := f.sup.ApproveInto(ctx, r.Name(), v.Commit, mission.Target{}, ""); codeOf(err) != CodeInvalidTask {
				t.Errorf("no target: %v", err)
			}
			if v, err = f.sup.Review(ctx, r.Name()); err != nil {
				t.Fatal(err)
			}
			if m, err := f.sup.ApproveInto(ctx, r.Name(), v.Commit, v.Into, ""); err != nil || m.Commit == "" {
				t.Errorf("after a new review: %+v %v", m, err)
			}
		})
	}
}

// A task that changed nothing goes nowhere, so where the project is doesn't
// matter.
func TestApproveIntoClosesAnUnchangedTask(t *testing.T) {
	f := setup(t, func(provider.Request) string { return "Nothing to do" })
	r := f.reported(t, "look")
	v, err := f.sup.Review(context.Background(), r.Name())
	if err != nil || v.Commits != 0 || !v.CanApprove() {
		t.Fatalf("%+v %v", v, err)
	}
	gitT(t, f.root, "commit", "-q", "--allow-empty", "-m", "newer")
	if m, err := f.sup.ApproveInto(context.Background(), r.Name(), v.Commit, v.Into, ""); err != nil || m.Commit != "" {
		t.Errorf("%+v %v", m, err)
	}
}

func TestReviewOfPausedRemoteAndOldTasks(t *testing.T) {
	f := changing(t)
	r := f.reported(t, "change")
	first := func() string {
		t.Helper()
		v, err := f.sup.Review(context.Background(), r.Name())
		if err != nil || len(v.Blockers) == 0 {
			t.Fatalf("%+v %v", v, err)
		}
		return v.Blockers[0].Code
	}
	set := func(change func(*Task)) { r.mu.Lock(); change(&r.t); r.mu.Unlock() }
	tip := r.Task().Tip
	set(func(k *Task) { k.Tip = "" })
	if c := first(); c != CodeCommitUnknown {
		t.Error(c)
	}
	set(func(k *Task) { k.Tip, k.Host = tip, "box" })
	if c := first(); c != CodeOtherMachine {
		t.Error(c)
	}
	set(func(k *Task) { k.Host = "" })

	st := f.sup.cfg.Store.Moon(r.Name())
	if err := st.Pause(r.Task().Moon, store.Pause{By: "user"}); err != nil {
		t.Fatal(err)
	}
	if c := first(); c != CodePaused {
		t.Error(c)
	}
	if _, err := st.Resume(r.Task().Moon); err != nil {
		t.Fatal(err)
	}
	if _, err := f.sup.Review(context.Background(), "t_000000000000"); err == nil {
		t.Error("reviewed a task that isn't there")
	}
}

// A rejection written about one report never answers another.
func TestRejectNamesTheCommitSeen(t *testing.T) {
	f, ctx := changing(t), context.Background()
	r := f.reported(t, "change")
	for _, commit := range []string{"", "nonsense"} {
		if err := f.sup.Reject(ctx, r.Name(), commit, "smaller"); codeOf(err) != CodeReportedAgain {
			t.Fatalf("%q: %v", commit, err)
		}
	}
	if !r.TaskPending() || r.TaskStatus() != string(Reported) {
		t.Fatal("answered")
	}
	if _, err := os.Stat(filepath.Join(r.tree.Path, "new.txt")); err != nil {
		t.Error(err)
	}
	if err := f.sup.Reject(ctx, r.Name(), r.TaskFacts().Commit, "smaller"); err != nil {
		t.Error(err)
	}
}

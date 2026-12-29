package task

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// Ecosystem US-2: moons can stop between the merge and the record of it.
// After a restart the merge is found from Git, nothing merges twice, and a
// person records it with /approve.

func merges(t *testing.T, root string) string {
	t.Helper()
	return gitT(t, root, "rev-list", "--count", "--merges", "HEAD")
}

// restart stops f's supervisor and restores its tasks in a new one.
func (f *fixture) restart(t *testing.T, auto bool) *Supervisor {
	t.Helper()
	f.sup.Stop()
	q := approve.New(f.state, nil)
	q.SetAuto(auto)
	sup := NewSupervisor(Config{Store: f.sup.cfg.Store, Trees: f.sup.cfg.Trees, Alerts: f.state, Approvals: q})
	stopAtEnd(t, sup)
	if failed := sup.Restore(context.Background(), func(Task, moonspec.Moon) Template { return f.tpl(template()) }); len(failed) != 0 {
		t.Fatal(failed)
	}
	return sup
}

func addsB(t *testing.T) *fixture {
	return setup(t, func(req provider.Request) string {
		write(t, req.Dir, "b.txt", "b\n")
		return "added b.txt"
	})
}

func TestRecoverMergedTask(t *testing.T) {
	for _, c := range []struct {
		name  string
		crash func(t *testing.T, f *fixture, r *Run)
	}{
		{"after git merge", func(t *testing.T, f *fixture, r *Run) {
			gitT(t, f.root, "merge", "-q", "--no-ff", "-m", mergeMessage(r.Task()), r.Task().Tip)
		}},
		{"after the branch went", func(t *testing.T, f *fixture, r *Run) {
			if _, err := f.sup.cfg.Trees.MergeTask(context.Background(), r.Name(), mergeMessage(r.Task()), r.Task().Tip); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := addsB(t)
			r := f.reported(t, "add b.txt")
			c.crash(t, f, r) // task.json still says reported
			merge := gitT(t, f.root, "rev-parse", "HEAD")
			sup := f.restart(t, false)
			back, ok := sup.Get(r.Name())
			if !ok || back.Task().Status != Paused || !back.TaskPending() {
				t.Fatalf("restored %+v", back.Task())
			}
			if p, _ := sup.cfg.Store.Moon(r.Name()).Paused("moon-dev"); !strings.Contains(p.Reason, shortSHA(merge)) {
				t.Errorf("reason %q", p.Reason)
			}
			m, err := sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "")
			if err != nil {
				t.Fatal(err)
			}
			if m.Commit != merge || back.Task().Merge != merge || back.Task().Status != Approved || !strings.Contains(m.Note, "nothing merged again") {
				t.Errorf("merged %+v, task %+v", m, back.Task())
			}
			if n := merges(t, f.root); n != "1" {
				t.Errorf("%s merges", n)
			}
			if branchExists(t, f.root, r.Name()) {
				t.Error("branch left")
			}
			log, _ := approve.Log(f.state)
			if len(log) != 1 || log[0].By != approve.ByUser {
				t.Errorf("log %+v", log)
			}
		})
	}
}

// Auto mode doesn't record a merge it didn't see happen.
func TestRecoverMergedTaskIsNotAuto(t *testing.T) {
	f := addsB(t)
	r := f.reported(t, "add b.txt")
	gitT(t, f.root, "merge", "-q", "--no-ff", "-m", mergeMessage(r.Task()), r.Task().Tip)
	sup := f.restart(t, true)
	sup.AutoApprove()
	if u := noted(t, sup, r.Name()); !strings.Contains(u.Note, "leaves recording it to you") || !u.Pending {
		t.Fatalf("note %q", u.Note)
	}
	if back, _ := sup.Get(r.Name()); back.Task().Status == Approved {
		t.Error("recorded without a person")
	}
}

// A pause someone made survives the restart, and a task whose worktree went
// without a merge still fails as before.
func TestRecoverKeepsOtherStates(t *testing.T) {
	f := addsB(t)
	r := f.reported(t, "add b.txt")
	gitT(t, f.root, "merge", "-q", "--no-ff", "-m", mergeMessage(r.Task()), r.Task().Tip)
	if err := f.sup.cfg.Store.Moon(r.Name()).Pause("moon-dev", store.Pause{By: "user"}); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	r.syncPauseLocked()
	r.saveLocked()
	r.mu.Unlock()
	sup := f.restart(t, false)
	if p, _ := sup.cfg.Store.Moon(r.Name()).Paused("moon-dev"); p.By != "user" {
		t.Errorf("pause %+v", p)
	}

	g := addsB(t)
	lost := g.reported(t, "add b.txt")
	if err := g.sup.cfg.Trees.DiscardTask(context.Background(), lost.Name()); err != nil {
		t.Fatal(err)
	}
	sup = g.restart(t, false)
	if back, _ := sup.Get(lost.Name()); back.Task().Status != Failed {
		t.Errorf("status %s", back.Task().Status)
	}
}

// A merge commit that names another task, or a merge made by hand, isn't
// taken for this task's.
func TestRecoverNeedsThisTasksMerge(t *testing.T) {
	f := addsB(t)
	r := f.reported(t, "add b.txt")
	gitT(t, f.root, "merge", "-q", "--no-ff", "-m", "Merge branch by hand", r.Task().Tip)
	sup := f.restart(t, false)
	if p, _ := sup.cfg.Store.Moon(r.Name()).Paused("moon-dev"); strings.Contains(p.Reason, "merging this task") {
		t.Errorf("reason %q", p.Reason)
	}
}

// Two approvals of one task at once merge it once.
func TestApproveTwiceAtOnce(t *testing.T) {
	f := addsB(t)
	f.sup.cfg.Approvals = approve.New(f.state, nil)
	r := f.reported(t, "add b.txt")
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs {
		wg.Go(func() { _, errs[i] = f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "") })
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Errorf("errors %v", errs)
	}
	if n := merges(t, f.root); n != "1" {
		t.Errorf("%s merges", n)
	}
	if log, _ := approve.Log(f.state); len(log) != 1 {
		t.Errorf("log %+v", log)
	}
}

// Commits on the branch after the merged one are nobody's approval: the
// merge is recorded, and the branch is kept.
func TestRecoverKeepsLaterCommits(t *testing.T) {
	f := addsB(t)
	r := f.reported(t, "add b.txt")
	gitT(t, f.root, "merge", "-q", "--no-ff", "-m", mergeMessage(r.Task()), r.Task().Tip)
	write(t, r.Tree().Path, "later.txt", "unseen\n")
	gitT(t, r.Tree().Path, "add", "later.txt")
	gitT(t, r.Tree().Path, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "-m", "later")
	sup := f.restart(t, false)
	m, err := sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(m.Note, "it was kept") || !branchExists(t, f.root, r.Name()) || merges(t, f.root) != "1" {
		t.Errorf("merged %+v", m)
	}
}

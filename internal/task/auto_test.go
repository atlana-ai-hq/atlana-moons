package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// US-41: with --auto-approve a task merges as soon as it reports, and the
// chat that delegated it is told.

func (f *fixture) auto(t *testing.T) {
	t.Helper()
	q := approve.New(f.state, nil)
	q.SetAuto(true)
	f.sup.cfg.Approvals = q
	f.sup.AutoApprove()
}

func noted(t *testing.T, s *Supervisor, id string) Update {
	t.Helper()
	return nextUpdate(t, s, id, func(u Update) bool { return u.Note != "" })
}

func start(t *testing.T, f *fixture, prompt string) *Run {
	t.Helper()
	r, err := f.sup.Start(context.Background(), f.tpl(template()), prompt, FromChat("moon-a-ui"))
	if err != nil {
		t.Fatal(err)
	}
	drain(r)
	return r
}

func TestAutoMerge(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "changed\n")
		return "Changed a.txt"
	})
	f.auto(t)
	r := start(t, f, "change a.txt")
	u := noted(t, f.sup, r.Name())
	if !strings.Contains(u.Note, "auto-approved: merge merge task "+r.Name()) || !strings.Contains(u.Note, "is merged into main") || u.Pending {
		t.Fatalf("note %q pending %v", u.Note, u.Pending)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "a.txt")); string(b) != "changed\n" || r.Task().Status != Approved {
		t.Error("not merged")
	}
	log, _ := approve.Log(f.state)
	if len(log) != 1 || log[0].By != approve.ByAuto || log[0].Answer != approve.Yes {
		t.Errorf("log %+v", log)
	}
}

// A refused merge isn't forced: it waits for /approve.
func TestAutoMergeRefusedWaits(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "changed\n")
		return "done"
	})
	f.auto(t)
	write(t, f.root, "a.txt", "mine\n") // uncommitted
	r := start(t, f, "change a.txt")
	u := noted(t, f.sup, r.Name())
	if !strings.Contains(u.Note, "dirty_checkout") || !strings.Contains(u.Note, "It waits for /approve") || !u.Pending || !r.TaskPending() {
		t.Fatalf("note %q", u.Note)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "a.txt")); string(b) != "mine\n" {
		t.Error("the user's change was touched")
	}
	gitT(t, f.root, "checkout", "--", "a.txt")
	if _, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); err != nil {
		t.Fatal(err)
	}
}

// A conflict goes back to the task, as with /approve; after two in a row,
// auto-approve leaves it to the user.
func TestAutoMergeConflicts(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "task "+time.Now().String()+"\n")
		return "turn"
	})
	gate := make(chan struct{})
	f.drv.gate = gate
	f.auto(t)
	r := start(t, f, "change a.txt")
	// The user changes a.txt after the task branched: every merge conflicts.
	write(t, f.root, "a.txt", "user\n")
	gitT(t, f.root, "commit", "-qam", "user change")
	close(gate)
	for i := 0; i < maxAutoConflicts; i++ {
		if u := noted(t, f.sup, r.Name()); !strings.Contains(u.Note, "merge_conflict") || !strings.Contains(u.Note, "next prompt") {
			t.Fatalf("conflict %d: %q", i, u.Note)
		}
	}
	if u := noted(t, f.sup, r.Name()); !strings.Contains(u.Note, "auto-approve leaves it to you") || !u.Pending {
		t.Fatalf("stop: %q", u.Note)
	}
	if r.Task().Status != Reported || !branchExists(t, f.root, r.Name()) {
		t.Error("forced")
	}
	if st := gitT(t, f.root, "status", "--porcelain", "--untracked-files=no"); st != "" {
		t.Errorf("merge left behind: %q", st)
	}
}

// A pause the watcher made is never lifted to merge.
func TestAutoMergeKeepsAWatcherPause(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "b.txt", "b\n")
		return "added b.txt"
	})
	r := f.reported(t, "add b.txt")
	st := f.sup.cfg.Store.Moon(r.Name())
	if err := st.Pause("moon-dev", store.Pause{By: "watcher", Reason: "a key"}); err != nil {
		t.Fatal(err)
	}
	_ = r.Send(context.Background(), "") // follows pause.json
	if r.Task().Status != Paused || !r.TaskPending() {
		t.Fatalf("%+v", r.Task())
	}
	f.sup.cfg.Approvals.SetAuto(true)
	f.sup.AutoApprove()
	if u := noted(t, f.sup, r.Name()); !strings.Contains(u.Note, "is paused") || !u.Pending {
		t.Fatalf("note %q", u.Note)
	}
	if _, paused := st.Paused("moon-dev"); !paused || !branchExists(t, f.root, r.Name()) {
		t.Error("the pause was lifted or the task merged")
	}
}

// What waits from the last run merges at start.
func TestAutoMergeAfterRestart(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "b.txt", "b\n")
		return "added b.txt"
	})
	r := f.reported(t, "add b.txt")
	f.sup.Stop()
	q := approve.New(f.state, nil)
	q.SetAuto(true)
	sup := NewSupervisor(Config{Store: f.sup.cfg.Store, Trees: f.sup.cfg.Trees, Alerts: f.state, Approvals: q})
	stopAtEnd(t, sup)
	if failed := sup.Restore(context.Background(), func(Task, moonspec.Moon) Template { return f.tpl(template()) }); len(failed) != 0 {
		t.Fatal(failed)
	}
	sup.AutoApprove()
	if u := noted(t, sup, r.Name()); !strings.Contains(u.Note, "is merged into main") {
		t.Fatalf("note %q", u.Note)
	}
	if b, _ := os.ReadFile(filepath.Join(f.root, "b.txt")); string(b) != "b\n" {
		t.Error("not merged")
	}
}

// Without the flag nothing is answered for the user.
func TestNoAutoWithoutTheFlag(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "b.txt", "b\n")
		return "added b.txt"
	})
	f.sup.AutoApprove() // the queue isn't in auto mode
	r := f.reported(t, "add b.txt")
	time.Sleep(50 * time.Millisecond)
	if r.Task().Status != Reported || !r.TaskPending() {
		t.Error("answered without --auto-approve")
	}
}

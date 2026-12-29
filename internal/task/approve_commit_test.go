package task

import (
	"context"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// An approval decided on one report never merges another: the task was sent
// back and reported again meanwhile.
func TestApproveNamesTheCommitSeen(t *testing.T) {
	n := 0
	f := setup(t, func(req provider.Request) string {
		n++
		write(t, req.Dir, "a.txt", strings.Repeat("v", n)+"\n")
		return "done"
	})
	ctx := context.Background()
	r := f.reported(t, "change")
	seen := r.TaskFacts().Commit
	if err := f.sup.Reject(ctx, r.Name(), r.TaskFacts().Commit, "again"); err != nil { // another terminal
		t.Fatal(err)
	}
	u := nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	now := r.FactsAt(u.Task).Commit
	before := gitT(t, f.root, "rev-parse", "HEAD")
	for _, commit := range []string{seen, "", "nonsense"} {
		_, err := f.sup.Approve(ctx, r.Name(), commit, "")
		if codeOf(err) != CodeReportedAgain || !strings.Contains(err.Error(), now[:7]) {
			t.Fatalf("commit %q: %v", commit, err)
		}
		// The terminal hears again what the task offers.
		if u := nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Pending }); r.FactsAt(u.Task).Commit != now {
			t.Errorf("told %q", r.FactsAt(u.Task).Commit)
		}
	}
	if gitT(t, f.root, "rev-parse", "HEAD") != before || !r.TaskPending() {
		t.Fatal("merged, or the approval is gone")
	}
	if m, err := f.sup.Approve(ctx, r.Name(), now, ""); err != nil || m.Commit == "" {
		t.Fatalf("%+v %v", m, err)
	}
}

// A task from an older moons has no recorded commit; the terminal saw none.
func TestApproveWithoutARecordedCommit(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "v\n")
		return "done"
	})
	r := f.reported(t, "change")
	r.mu.Lock()
	r.t.Tip = ""
	r.mu.Unlock()
	if m, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); err != nil || m.Commit == "" {
		t.Fatalf("%+v %v", m, err)
	}
}

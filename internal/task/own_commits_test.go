package task

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// commitAs is the agent running git itself during its turn.
func commitAs(t *testing.T, dir, name, text, msg string) {
	t.Helper()
	write(t, dir, name, text)
	gitT(t, dir, "add", name)
	gitT(t, dir, "commit", "-qm", msg)
}

func (f *fixture) report(t *testing.T, prompt string) (*Run, Update) {
	t.Helper()
	r, err := f.sup.Start(context.Background(), f.tpl(template()), prompt, FromChat("moon-a-ui"))
	if err != nil {
		t.Fatal(err)
	}
	drain(r)
	return r, nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
}

// What the agent committed itself is reported, with what moons committed.
func TestOwnCommitsAreReported(t *testing.T) {
	loose := false
	f := setup(t, func(req provider.Request) string {
		commitAs(t, req.Dir, "one.md", "1\n", "one")
		commitAs(t, req.Dir, "two.md", "2\n", "two")
		if loose {
			write(t, req.Dir, "three.md", "3\n")
		}
		return "Done."
	})
	r, u := f.report(t, "write")
	head := gitT(t, r.Tree().Path, "rev-parse", "HEAD")
	slices.Sort(u.Report.Files)
	if u.Report.Commit != head || !slices.Equal(u.Report.Files, []string{"one.md", "two.md"}) || len(u.Task.Commits) != 2 || u.Task.Tip != head || u.Report.Note != "" {
		t.Fatalf("report %+v task %+v", u.Report, u.Task)
	}
	loose = true
	r, u = f.report(t, "write more")
	head = gitT(t, r.Tree().Path, "rev-parse", "HEAD")
	slices.Sort(u.Report.Files)
	if u.Report.Commit != head || !slices.Equal(u.Report.Files, []string{"one.md", "three.md", "two.md"}) || len(u.Task.Commits) != 3 || u.Task.Tip != head {
		t.Fatalf("report %+v task %+v", u.Report, u.Task)
	}
	if m, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); err != nil || m.Commit == "" {
		t.Fatalf("approve %+v %v", m, err)
	}
}

// Work merged from the project's branch isn't the task's.
func TestMergedInCommitsArentReported(t *testing.T) {
	var f *fixture
	f = setup(t, func(req provider.Request) string {
		commitAs(t, f.root, "main.md", "main\n", "on main")
		commitAs(t, req.Dir, "task.md", "task\n", "on the task")
		gitT(t, req.Dir, "merge", "-q", "--no-edit", "main")
		return "Merged main."
	})
	_, u := f.report(t, "merge main")
	if !slices.Equal(u.Report.Files, []string{"task.md"}) || len(u.Task.Commits) != 2 {
		t.Fatalf("report %+v commits %v", u.Report, u.Task.Commits)
	}
}

// A known secret in the agent's own commit pauses the task, also when a
// later commit removed it, until the history no longer has it.
func TestSecretInOwnCommitPauses(t *testing.T) {
	turns := 0
	f := setup(t, func(req provider.Request) string {
		if turns++; turns == 1 {
			commitAs(t, req.Dir, "config.go", "key "+awsKey+"\n", "config")
			commitAs(t, req.Dir, "config.go", "key from env\n", "clean up")
		}
		return "Added the config."
	})
	r, u := f.report(t, "add config")
	if u.Task.Status != Paused || u.Report.Commit != "" || len(u.Task.Commits) != 0 || strings.Contains(u.Report.Note, awsKey) || !strings.Contains(u.Report.Note, "history") {
		t.Fatalf("status %s report %+v", u.Task.Status, u.Report)
	}
	alerts, _ := watch.Last(f.state, 5)
	if len(alerts) != 1 || alerts[0].Action != watch.Paused || strings.Contains(alerts[0].Summary, awsKey) {
		t.Errorf("alerts %+v", alerts)
	}
	again := func() Update {
		t.Helper()
		if !r.settle(context.Background()) {
			t.Fatal("the turn did not end")
		}
		if _, err := f.sup.cfg.Store.Moon(r.Name()).Resume("moon-dev"); err != nil {
			t.Fatal(err)
		}
		if err := r.Send(context.Background(), "go on"); err != nil {
			t.Fatal(err)
		}
		return nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	}
	if u := again(); u.Task.Status != Paused { // resumed, but nobody rewrote it
		t.Fatalf("status %s", u.Task.Status)
	}
	gitT(t, r.Tree().Path, "reset", "-q", "--soft", r.Task().Base)
	gitT(t, r.Tree().Path, "commit", "-qm", "config")
	if u := again(); u.Task.Status != Reported || !slices.Equal(u.Report.Files, []string{"config.go"}) {
		t.Fatalf("status %s report %+v", u.Task.Status, u.Report)
	}
}

// A task that reported to an older moons is checked when it is approved.
func TestApproveChecksOwnCommits(t *testing.T) {
	f := setup(t, func(provider.Request) string { return "Done." })
	r, _ := f.report(t, "add config")
	commitAs(t, r.Tree().Path, "config.go", "key "+awsKey+"\n", "config")
	for _, tip := range []string{gitT(t, r.Tree().Path, "rev-parse", "HEAD"), ""} {
		r.mu.Lock()
		r.t.Tip = tip
		r.mu.Unlock()
		_, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "")
		if codeOf(err) != CodeInvalidTransition || strings.Contains(err.Error(), awsKey) {
			t.Fatalf("tip %q: %v", tip, err)
		}
	}
	if _, err := os.Stat(filepath.Join(f.root, "config.go")); err == nil || !r.TaskPending() {
		t.Error("merged, or the approval is gone")
	}
}

// The facts count the files of every turn, and say when there is nothing.
func TestTaskFactsOverTurns(t *testing.T) {
	turn := 0
	f := setup(t, func(req provider.Request) string {
		if turn++; turn == 2 {
			write(t, req.Dir, "a.md", "a\n")
		} else if turn == 3 {
			write(t, req.Dir, "b.md", "b\n")
		}
		return "Done."
	})
	r, u := f.report(t, strings.Repeat("é ", 300))
	if got := r.FactsAt(u.Task); !got.Unchanged || got.Files != 0 || len([]rune(got.Request)) != maxRequest {
		t.Errorf("nothing changed: %+v", got)
	}
	for _, want := range []int{1, 2, 2} { // the last turn changes nothing more
		if err := f.sup.Reject(context.Background(), r.Name(), r.TaskFacts().Commit, "go on"); err != nil {
			t.Fatal(err)
		}
		u = nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Pending })
		if got := r.FactsAt(u.Task); got.Unchanged || got.Files != want || got.File == "" {
			t.Errorf("%d files: %+v", want, got)
		}
	}
}

// The facts name the commit an approval would merge, in the same update as
// the report.
func TestTaskFacts(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.md", "a\n")
		return "Done."
	})
	r, u := f.report(t, "write")
	got := r.FactsAt(u.Task)
	if got.Commit == "" || got.Commit != u.Report.Commit || got.ParentKind != "user" || got.Approval == "" || got.Created.IsZero() || got != r.TaskFacts() {
		t.Errorf("facts %+v, report %+v", got, u.Report)
	}
	if got.Request != "write" || got.File != "a.md" || got.Files != 1 || got.Unchanged {
		t.Errorf("what it did: %+v", got)
	}
	if (Task{Host: "box", Base: "b", Tip: "t"}).Offered() != "b" || (Task{Host: "box", Base: "b", Pushed: "p"}).Offered() != "p" {
		t.Error("a remote task offers what its worker pushed, or its base")
	}
}

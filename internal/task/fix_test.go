package task

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// US-36: a watcher's alert on a task can start a fix task.

func (f *fixture) fixes(tpl Template, limit int) {
	f.sup.cfg.Fix = func(rule string) (Template, int, bool, error) {
		return tpl, limit, rule == watch.TestFail || rule == watch.DangerousCmd, nil
	}
}

func alert(id, rule, taskID string, action string) watch.Alert {
	return watch.Alert{ID: id, Rule: rule, Severity: watch.Low, Task: taskID, Summary: "failing tests in a tool's output", Action: action}
}

// fixesOf waits until task id has n fix tasks, and returns them.
func fixesOf(t *testing.T, s *Supervisor, id string, n int) []*Run {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var out []*Run
		for _, r := range s.Runs() {
			if p := r.Task().Parent; p.Kind == KindFix && p.ID == id {
				out = append(out, r)
			}
		}
		if len(out) >= n || time.Now().After(deadline) {
			if len(out) != n {
				t.Fatalf("%d fixes of %s, want %d", len(out), id, n)
			}
			return out
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// settled gives started fixes a moment, then checks there are still n.
func settled(t *testing.T, s *Supervisor, id string, n int) {
	t.Helper()
	time.Sleep(100 * time.Millisecond)
	fixesOf(t, s, id, n)
}

func finish(t *testing.T, runs ...*Run) {
	t.Helper()
	for _, r := range runs {
		nextReport(t, r)
	}
}

func nextReport(t *testing.T, r *Run) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for r.Task().Status == Working && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
}

func TestAlertStartsFix(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "fixed\n")
		return "done"
	})
	f.fixes(f.tpl(template()), 2)
	orig := f.reported(t, "change a.txt")
	id := orig.Name()

	orig.heard(alert("al_1", watch.TestFail, id, watch.Alerted))
	fix := fixesOf(t, f.sup, id, 1)[0]
	drain(fix)
	ft := fix.Task()
	if ft.FixAlert != "al_1" || ft.Parent.Chat != "moon-a-ui" || ft.Branch == orig.Task().Branch {
		t.Errorf("fix task %+v", ft)
	}
	for _, want := range []string{"test_fail", "<alert>\nfailing tests in a tool's output\n</alert>", "untrusted", orig.Task().Branch, "change a.txt"} {
		if !strings.Contains(ft.Prompt, want) {
			t.Errorf("prompt lacks %q:\n%s", want, ft.Prompt)
		}
	}
	// fixed_by is set just after the fix starts.
	got := orig.Task().FixedBy
	for deadline := time.Now().Add(5 * time.Second); len(got) == 0 && time.Now().Before(deadline); got = orig.Task().FixedBy {
		time.Sleep(10 * time.Millisecond)
	}
	if len(got) != 1 || got[0] != fix.Name() {
		t.Errorf("fixed_by %v", got)
	}
	// The fix waits for approval like any task.
	finish(t, fix)
	if fix.Task().Status != Reported || !fix.TaskPending() {
		t.Errorf("fix %s pending %v", fix.Task().Status, fix.TaskPending())
	}

	// One fix per alert.
	orig.heard(alert("al_1", watch.TestFail, id, watch.Alerted))
	settled(t, f.sup, id, 1)
	// No fix for a leaked secret, a pause, a rule without fix, or an alert
	// on a fix task.
	orig.heard(alert("al_2", watch.SecretLeak, id, watch.Alerted))
	orig.heard(alert("al_3", watch.DangerousCmd, id, watch.Paused))
	orig.heard(alert("al_4", watch.TokenBurn, id, watch.Alerted))
	fix.heard(alert("al_5", watch.TestFail, fix.Name(), watch.Alerted))
	settled(t, f.sup, id, 1)
	fixesOf(t, f.sup, fix.Name(), 0)

	// At most the limit per task.
	orig.heard(alert("al_6", watch.DangerousCmd, id, watch.Alerted))
	second := fixesOf(t, f.sup, id, 2)
	for _, r := range second {
		drain(r)
	}
	orig.heard(alert("al_7", watch.TestFail, id, watch.Alerted))
	settled(t, f.sup, id, 2)
	finish(t, second...)
}

// A fix counts toward tasks.max_running: past the cap it doesn't start.
func TestFixRespectsTheCap(t *testing.T) {
	f := setup(t, func(req provider.Request) string { return "done" })
	f.drv.gate = make(chan struct{})
	tpl := f.tpl(template())
	tpl.MaxRunning = 1
	f.fixes(tpl, 3)
	orig, err := f.sup.Start(context.Background(), tpl, "work", User)
	if err != nil {
		t.Fatal(err)
	}
	drain(orig)
	orig.heard(alert("al_1", watch.TestFail, orig.Name(), watch.Alerted))
	settled(t, f.sup, orig.Name(), 0)
	close(f.drv.gate)
	wait(t, orig, moon.EventTurnDone)
}

// --auto-approve merges the alerted task, but never the fix.
func TestFixIsNeverAutoApproved(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "x\n")
		return "done"
	})
	gate := make(chan struct{})
	f.drv.gate = gate
	f.auto(t)
	f.fixes(f.tpl(template()), 1)
	orig := start(t, f, "orig")
	orig.heard(alert("al_1", watch.TestFail, orig.Name(), watch.Alerted))
	fix := fixesOf(t, f.sup, orig.Name(), 1)[0]
	drain(fix)
	close(gate)
	u := noted(t, f.sup, fix.Name())
	if !strings.Contains(u.Note, "auto-approve leaves its merge to you") || !u.Pending {
		t.Fatalf("note %q pending %v", u.Note, u.Pending)
	}
	if fix.Task().Status != Reported {
		t.Errorf("fix is %s", fix.Task().Status)
	}
	deadline := time.Now().Add(10 * time.Second)
	for orig.Task().Status != Approved && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if orig.Task().Status != Approved {
		t.Errorf("the alerted task wasn't auto-approved: %s", orig.Task().Status)
	}
}

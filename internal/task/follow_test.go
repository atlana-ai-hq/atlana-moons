package task

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// next waits for the supervisor's next update about id that satisfies ok.
func nextUpdate(t *testing.T, s *Supervisor, id string, ok func(Update) bool) Update {
	t.Helper()
	timeout := time.After(10 * time.Second)
	for {
		select {
		case u := <-s.Updates():
			if u.Task.ID == id && ok(u) {
				return u
			}
		case <-timeout:
			t.Fatalf("no update for %s", id)
		}
	}
}

func drain(r *Run) {
	go func() {
		for range r.Events() {
		}
	}()
}

// US-39: a turn's end reports the reply, the commit and the files to the
// chat that delegated the task; the next message makes it work again.
func TestReportReachesTheParent(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "a.txt", "changed\n")
		write(t, req.Dir, "new.txt", "new\n")
		return "Changed a.txt and added new.txt"
	})
	r, err := f.sup.Start(context.Background(), f.tpl(template()), "change things", FromChat("moon-a-ui"))
	if err != nil {
		t.Fatal(err)
	}
	drain(r)
	started := nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Run != nil && u.Report == nil })
	if started.Task.Parent.Chat != "moon-a-ui" || started.Task.Status != Working {
		t.Errorf("started %+v", started.Task)
	}
	u := nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	if u.Task.Status != Reported || u.Report.Reply != "Changed a.txt and added new.txt" || u.Report.Commit == "" ||
		strings.Join(u.Report.Files, ",") != "a.txt,new.txt" || u.Report.Commit != u.Task.Commits[0] {
		t.Fatalf("%+v %+v", u.Task, u.Report)
	}
	if got := r.TaskStatus(); got != "reported" {
		t.Errorf("status %s", got)
	}
	r.settleFor(settleWait) // the report comes a moment before the turn ends
	if err := r.Send(context.Background(), "and more"); err != nil {
		t.Fatal(err)
	}
	nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Task.Status == Working })
	nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
}

func TestFailedTurnFailsTheTask(t *testing.T) {
	f := setup(t, func(provider.Request) string { return "!fail the model is gone" })
	r, err := f.sup.Start(context.Background(), f.tpl(template()), "go", User)
	if err != nil {
		t.Fatal(err)
	}
	drain(r)
	u := nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	if u.Task.Status != Failed || !strings.Contains(u.Report.Err, "the model is gone") {
		t.Fatalf("%+v %+v", u.Task, u.Report)
	}
	if err := r.Send(context.Background(), "again"); err == nil {
		t.Error("a failed task took a turn")
	}
}

func TestDiscard(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		write(t, req.Dir, "x.txt", "x\n")
		return "done"
	})
	r, err := f.sup.Start(context.Background(), f.tpl(template()), "go", User)
	if err != nil {
		t.Fatal(err)
	}
	drain(r)
	nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	id, path := r.Name(), r.Tree().Path
	if err := f.sup.Discard(context.Background(), id); !IsCode(err, CodeInvalidTransition) {
		t.Fatalf("discard before cancel: %v", err)
	}
	// Uncommitted work is kept by cancel as wip.
	write(t, r.Tree().Dir, "late.txt", "late\n")
	if err := f.sup.Cancel(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	if msg := gitT(t, f.root, "log", "-1", "--format=%s", Branch(id)); msg != "task "+id+": wip" {
		t.Errorf("branch tip %q", msg)
	}
	if err := f.sup.Discard(context.Background(), id); err != nil {
		t.Fatal(err)
	}
	nextUpdate(t, f.sup, id, func(u Update) bool { return u.Removed })
	if out, _ := exec.Command("git", "-C", f.root, "branch", "--list", Branch(id)).Output(); strings.TrimSpace(string(out)) != "" {
		t.Error("the branch is still there")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("the worktree is still there")
	}
	if _, err := os.Stat(f.sup.cfg.Store.Path(id)); !os.IsNotExist(err) {
		t.Error("the task's folder is still there")
	}
	if _, ok := f.sup.Get(id); ok {
		t.Error("still running")
	}
	if err := f.sup.Discard(context.Background(), id); !IsCode(err, CodeUnknownTask) {
		t.Errorf("second discard: %v", err)
	}
}

// After a restart, open tasks come back paused with their chats and the
// template they started from; resuming lets them go on. A task whose
// worktree is gone comes back failed; an approved one stays out.
func TestRestore(t *testing.T) {
	f := setup(t, func(req provider.Request) string {
		prompt := req.Messages[len(req.Messages)-1].Text
		return "answer to " + prompt
	})
	ctx := context.Background()
	a, err := f.sup.Start(ctx, f.tpl(template()), "first prompt", FromChat("moon-a-ui"))
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.sup.Start(ctx, f.tpl(template()), "second prompt", User)
	if err != nil {
		t.Fatal(err)
	}
	c, err := f.sup.Start(ctx, f.tpl(template()), "third prompt", User)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range []*Run{a, b, c} {
		drain(r)
		nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	}
	f.sup.Stop()
	// b loses its worktree while the app is closed; c was approved (US-40).
	if out, err := exec.Command("git", "-C", f.root, "worktree", "remove", "--force", b.Tree().Path).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	ct := c.Task()
	ct.Status = Approved
	if err := f.sup.cfg.Store.Save(ct); err != nil {
		t.Fatal(err)
	}

	// The app starts again; the template changed on disk meanwhile.
	sup := NewSupervisor(Config{Store: f.sup.cfg.Store, Trees: f.sup.cfg.Trees, Alerts: f.state})
	t.Cleanup(sup.Stop)
	var builtFrom []string
	failed := sup.Restore(ctx, func(tk Task, spec moonspec.Moon) Template {
		builtFrom = append(builtFrom, tk.ID)
		edited := template()
		edited.Goals.Purpose = "Edited after the task started."
		return f.tpl(edited)
	})
	if len(failed) != 0 {
		t.Fatalf("failed %v", failed)
	}
	runs := sup.Runs()
	if len(runs) != 2 || len(builtFrom) != 2 {
		t.Fatalf("restored %d (%v)", len(runs), builtFrom)
	}
	ra, _ := sup.Get(a.Name())
	rb, _ := sup.Get(b.Name())
	if ra == nil || rb == nil {
		t.Fatal("a task is missing")
	}
	drain(ra)
	drain(rb)
	if tk := ra.Task(); tk.Status != Paused || tk.ResumeTo != Reported || tk.Parent.Chat != "moon-a-ui" {
		t.Errorf("a %+v", tk)
	}
	if tk := rb.Task(); tk.Status != Failed {
		t.Errorf("b %+v", tk)
	}
	if got := ra.Spec().Goals.Purpose; got != "Builds features." {
		t.Errorf("restored from the edited template: %q", got)
	}
	// The chat is back.
	turns, _ := ra.mo.(*moon.Moon).Turns()
	if len(turns) != 2 || turns[0].Text != "first prompt" || turns[1].Text != "answer to first prompt" {
		t.Errorf("chat %+v", turns)
	}
	// Paused until resumed.
	if err := ra.Send(ctx, "go on"); err == nil || !strings.Contains(err.Error(), "moons resume "+a.Name()) {
		t.Errorf("send while paused: %v", err)
	}
	if err := sup.Resume(a.Name()); err != nil {
		t.Fatal(err)
	}
	if tk := ra.Task(); tk.Status != Reported {
		t.Errorf("after resume %+v", tk)
	}
	if err := ra.Send(ctx, "go on"); err != nil {
		t.Fatal(err)
	}
	u := nextUpdate(t, sup, a.Name(), func(u Update) bool { return u.Report != nil })
	if u.Report.Reply != "answer to go on" {
		t.Errorf("report %+v", u.Report)
	}
	if err := sup.Resume(a.Name()); !IsCode(err, CodeInvalidTransition) {
		t.Errorf("resume of a running task: %v", err)
	}
	// A record without its template copy can't come back.
	other := NewID()
	if err := f.sup.cfg.Store.Save(Task{V: 1, ID: other, Moon: "moon-dev", Status: Working}); err != nil {
		t.Fatal(err)
	}
	sup2 := NewSupervisor(Config{Store: f.sup.cfg.Store, Trees: &worktree.Manager{Root: f.root, LookPath: exec.LookPath, Run: f.sup.cfg.Trees.Run}})
	t.Cleanup(sup2.Stop)
	if failed := sup2.Restore(ctx, func(Task, moonspec.Moon) Template { return f.tpl(template()) }); failed[other] == nil {
		t.Errorf("failed %v", failed)
	}
}

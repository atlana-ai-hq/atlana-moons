package cli

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// counted is quiet, counting the calls that reach it.
type counted struct {
	quiet
	mu sync.Mutex
	n  int
}

func (c *counted) Stream(ctx context.Context, r provider.Request) (<-chan provider.Event, error) {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
	return c.quiet.Stream(ctx, r)
}

func (c *counted) calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func openCounted(t *testing.T, ta *taskApp, d *counted) (*session.Local, func()) {
	t.Helper()
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: ta.env, Drivers: []provider.Driver{d}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	go func() { // the moon's script, as a person would
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	return s, func() { s.Close() }
}

// turn sends text to the moon and returns how the turn ended, once the moon
// has left Running: it reports the end of a turn just before it changes its
// state, and a Send in between would find it busy.
func turn(t *testing.T, m tui.Moon, text string) moon.Event {
	t.Helper()
	if err := m.Send(context.Background(), text); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	timeout := time.After(time.Until(deadline))
	for {
		select {
		case e := <-m.Events():
			if e.Kind != moon.EventTurnDone && e.Kind != moon.EventError {
				continue
			}
			for m.State() == moon.Running {
				if time.Now().After(deadline) {
					t.Fatal("still running after the end of its turn")
				}
				time.Sleep(time.Millisecond)
			}
			return e
		case <-timeout:
			t.Fatal("no end of turn")
		}
	}
}

func errCode(err error) provider.Code {
	var pe *provider.Error
	if errors.As(err, &pe) {
		return pe.Code
	}
	return ""
}

// Deterministic-first US-4 through the app: moons.yaml budget: caps the
// project's calls; the next call is refused with no call made, the counts
// survive a restart, and only /budget project lifts it, logged as a
// person's.
func TestProjectBudgetThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	put(t, filepath.Join(ta.env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\nbudget: {max_calls: 1}\n"})
	d := &counted{}
	s, closeApp := openCounted(t, ta, d)
	dev := s.Moons()[0]
	if e := turn(t, dev, "one"); e.Kind != moon.EventTurnDone {
		t.Fatalf("%+v", e)
	}
	if e := turn(t, dev, "two"); errCode(e.Err) != provider.CodeBudgetExceeded || d.calls() != 1 {
		t.Fatalf("%+v %d calls", e, d.calls())
	}
	closeApp()

	s, closeApp = openCounted(t, ta, d)
	defer closeApp()
	dev = s.Moons()[0]
	if e := turn(t, dev, "three"); errCode(e.Err) != provider.CodeBudgetExceeded || d.calls() != 1 {
		t.Fatalf("after a restart: %+v %d calls", e, d.calls())
	}
	b := s.Delegator().(tui.Budgeter)
	out, err := b.Budget(context.Background(), nil)
	if err != nil || !strings.Contains(out, "calls 1 of 1") || !strings.Contains(out, "estimated") {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := b.Budget(context.Background(), []string{"raise", "0", "1"}); err == nil {
		t.Error("a raise to what was used")
	}
	if _, err := b.Budget(context.Background(), []string{"raise", "0", "5"}); err != nil {
		t.Fatal(err)
	}
	// The moon wasn't stopped by its own budget: it goes on at once.
	if e := turn(t, dev, "four"); e.Kind != moon.EventTurnDone || d.calls() != 2 {
		t.Fatalf("%+v %d calls", e, d.calls())
	}
	log, _ := approve.Log(ta.env.Cwd + "/.moons/state")
	if len(log) != 1 || log[0].Kind != approve.KindBudget || log[0].By != approve.ByUser {
		t.Errorf("%+v", log)
	}
}

// A task's calls are refused once its goal's budget is used, with no call
// made; the goal check reads every goal above it.
func TestGoalBudgetStopsTaskCalls(t *testing.T) {
	ta := newTaskApp(t)
	a := &App{Env: ta.env}
	gs := a.goalsDir()
	top := goal.Goal{V: 1, ID: "g_000000000001", Orchestrator: "lead", Status: goal.Running, Budget: 5000, Spent: map[string]int{"t_000000000009": 5000}}
	sub := goal.Goal{V: 1, ID: "g_000000000002", Orchestrator: "lead2", Status: goal.Running, Parent: &goal.Ref{Goal: top.ID}}
	for _, g := range []goal.Goal{top, sub} {
		if err := gs.Save(g); err != nil {
			t.Fatal(err)
		}
	}
	tk := task.Task{V: 1, ID: "t_000000000001", Moon: "dev", Status: task.Working, Parent: task.Parent{Kind: "goal", ID: sub.ID}}
	if err := a.tasksDir().Save(tk); err != nil {
		t.Fatal(err)
	}
	if err := a.goalCheck(tk.ID)(1); errCode(err) != provider.CodeBudgetExceeded || !strings.Contains(err.Error(), top.ID) {
		t.Fatalf("%v", err)
	}
	top.Budget = 9000
	gs.Save(top)
	if err := a.goalCheck(tk.ID)(1); err != nil {
		t.Errorf("%v", err)
	}
	if err := a.goalCheck("t_000000000077")(1); err != nil {
		t.Errorf("a task with no goal: %v", err)
	}
}

func TestBudgetCommand(t *testing.T) {
	ta := newTaskApp(t)
	put(t, filepath.Join(ta.env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\nbudget: {max_tokens: 50000}\n"})
	var out, errs strings.Builder
	a := &App{Stdout: &out, Stderr: &errs, Env: ta.env}
	if code := a.Run([]string{"budget"}); code != ExitOK || !strings.Contains(out.String(), "tokens 0 of 50000") {
		t.Fatalf("%d %q %q", code, out.String(), errs.String())
	}
	for _, verb := range []string{"raise", "reset", "resume"} {
		errs.Reset()
		if code := a.Run([]string{"budget", verb, "90000"}); code != ExitInvalid || !strings.Contains(errs.String(), "by a person") {
			t.Errorf("%s without a terminal: %d %q", verb, code, errs.String())
		}
	}
}

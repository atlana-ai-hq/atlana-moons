//go:build live

// Live check of the orchestrator's tools with the user's own claude login:
// claude calls list_templates and propose_plan through `moons
// orchestrator-mcp`, waits while the plan waits for the user, and goes on
// once it is approved; then it delegates step 1 (US-43), the task's merge
// is approved, and claude asks for step 2 from the report. It spends a
// little subscription usage, so it only runs with:
//
//	go test -tags live -run TestLiveGoal -v ./internal/cli
package cli

import (
	"bytes"
	"context"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/claudecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

func TestLiveGoal(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "moons")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/moons").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	orchCommand = func() []string { return []string{bin, "orchestrator-mcp"} }
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner}
	lead := "apiVersion: moons/v1\nname: moon-lead\nprovider: claude\nmodel: haiku\nrole: orchestrator\ncontext:\n  max_tokens: 60000\n" +
		"goals:\n  purpose: Splits the user's goals into tasks for the other moons.\n  tasks: [plan the work]\n"
	dev := "apiVersion: moons/v1\nname: moon-dev\nprovider: claude\nmodel: haiku\naccess: write\ncontext:\n  max_tokens: 60000\n" +
		"goals:\n  purpose: Writes code and tests for a small project.\n  tasks: [write code, write tests]\n"
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons/lead/moon.yaml": lead, "moons/dev/moon.yaml": dev, "../README.md": "a test project\n"})
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "start"}} {
		if o, err := exec.Command("git", append([]string{"-C", env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, o)
		}
	}
	var out bytes.Buffer
	// The built binary serves the permission tool too (the test binary can't).
	drv := &claudecli.Driver{LookPath: exec.LookPath, PermCommand: []string{bin, "permission-mcp"}}
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{drv}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	go func() { // the task's command prompts, as a user who says yes
		for r := range s.Approvals().Requests() {
			t.Logf("asked: %+v", r)
			r.Reply <- true
		}
	}()
	g := s.GoalState()
	name, _, err := g.Orchestrator("", "")
	if err != nil {
		t.Skipf("no orchestrator (is claude installed and logged in?): %v %s", err, out.String())
	}
	var mo tui.Moon
	for _, m := range s.Moons() {
		if m.Name() == name {
			mo = m
		} else {
			go func() {
				for range m.Events() {
				}
			}()
		}
	}
	done := make(chan moon.Event, 1)
	go func() {
		for e := range mo.Events() {
			t.Logf("%v %s", e.Kind, strings.TrimSpace(e.Text))
			if e.Kind == moon.EventTurnDone || e.Kind == moon.EventError {
				done <- e
			}
		}
	}()
	goal := "Goal: add a file hello.txt that says hello, and a shell test that checks it. Don't ask me anything: list the templates, then propose a plan of two steps."
	if err := mo.Send(context.Background(), goal); err != nil {
		t.Fatal(err)
	}
	var p tui.GoalAsk
	select {
	case p = <-g.AskUpdates():
	case e := <-done:
		t.Fatalf("the turn ended without a plan: %s %v", e.Text, e.Err)
	case <-time.After(3 * time.Minute):
		t.Fatal("no plan in 3 minutes")
	}
	t.Logf("plan: %+v", p.Steps)
	if len(p.Steps) == 0 || p.Steps[0].Template != "moon-dev" {
		t.Errorf("steps %+v", p.Steps)
	}
	// claude waits on the tool call while the user reads the plan.
	select {
	case e := <-done:
		t.Fatalf("the turn ended while the plan waited: %s %v", e.Text, e.Err)
	case <-time.After(20 * time.Second):
	}
	if err := g.Answer(context.Background(), p.ID, tui.PlanYes, "", nil); err != nil {
		t.Fatal(err)
	}
	gl, err := a.goalsDir().Get(p.Goal)
	if err != nil || gl.Request != goal || len(gl.Steps) != len(p.Steps) {
		t.Fatalf("goal %+v %v", gl, err)
	}

	// US-43: claude delegates step 1; its task's merge is approved; claude
	// gets the report and asks for step 2, which is turned down to end.
	ask := func(what string) tui.GoalAsk {
		t.Helper()
		timeout := time.After(4 * time.Minute)
		for {
			select {
			case a := <-g.AskUpdates():
				if !a.Done && a.Kind == tui.AskDelegate {
					return a
				}
			case <-timeout:
				t.Fatalf("no delegation of %s", what)
			}
		}
	}
	step := ask("step 1")
	t.Logf("delegate: %+v", step.Steps[0])
	if step.Steps[0].N != 1 {
		t.Fatalf("delegation %+v", step)
	}
	if err := g.Answer(context.Background(), step.ID, tui.PlanYes, "", nil); err != nil {
		t.Fatal(err)
	}
	d := s.Delegator()
	timeout := time.After(5 * time.Minute)
	started := map[string]bool{}
	for merged := false; !merged; {
		select {
		case u := <-d.Updates():
			if u.Task != nil && !started[u.ID] {
				started[u.ID] = true
				go func() { // the task's prompts, as a user who says yes
					for e := range u.Task.Events() {
						if e.Kind == moon.EventPermission {
							t.Logf("%s asks: %s", u.ID, e.Perm.Tool)
							e.Perm.Reply(true)
						}
					}
				}()
			}
			if u.Report != nil {
				t.Logf("task %s: %s %s", u.ID, u.Status, strings.TrimSpace(u.Report.Reply))
			}
			if u.Pending {
				if _, err := d.Approve(context.Background(), u.ID, u.Facts.Commit, ""); err != nil {
					t.Fatal(err)
				}
				merged = true
			}
		case <-timeout:
			t.Fatal("the task didn't report a change to merge")
		}
	}
	if b, err := exec.Command("git", "-C", env.Cwd, "ls-files").Output(); err != nil || !strings.Contains(string(b), "hello") {
		t.Errorf("merged files %s %v", b, err)
	}
	next := ask("step 2")
	t.Logf("next: %+v", next.Steps[0])
	if next.Steps[0].N != 2 {
		t.Errorf("delegation %+v", next)
	}
	if err := g.Answer(context.Background(), next.ID, tui.PlanNo, "that's enough for this test; stop here", nil); err != nil {
		t.Fatal(err)
	}
}

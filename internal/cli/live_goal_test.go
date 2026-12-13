//go:build live

// Live check of the orchestrator's tools with the user's own claude login:
// claude calls list_templates and propose_plan through `moons
// orchestrator-mcp`, waits while the plan waits for the user, and goes on
// once it is approved. It spends a little subscription usage, so it only
// runs with:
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
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons/lead/moon.yaml": lead, "moons/dev/moon.yaml": dev})
	var out bytes.Buffer
	// The built binary serves the permission tool too (the test binary can't).
	drv := &claudecli.Driver{LookPath: exec.LookPath, PermCommand: []string{bin, "permission-mcp"}}
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{drv}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	g := s.GoalState()
	name, err := g.Orchestrator()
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
	var p tui.PlanAsk
	select {
	case p = <-g.PlanUpdates():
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
	if err := g.AnswerPlan(context.Background(), p.ID, tui.PlanYes, "", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-done:
		if e.Kind != moon.EventTurnDone {
			t.Fatalf("turn: %v", e.Err)
		}
	case <-time.After(3 * time.Minute):
		t.Fatal("the turn didn't end after the answer")
	}
	gl, err := a.goalsDir().Get(p.Goal)
	if err != nil || gl.Request != goal || len(gl.Steps) != len(p.Steps) {
		t.Fatalf("goal %+v %v", gl, err)
	}
}

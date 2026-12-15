//go:build live

// Live check of sub-goals (US-52) with the user's own claude login: the
// orchestrator moon-lead gives its only step to the orchestrator
// moon-front, which plans that sub-goal with propose_plan and its
// goal_id. It spends a little subscription usage, so it only runs with:
//
//	go test -tags live -run TestLiveSubGoal -v ./internal/cli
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

func TestLiveSubGoal(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "moons")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/moons").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	orchCommand = func() []string { return []string{bin, "orchestrator-mcp"} }
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner}
	orch := func(name, purpose string) string {
		return "apiVersion: moons/v1\nname: " + name + "\nprovider: claude\nmodel: haiku\nrole: orchestrator\ncontext:\n  max_tokens: 60000\n" +
			"goals:\n  purpose: " + purpose + "\n  tasks: [plan the work]\n"
	}
	dev := "apiVersion: moons/v1\nname: moon-dev\nprovider: claude\nmodel: haiku\naccess: write\ncontext:\n  max_tokens: 60000\n" +
		"goals:\n  purpose: Writes code and tests for a small project.\n  tasks: [write code, write tests]\n"
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/lead/moon.yaml":  orch("moon-lead", "Splits the user's goals by area and hands each area to its orchestrator."),
		"moons/front/moon.yaml": orch("moon-front", "Plans and runs the web front end's work."),
		"moons/dev/moon.yaml":   dev,
		"moons.yaml":            "orchestrator:\n  default: moon-lead\n",
		"../README.md":          "a test project\n",
	})
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "start"}} {
		if o, err := exec.Command("git", append([]string{"-C", env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, o)
		}
	}
	var out bytes.Buffer
	drv := &claudecli.Driver{LookPath: exec.LookPath, PermCommand: []string{bin, "permission-mcp"}}
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{drv}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	g := s.GoalState()
	name, _, err := g.Orchestrator("", "")
	if err != nil || name != "moon-lead" {
		t.Skipf("no orchestrator (is claude installed and logged in?): %q %v %s", name, err, out.String())
	}
	var lead tui.Moon
	for _, m := range s.Moons() {
		if m.Name() == name {
			lead = m
		}
		go func() {
			for e := range m.Events() {
				if e.Kind == moon.EventTurnDone || e.Kind == moon.EventError {
					t.Logf("%s: %v %s", m.Name(), e.Kind, strings.TrimSpace(e.Text))
				}
			}
		}()
	}
	next := func(what string, ok func(tui.GoalAsk) bool) tui.GoalAsk {
		t.Helper()
		timeout := time.After(4 * time.Minute)
		for {
			select {
			case a := <-g.AskUpdates():
				if !a.Done && ok(a) {
					return a
				}
			case <-timeout:
				t.Fatalf("no %s", what)
			}
		}
	}
	goal := "Goal: a hello page for the web front end. Don't ask me anything: list the templates, then propose a plan of exactly one step whose template is moon-front, the front end's orchestrator; once it is approved, delegate it."
	if err := lead.Send(context.Background(), goal); err != nil {
		t.Fatal(err)
	}
	plan := next("plan from moon-lead", func(a tui.GoalAsk) bool { return a.Kind == tui.AskPlan && a.Moon == "moon-lead" })
	t.Logf("plan: %+v", plan.Steps)
	if len(plan.Steps) != 1 || plan.Steps[0].Template != "moon-front" {
		t.Fatalf("steps %+v", plan.Steps)
	}
	if err := g.Answer(context.Background(), plan.ID, tui.PlanYes, "", nil); err != nil {
		t.Fatal(err)
	}
	step := next("delegation", func(a tui.GoalAsk) bool { return a.Kind == tui.AskDelegate })
	if err := g.Answer(context.Background(), step.ID, tui.PlanYes, "", nil); err != nil {
		t.Fatal(err)
	}
	sub := next("plan from moon-front", func(a tui.GoalAsk) bool { return a.Kind == tui.AskPlan && a.Moon == "moon-front" })
	t.Logf("sub-goal plan: %+v", sub.Steps)
	if sub.Parent != plan.Goal {
		t.Errorf("sub-goal plan's parent %q, want %q", sub.Parent, plan.Goal)
	}
	child, err := a.goalsDir().Get(sub.Goal)
	if err != nil || child.Parent == nil || child.Parent.Goal != plan.Goal || child.Orchestrator != "moon-front" {
		t.Fatalf("child %+v %v", child, err)
	}
	if err := g.Answer(context.Background(), sub.ID, tui.PlanNo, "that's enough for this test; stop here", nil); err != nil {
		t.Fatal(err)
	}
}

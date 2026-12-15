//go:build live

// Live check of what the moons-setup skill does (US-53), with the user's
// own claude login: from an empty folder, moons doctor, moons init with a
// team spec and moons validate leave a project where a goal reaches the
// orchestrator and it proposes a plan. It spends a little subscription
// usage, so it only runs with:
//
//	go test -tags live -run TestLiveSetup -v ./internal/cli
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/claudecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

const liveTeam = `apiVersion: moons/v1
kind: team
orchestrator: {default: lead}
moons:
  - name: lead
    provider: claude
    model: haiku
    role: orchestrator
    max_tokens: 60000
    purpose: Plan the work into steps and hand each to the right worker.
    tasks: [Turn a goal into a plan]
  - name: builder
    provider: claude
    model: haiku
    role: worker
    access: write
    max_tokens: 60000
    purpose: Write the code and tests of a small project.
    tasks: [Write code, Write tests]
`

func TestLiveSetup(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "moons")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/moons").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	orchCommand = func() []string { return []string{bin, "orchestrator-mcp"} }
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner}
	var out bytes.Buffer
	drv := &claudecli.Driver{LookPath: exec.LookPath, Run: SystemRunner, PermCommand: []string{bin, "permission-mcp"}}
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{drv}}
	doctor := func() doctorReport {
		t.Helper()
		out.Reset()
		if code := a.Run([]string{"doctor", "--json"}); code != ExitOK {
			t.Fatalf("doctor exit %d: %s", code, out.String())
		}
		var r doctorReport
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := doctor()
	if r.Project.State != StateNoGit {
		t.Fatalf("empty folder: %+v", r.Project)
	}
	usable := false
	for _, p := range r.Providers {
		usable = usable || (p.Provider == "claude" && p.Auth == "subscription" && p.Connected)
	}
	if !usable {
		t.Skip("claude isn't usable here (is it installed and logged in?)")
	}
	spec := filepath.Join(t.TempDir(), "team.yaml")
	if err := os.WriteFile(spec, []byte(liveTeam), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if code := a.Run([]string{"init", "--team", spec}); code != ExitOK {
		t.Fatalf("init exit %d: %s", code, out.String())
	}
	t.Log(out.String())
	out.Reset()
	if code := a.Run([]string{"validate"}); code != ExitOK {
		t.Fatalf("validate exit %d: %s", code, out.String())
	}
	if r := doctor(); r.Project.State != StateReady || r.Project.Orchestrator != "lead" {
		t.Fatalf("after init: %+v", r.Project)
	}

	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	g := s.GoalState()
	name, _, err := g.Orchestrator("", "")
	if err != nil || name != "lead" {
		t.Fatalf("orchestrator %q %v", name, err)
	}
	var lead tui.Moon
	for _, m := range s.Moons() {
		if m.Name() == name {
			lead = m
		}
		go func() {
			for range m.Events() {
			}
		}()
	}
	if err := lead.Send(context.Background(), "Goal: a README for this project. Don't ask me anything: list the templates, then propose a plan of exactly one step whose template is builder."); err != nil {
		t.Fatal(err)
	}
	timeout := time.After(4 * time.Minute)
	for {
		select {
		case ask := <-g.AskUpdates():
			if ask.Done || ask.Kind != tui.AskPlan {
				continue
			}
			t.Logf("plan: %+v", ask.Steps)
			if ask.Moon != "lead" || len(ask.Steps) == 0 {
				t.Fatalf("plan %+v", ask)
			}
			if err := g.Answer(context.Background(), ask.ID, tui.PlanNo, "that's enough for this test; stop here", nil); err != nil {
				t.Fatal(err)
			}
			return
		case <-timeout:
			t.Fatal("no plan from lead")
		}
	}
}

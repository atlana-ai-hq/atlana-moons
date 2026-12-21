package cli

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/workflow"
)

const shipFlow = `apiVersion: moons/v1
kind: workflow
name: ship
steps:
  - id: look
    op: git.summary
  - id: fix
    task: dev
    prompt: append to a.txt
    needs: [look]
  - id: check
    op: git.diff
    needs: [fix]
  - id: ok
    gate: Ship it?
    needs: [check]
    require: [check]
`

// Deterministic-first US-4 through the app: the operations run through the
// real dispatcher, the task through the supervisor and its merge approval,
// and the gate waits for a person across a restart, with the same request
// id.
func TestWorkflowThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	// As moons init leaves it: the state folder is ignored, so what the app
	// saves doesn't change the files the evidence is about.
	put(t, ta.env.Cwd, map[string]string{".moons/workflows/ship.yaml": shipFlow, ".gitignore": ".moons/state/\n"})
	commitAll(t, ta.env.Cwd)
	ctx := context.Background()
	_, d, _, closeApp := ta.openWith(true) // --auto-approve: the gate still waits
	w := d.(tui.Workflower)
	if out, err := w.Workflow(ctx, "dev", nil); err != nil || !strings.Contains(out, "ship (4 steps)") {
		t.Fatalf("%q %v", out, err)
	}
	out, err := w.Workflow(ctx, "dev", []string{"run", "ship"})
	if err != nil {
		t.Fatal(err)
	}
	run := regexp.MustCompile(`w_[0-9a-f]{12}`).FindString(out)
	store := workflow.Store{Dir: ta.env.Cwd + "/.moons/state"}
	wait := func(ok func(workflow.Run) bool) workflow.Run {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for {
			r, err := store.Get(run)
			if err == nil && ok(r) {
				return r
			}
			if time.Now().After(deadline) {
				t.Fatalf("run %+v", r)
			}
			select {
			case <-d.Updates():
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	// With --auto-approve the task merges on its own; the gate doesn't.
	r := wait(func(r workflow.Run) bool {
		return r.Status == workflow.Waiting && r.Steps[3].Status == workflow.StepWaiting
	})
	if r.Steps[0].OpRun == "" || r.Steps[1].TaskID == "" || r.Steps[2].OpRun == "" {
		t.Fatalf("%+v", r.Steps)
	}
	gateID := r.Steps[3].Approval
	time.Sleep(100 * time.Millisecond)
	if r, _ := store.Get(run); r.Steps[3].Status != workflow.StepWaiting {
		t.Fatalf("auto-approve answered the gate: %+v", r.Steps[3])
	}
	closeApp()

	// After a restart the gate waits again with its id, and a person answers.
	_, d, _, closeApp = ta.openWith(false)
	defer closeApp()
	w = d.(tui.Workflower)
	if out, err := w.Workflow(ctx, "dev", []string{"status", run}); err != nil || !strings.Contains(out, "ok: waiting") {
		t.Fatalf("%q %v", out, err)
	}
	if _, err := w.Workflow(ctx, "dev", []string{"reject", run, "ok"}); err == nil {
		t.Error("a reject without why")
	}
	if _, err := w.Workflow(ctx, "dev", []string{"approve", run, "ok", "fine"}); err != nil {
		t.Fatal(err)
	}
	r = wait(func(r workflow.Run) bool { return r.Status == workflow.Done })
	if r.Steps[3].Approval != gateID {
		t.Errorf("the gate's id changed: %s, was %s", r.Steps[3].Approval, gateID)
	}
	log, _ := approve.Log(ta.env.Cwd + "/.moons/state")
	var gates []approve.Record
	for _, l := range log {
		if l.Kind == approve.KindWorkflowGate {
			gates = append(gates, l)
		}
	}
	if len(gates) != 1 || gates[0].By != approve.ByUser || gates[0].ID != gateID {
		t.Errorf("gate log %+v", gates)
	}
	if out, _ := w.Workflow(ctx, "dev", []string{"run", "nope"}); out != "" {
		t.Errorf("ran a missing workflow: %q", out)
	}
}

func commitAll(t *testing.T, dir string) {
	t.Helper()
	for _, args := range [][]string{{"add", "."}, {"commit", "-qm", "workflow"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
}

// When the files change between an operation and its gate, the gate isn't
// asked: here the state folder isn't ignored, so every save changes them.
func TestWorkflowGateRefusesStaleEvidence(t *testing.T) {
	ta := newTaskApp(t)
	put(t, ta.env.Cwd, map[string]string{".moons/workflows/look.yaml": `apiVersion: moons/v1
kind: workflow
name: look
steps:
  - {id: check, op: git.diff}
  - {id: ok, gate: "Fine?", needs: [check], require: [check]}
`})
	_, d, _, closeApp := ta.openWith(false)
	defer closeApp()
	out, err := d.(tui.Workflower).Workflow(context.Background(), "dev", []string{"run", "look"})
	if err != nil {
		t.Fatal(err)
	}
	run := regexp.MustCompile(`w_[0-9a-f]{12}`).FindString(out)
	store := workflow.Store{Dir: ta.env.Cwd + "/.moons/state"}
	deadline := time.Now().Add(20 * time.Second)
	for {
		r, _ := store.Get(run)
		if r.Status == workflow.Failed {
			if r.Steps[1].Code != workflow.CodeStale || r.Steps[1].Reruns != 1 || r.Steps[1].Approval != "" {
				t.Errorf("%+v", r.Steps)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%+v", r)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// moons workflow: list and validate read the files; approve needs a person
// at a terminal, before anything reaches moons serve.
func TestWorkflowCommand(t *testing.T) {
	ta := newTaskApp(t)
	var out, errs strings.Builder
	a := &App{Stdout: &out, Stderr: &errs, Env: ta.env}
	if code := a.Run([]string{"workflow", "validate"}); code != ExitOK || !strings.Contains(out.String(), "0 workflow(s) valid") {
		t.Fatalf("%d %q %q", code, out.String(), errs.String())
	}
	put(t, ta.env.Cwd, map[string]string{".moons/workflows/ship.yaml": shipFlow, ".moons/workflows/bad.yaml": "apiVersion: moons/v1\nkind: workflow\nname: bad\nsteps:\n  - {id: a, op: git.diff, needs: [a]}\n"})
	out.Reset()
	if code := a.Run([]string{"workflow"}); code != ExitInvalid || !strings.Contains(out.String(), "ship (4 steps)") || !strings.Contains(errs.String(), "bad.yaml") {
		t.Errorf("%d %q %q", code, out.String(), errs.String())
	}
	errs.Reset()
	if code := a.Run([]string{"workflow", "approve", "w_000000000001", "ok"}); code != ExitInvalid || !strings.Contains(errs.String(), "approved by a person") {
		t.Errorf("approve without a terminal: %d %q", code, errs.String())
	}
	errs.Reset()
	if code := a.Run([]string{"workflow", "run", "ship"}); code != ExitError || !strings.Contains(errs.String(), "no moons serve") {
		t.Errorf("%d %q", code, errs.String())
	}
	if code := a.Run([]string{"workflow", "show", "w_000000000001"}); code != ExitError {
		t.Errorf("show of a missing run: %d", code)
	}
}

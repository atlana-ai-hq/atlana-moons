package goal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

func steps(n int) []Step {
	out := make([]Step, n)
	for i := range out {
		out[i] = Step{Title: fmt.Sprintf("step %d", i+1), Template: "@moon-dev", Prompt: "do it"}
	}
	return out
}

func TestCheck(t *testing.T) {
	known := func(name string) error {
		if name != "moon-dev" {
			return errors.New("there is no moon named " + name)
		}
		return nil
	}
	got, err := Check(steps(3), known)
	if err != nil || len(got) != 3 || got[2].N != 3 || got[0].Template != "moon-dev" || got[0].Status != Planned {
		t.Fatalf("%+v %v", got, err)
	}
	for name, c := range map[string]struct {
		steps []Step
		code  string
	}{
		"none":        {nil, CodeInvalidPlan},
		"31":          {steps(31), CodeInvalidPlan},
		"no title":    {[]Step{{Template: "moon-dev", Prompt: "x"}}, CodeInvalidPlan},
		"no prompt":   {[]Step{{Title: "x", Template: "moon-dev", Prompt: "  "}}, CodeInvalidPlan},
		"no template": {[]Step{{Title: "x", Prompt: "x"}}, CodeInvalidPlan},
		"unknown":     {[]Step{{Title: "x", Template: "moon-zz", Prompt: "x"}}, CodeUnknownMoon},
	} {
		var e *Error
		if _, err := Check(c.steps, known); !errors.As(err, &e) || e.Code != c.code {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Check(steps(30), nil); err != nil {
		t.Errorf("30 steps: %v", err)
	}
}

func TestStore(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	g := Goal{ID: NewID(), Orchestrator: "moon-lead", Request: strings.Repeat("x", MaxRequest+10), Steps: steps(2), Status: Running}
	if err := s.Save(g); err != nil {
		t.Fatal(err)
	}
	got, err := s.Get(g.ID)
	if err != nil || got.V != 1 || len(got.Request) != MaxRequest || len(got.Steps) != 2 || got.Status != Running {
		t.Fatalf("%+v %v", got, err)
	}
	fi, _ := os.Stat(filepath.Join(s.Dir, "goals", g.ID, "goal.json"))
	di, _ := os.Stat(filepath.Join(s.Dir, "goals", g.ID))
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Errorf("modes %v %v", fi.Mode(), di.Mode())
	}
	if all, err := s.List(); err != nil || len(all) != 1 {
		t.Errorf("list %v %v", all, err)
	}
	if err := s.Save(Goal{ID: "../x"}); err == nil {
		t.Error("a bad id was saved")
	}
	if all, err := (Store{Dir: t.TempDir()}).List(); err != nil || all != nil {
		t.Errorf("empty: %v %v", all, err)
	}
}

type rig struct {
	p     *Planner
	queue *approve.Queue
	dir   string
}

func newRig(t *testing.T) rig {
	dir := t.TempDir()
	q := approve.New(dir, nil)
	p := NewPlanner()
	p.Store, p.Queue, p.Moon = Store{Dir: dir}, q, "moon-lead"
	p.Templates = func() ([]Template, error) {
		return []Template{{Name: "moon-dev", Role: "worker", Access: "write", Provider: "claude", Purpose: "writes code"}}, nil
	}
	p.Known = func(name string) error {
		if name != "moon-dev" {
			return errors.New("there is no moon named " + name)
		}
		return nil
	}
	p.SetRequest("build the login page")
	return rig{p, q, dir}
}

// propose calls propose_plan in the background.
func (r rig) propose(ctx context.Context, st []Step) <-chan orchmcp.Result {
	in, _ := json.Marshal(map[string]any{"steps": st})
	out := make(chan orchmcp.Result, 1)
	go func() { out <- r.p.Handle(ctx, orchmcp.Request{Tool: orchmcp.ToolProposePlan, Input: in}) }()
	return out
}

func (r rig) asked(t *testing.T) Ask {
	t.Helper()
	select {
	case a := <-r.p.Updates():
		return a
	case <-time.After(5 * time.Second):
		t.Fatal("no plan update")
	}
	return Ask{}
}

func result(t *testing.T, ch <-chan orchmcp.Result) (Plan, orchmcp.Result) {
	t.Helper()
	select {
	case res := <-ch:
		var p Plan
		if !res.IsError {
			if err := json.Unmarshal([]byte(res.Text), &p); err != nil {
				t.Fatal(err)
			}
		}
		return p, res
	case <-time.After(5 * time.Second):
		t.Fatal("propose_plan didn't return")
	}
	return Plan{}, orchmcp.Result{}
}

func TestListTemplates(t *testing.T) {
	r := newRig(t)
	res := r.p.Handle(context.Background(), orchmcp.Request{Tool: orchmcp.ToolListTemplates, Input: json.RawMessage(`{}`)})
	want := `[{"name":"moon-dev","role":"worker","access":"write","provider":"claude","purpose":"writes code","kind":""}]`
	if res.IsError || res.Text != want {
		t.Errorf("%+v", res)
	}
}

func TestApprovePlan(t *testing.T) {
	r := newRig(t)
	out := r.propose(context.Background(), steps(2))
	a := r.asked(t)
	if a.Done || a.Moon != "moon-lead" || len(a.Steps) != 2 || !validID.MatchString(a.Goal) {
		t.Fatalf("ask %+v", a)
	}
	if w := r.p.Waiting(); len(w) != 1 || w[0].ID != a.ID {
		t.Fatalf("waiting %+v", w)
	}
	if p := r.queue.Pending(); len(p) != 1 || p[0].Kind != approve.KindPlan || p[0].GoalID != a.Goal || p[0].Summary != "2 steps: step 1; step 2" {
		t.Fatalf("queue %+v", p)
	}
	if _, err := os.Stat(filepath.Join(r.dir, "goals")); !os.IsNotExist(err) {
		t.Fatal("a goal was stored before the answer")
	}
	if err := r.p.Answer(context.Background(), a.ID, approve.Yes, "looks good", nil); err != nil {
		t.Fatal(err)
	}
	plan, _ := result(t, out)
	if plan.Answer != approve.Yes || plan.Goal != a.Goal || len(plan.Steps) != 2 {
		t.Fatalf("plan %+v", plan)
	}
	g, err := r.p.Store.Get(a.Goal)
	if err != nil || g.Request != "build the login page" || g.Orchestrator != "moon-lead" || g.Status != Running || g.Steps[1].Status != Planned {
		t.Fatalf("goal %+v %v", g, err)
	}
	if done := r.asked(t); !done.Done || done.ID != a.ID {
		t.Errorf("done %+v", done)
	}
	var e *approve.Error
	if err := r.p.Answer(context.Background(), a.ID, approve.Yes, "", nil); !errors.As(err, &e) || e.Code != approve.CodeGone {
		t.Errorf("second answer: %v", err)
	}
	log, _ := approve.Log(r.dir)
	if len(log) != 1 || log[0].Answer != approve.Yes || log[0].By != approve.ByUser || log[0].Note != "looks good" || log[0].Kind != approve.KindPlan {
		t.Errorf("log %+v", log)
	}
}

func TestEditPlan(t *testing.T) {
	r := newRig(t)
	out := r.propose(context.Background(), steps(2))
	a := r.asked(t)
	bad := []Step{{Title: "x", Template: "moon-zz", Prompt: "y"}}
	if err := r.p.Answer(context.Background(), a.ID, approve.Edit, "", bad); err == nil || len(r.p.Waiting()) != 1 {
		t.Fatalf("a bad edit: %v", err)
	}
	edited := []Step{{Title: "only one", Template: "moon-dev", Prompt: "do all of it"}}
	if err := r.p.Answer(context.Background(), a.ID, approve.Edit, "", edited); err != nil {
		t.Fatal(err)
	}
	plan, _ := result(t, out)
	if plan.Answer != approve.Edit || len(plan.Steps) != 1 || plan.Steps[0].Title != "only one" || plan.Steps[0].N != 1 {
		t.Fatalf("plan %+v", plan)
	}
	if g, err := r.p.Store.Get(a.Goal); err != nil || len(g.Steps) != 1 {
		t.Errorf("goal %+v %v", g, err)
	}
}

func TestRejectPlan(t *testing.T) {
	r := newRig(t)
	out := r.propose(context.Background(), steps(2))
	a := r.asked(t)
	if err := r.p.Answer(context.Background(), a.ID, approve.No, " ", nil); err == nil {
		t.Fatal("a rejection without a reason")
	}
	if err := r.p.Answer(context.Background(), a.ID, approve.No, "split step 2", nil); err != nil {
		t.Fatal(err)
	}
	plan, _ := result(t, out)
	if plan.Answer != approve.No || plan.Note != "split step 2" || plan.Goal != "" || plan.Steps != nil {
		t.Fatalf("plan %+v", plan)
	}
	if all, _ := r.p.Store.List(); len(all) != 0 {
		t.Errorf("stored %+v", all)
	}
}

func TestInvalidGoalAsksNobody(t *testing.T) {
	r := newRig(t)
	for _, st := range [][]Step{nil, steps(31), {{Title: "x", Template: "moon-lead", Prompt: "y"}}} {
		_, res := result(t, r.propose(context.Background(), st))
		if !res.IsError {
			t.Errorf("%d steps: %+v", len(st), res)
		}
	}
	_, res := result(t, r.propose(context.Background(), []Step{{Title: "x", Template: "moon-zz", Prompt: "y"}}))
	if !strings.Contains(res.Text, `"error":"unknown_moon"`) {
		t.Errorf("unknown: %s", res.Text)
	}
	if len(r.queue.Pending()) != 0 || len(r.p.Waiting()) != 0 {
		t.Error("an invalid plan was queued")
	}
}

// The turn ends (cancelled) while the plan waits: it is withdrawn.
func TestPlanWithdrawn(t *testing.T) {
	r := newRig(t)
	ctx, cancel := context.WithCancel(context.Background())
	out := r.propose(ctx, steps(1))
	a := r.asked(t)
	cancel()
	_, res := result(t, out)
	if !res.IsError || !strings.Contains(res.Text, "cancelled") {
		t.Errorf("result %+v", res)
	}
	if done := r.asked(t); !done.Done || done.Note == "" {
		t.Errorf("done %+v", done)
	}
	if len(r.queue.Pending()) != 0 || len(r.p.Waiting()) != 0 {
		t.Error("the plan still waits")
	}
	if err := r.p.Answer(context.Background(), a.ID, approve.Yes, "", nil); err == nil {
		t.Error("a withdrawn plan was answered")
	}
}

// --auto-approve (US-41) answers a plan at once.
func TestAutoApprovePlan(t *testing.T) {
	r := newRig(t)
	r.queue.SetAuto(true)
	plan, res := result(t, r.propose(context.Background(), steps(2)))
	if res.IsError || plan.Answer != approve.Yes || plan.Goal == "" {
		t.Fatalf("%+v %+v", plan, res)
	}
	if a := r.asked(t); !a.Done || !strings.Contains(a.Note, "auto-approved: plan 2 steps") {
		t.Errorf("note %+v", a)
	}
	if _, err := r.p.Store.Get(plan.Goal); err != nil {
		t.Error(err)
	}
	log, _ := approve.Log(r.dir)
	if len(log) != 1 || log[0].By != approve.ByAuto || log[0].Kind != approve.KindPlan {
		t.Errorf("log %+v", log)
	}
}

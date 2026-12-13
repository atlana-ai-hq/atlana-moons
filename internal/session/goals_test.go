package session

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

type fakeGoals struct {
	mu      sync.Mutex
	name    string
	err     error
	plans   []tui.PlanAsk
	updates chan tui.PlanAsk
	answers []string
	steps   []tui.PlanStep
}

func (g *fakeGoals) Orchestrator() (string, error)   { return g.name, g.err }
func (g *fakeGoals) Plans() []tui.PlanAsk            { return g.plans }
func (g *fakeGoals) PlanUpdates() <-chan tui.PlanAsk { return g.updates }
func (g *fakeGoals) AnswerPlan(_ context.Context, id, answer, note string, steps []tui.PlanStep) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.answers = append(g.answers, answer+" "+id+" "+note)
	g.steps = steps
	return nil
}

// US-42 over serve/attach: waiting plans are in the snapshot, new ones and
// answered ones reach the client, and it answers them.
func TestGoalsOverTheWire(t *testing.T) {
	r := newRig(t)
	if r.attach(t).GoalState() != nil {
		t.Fatal("goals without an orchestrator side")
	}
	steps := []tui.PlanStep{{N: 1, Title: "Write it", Template: "moon-b", Prompt: "go"}}
	fg := &fakeGoals{name: "moon-a", plans: []tui.PlanAsk{{ID: "ap_1", Goal: "g_0123456789ab", Moon: "moon-a", Steps: steps}}, updates: make(chan tui.PlanAsk, 4)}
	r.srv.Sess.Goals = fg
	r.srv.Start(r.ctx)
	c := r.attach(t)
	g := c.GoalState()
	if g == nil {
		t.Fatal("no goals")
	}
	if p := g.Plans(); len(p) != 1 || p[0].Steps[0] != steps[0] {
		t.Fatalf("plans %+v", p)
	}
	if name, err := g.Orchestrator(); err != nil || name != "moon-a" {
		t.Errorf("orchestrator %q %v", name, err)
	}
	fg.updates <- tui.PlanAsk{ID: "ap_2", Moon: "moon-a", Steps: steps}
	if a := next(t, g.PlanUpdates()); a.ID != "ap_2" || len(g.Plans()) != 2 {
		t.Fatalf("update %+v plans %d", a, len(g.Plans()))
	}
	fg.updates <- tui.PlanAsk{ID: "ap_1", Moon: "moon-a", Done: true, Note: "withdrawn"}
	if a := next(t, g.PlanUpdates()); !a.Done || a.Note != "withdrawn" || len(g.Plans()) != 1 || g.Plans()[0].ID != "ap_2" {
		t.Fatalf("done %+v plans %+v", a, g.Plans())
	}
	edited := []tui.PlanStep{{N: 1, Title: "All", Template: "moon-b", Prompt: "everything"}}
	if err := g.AnswerPlan(context.Background(), "ap_2", tui.PlanEdit, "", edited); err != nil {
		t.Fatal(err)
	}
	fg.mu.Lock()
	if len(fg.answers) != 1 || fg.answers[0] != "edit ap_2 " || len(fg.steps) != 1 || fg.steps[0] != edited[0] {
		t.Errorf("answers %v steps %+v", fg.answers, fg.steps)
	}
	fg.mu.Unlock()
	fg.err = errors.New("orchestrator_tools_needed: moon-a runs on grok")
	if _, err := g.Orchestrator(); err == nil || !strings.HasPrefix(err.Error(), "orchestrator_tools_needed") {
		t.Errorf("error %v", err)
	}
}

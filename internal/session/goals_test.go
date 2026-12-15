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
	plans   []tui.GoalAsk
	updates chan tui.GoalAsk
	answers []string
	steps   []tui.PlanStep
	resumed []string
	budgets []int // SetBudget's, then Resume's
	choose  []string
	asked   []string // Orchestrator's to and open; SetBudget's orchestrator
}

func (g *fakeGoals) Resume(id string, budget int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.resumed = append(g.resumed, id)
	g.budgets = append(g.budgets, budget)
	return nil
}

func (g *fakeGoals) SetBudget(orch string, tokens int) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.budgets = append(g.budgets, tokens)
	g.asked = append(g.asked, "budget "+orch)
	return nil
}

func (g *fakeGoals) Orchestrator(to, open string) (string, []string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.asked = append(g.asked, to+" "+open)
	return g.name, g.choose, g.err
}
func (g *fakeGoals) Asks() []tui.GoalAsk            { return g.plans }
func (g *fakeGoals) AskUpdates() <-chan tui.GoalAsk { return g.updates }
func (g *fakeGoals) Answer(_ context.Context, id, answer, note string, steps []tui.PlanStep) error {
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
	fg := &fakeGoals{name: "moon-a", plans: []tui.GoalAsk{{ID: "ap_1", Goal: "g_0123456789ab", Moon: "moon-a", Steps: steps}}, updates: make(chan tui.GoalAsk, 4)}
	r.srv.Sess.Goals = fg
	r.srv.Start(r.ctx)
	c := r.attach(t)
	g := c.GoalState()
	if g == nil {
		t.Fatal("no goals")
	}
	if p := g.Asks(); len(p) != 1 || p[0].Steps[0] != steps[0] {
		t.Fatalf("plans %+v", p)
	}
	if name, choose, err := g.Orchestrator("moon-a", "moon-b"); err != nil || name != "moon-a" || choose != nil {
		t.Errorf("orchestrator %q %v %v", name, choose, err)
	}
	fg.updates <- tui.GoalAsk{ID: "ap_2", Moon: "moon-a", Steps: steps}
	if a := next(t, g.AskUpdates()); a.ID != "ap_2" || len(g.Asks()) != 2 {
		t.Fatalf("update %+v plans %d", a, len(g.Asks()))
	}
	fg.updates <- tui.GoalAsk{ID: "ap_1", Moon: "moon-a", Done: true, Note: "withdrawn"}
	if a := next(t, g.AskUpdates()); !a.Done || a.Note != "withdrawn" || len(g.Asks()) != 1 || g.Asks()[0].ID != "ap_2" {
		t.Fatalf("done %+v plans %+v", a, g.Asks())
	}
	edited := []tui.PlanStep{{N: 1, Title: "All", Template: "moon-b", Prompt: "everything"}}
	if err := g.Answer(context.Background(), "ap_2", tui.PlanEdit, "", edited); err != nil {
		t.Fatal(err)
	}
	fg.mu.Lock()
	if len(fg.answers) != 1 || fg.answers[0] != "edit ap_2 " || len(fg.steps) != 1 || fg.steps[0] != edited[0] {
		t.Errorf("answers %v steps %+v", fg.answers, fg.steps)
	}
	fg.mu.Unlock()
	// US-43: a delegation keeps its kind; a note isn't kept as waiting;
	// /resume g_… reaches the server.
	fg.updates <- tui.GoalAsk{ID: "ap_3", Kind: tui.AskDelegate, Goal: "g_0123456789ab", Moon: "moon-a", Changed: true, Steps: steps}
	if a := next(t, g.AskUpdates()); a.Kind != tui.AskDelegate || !a.Changed || len(g.Asks()) != 2 {
		t.Fatalf("delegation %+v", a)
	}
	fg.updates <- tui.GoalAsk{Kind: "note", Moon: "moon-a", Done: true, Note: "goal g_0123456789ab is done"}
	if a := next(t, g.AskUpdates()); a.Note != "goal g_0123456789ab is done" || len(g.Asks()) != 2 {
		t.Fatalf("note %+v asks %d", a, len(g.Asks()))
	}
	if err := g.Answer(context.Background(), "ap_3", tui.PlanRest, "", nil); err != nil {
		t.Fatal(err)
	}
	// US-49: the budget crosses with /goal and /resume.
	if err := g.SetBudget("moon-a", 200000); err != nil {
		t.Fatal(err)
	}
	if err := g.Resume("g_0123456789ab", 400000); err != nil {
		t.Fatal(err)
	}
	fg.mu.Lock()
	if fg.answers[1] != "rest ap_3 " || len(fg.resumed) != 1 || fg.resumed[0] != "g_0123456789ab" {
		t.Errorf("answers %v resumed %v", fg.answers, fg.resumed)
	}
	if len(fg.budgets) != 2 || fg.budgets[0] != 200000 || fg.budgets[1] != 400000 {
		t.Errorf("budgets %v", fg.budgets)
	}
	fg.mu.Unlock()
	// US-44: a proposed moon crosses with its proposal.
	fg.updates <- tui.GoalAsk{ID: "ap_4", Kind: tui.AskMoon, Moon: "moon-a", Clash: true, Proposal: &tui.MoonProposal{Name: "moon-docs", Provider: "claude", Purpose: "docs", Tasks: []string{"README"}, Role: "worker"}}
	if a := next(t, g.AskUpdates()); a.Proposal == nil || a.Proposal.Tasks[0] != "README" || !a.Clash {
		t.Fatalf("proposal %+v", a)
	}
	// US-52: to and open cross, and so does the list to choose from.
	fg.mu.Lock()
	fg.name, fg.choose = "", []string{"moon-a", "moon-c"}
	fg.mu.Unlock()
	if name, choose, err := g.Orchestrator("", "moon-b"); err != nil || name != "" || strings.Join(choose, ",") != "moon-a,moon-c" {
		t.Errorf("choose %q %v %v", name, choose, err)
	}
	fg.mu.Lock()
	if got := strings.Join(fg.asked, "|"); got != "moon-a moon-b|budget moon-a| moon-b" {
		t.Errorf("asked %q", got)
	}
	fg.mu.Unlock()
	fg.err = errors.New("orchestrator_tools_needed: moon-a runs on grok")
	if _, _, err := g.Orchestrator("", ""); err == nil || !strings.HasPrefix(err.Error(), "orchestrator_tools_needed") {
		t.Errorf("error %v", err)
	}
}

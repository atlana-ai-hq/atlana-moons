package tui

import (
	"context"
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"
)

type fakeGoals struct {
	name    string
	err     error // from Orchestrator
	ansErr  error // from AnswerPlan
	plans   []PlanAsk
	updates chan PlanAsk
	answers []string
	steps   []PlanStep
}

func (g *fakeGoals) Orchestrator() (string, error) { return g.name, g.err }
func (g *fakeGoals) Plans() []PlanAsk              { return g.plans }
func (g *fakeGoals) PlanUpdates() <-chan PlanAsk {
	if g.updates == nil {
		g.updates = make(chan PlanAsk, 16)
	}
	return g.updates
}
func (g *fakeGoals) AnswerPlan(_ context.Context, id, answer, note string, steps []PlanStep) error {
	g.answers = append(g.answers, strings.TrimSpace(answer+" "+id+" "+note))
	g.steps = steps
	return g.ansErr
}

var aPlan = PlanAsk{ID: "ap_1", Goal: "g_0123456789ab", Moon: "moon-lead", Steps: []PlanStep{
	{N: 1, Title: "Write the page", Template: "moon-dev", Prompt: "Build login.html with a form.\nKeep it small."},
	{N: 2, Title: "Test it", Template: "moon-dev", Prompt: "Add a test for the form"},
}}

func goalsModel(g Goals, d Delegator) (*Model, *fakeMoon, func(string)) {
	lead, dev := newFake("moon-lead"), newFake("moon-dev")
	opts := []Option{PlainText(), WithGoals(g)}
	if d != nil {
		opts = append(opts, WithDelegate(d))
	}
	m := New([]Moon{dev, lead}, opts...)
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	run := func(line string) {
		m.ta.Reset()
		typeText(m, line)
		_, cmd := m.Update(press("enter"))
		runAfter(m, cmd)
	}
	return m, lead, run
}

func TestGoalCommand(t *testing.T) {
	g := &fakeGoals{err: errors.New("orchestrator_missing: this project has no orchestrator")}
	m, lead, run := goalsModel(g, nil)
	run("/goal add a login page")
	if got := entriesText(m.chats["moon-dev"]); !strings.Contains(got, "orchestrator_missing") {
		t.Errorf("chat %q", got)
	}
	g.err, g.name = nil, "moon-lead"
	run("/goal add a login page")
	if m.currentName() != "moon-lead" || len(lead.sent) != 1 || lead.sent[0] != "add a login page" {
		t.Errorf("selected %s, sent %v", m.currentName(), lead.sent)
	}
	g.name = "moon-gone"
	run("/goal again")
	if got := entriesText(m.chats["moon-lead"]); !strings.Contains(got, "moon-gone isn't running") {
		t.Errorf("chat %q", got)
	}
}

// A plan shows in the orchestrator's chat; /approve from another chat
// answers it, since it is the oldest waiting.
func TestPlanShownAndApproved(t *testing.T) {
	g := &fakeGoals{name: "moon-lead"}
	m, _, run := goalsModel(g, nil)
	m.Update(planUpdateMsg{aPlan})
	m.SelectMoon("moon-lead")
	golden.RequireEqual(t, frame(m))
	m.SelectMoon("moon-dev")
	run("/approve fine")
	if strings.Join(g.answers, ",") != "yes ap_1 fine" {
		t.Fatalf("answers %v", g.answers)
	}
	if got := entriesText(m.chats["moon-dev"]); !strings.Contains(got, "plan approved: goal g_0123456789ab is stored, and moon-lead goes on") {
		t.Errorf("chat %q", got)
	}
	m.Update(planUpdateMsg{PlanAsk{ID: "ap_1", Moon: "moon-lead", Done: true}})
	run("/approve")
	if len(g.answers) != 1 || !strings.Contains(entriesText(m.chats["moon-dev"]), "nothing to approve") {
		t.Errorf("answers %v", g.answers)
	}
}

func TestPlanRejected(t *testing.T) {
	g := &fakeGoals{name: "moon-lead", plans: []PlanAsk{aPlan}} // waiting already (attach)
	m, _, run := goalsModel(g, nil)
	if got := entriesText(m.chats["moon-lead"]); !strings.Contains(got, "moon-lead proposes a plan of 2 steps") {
		t.Fatalf("chat %q", got)
	}
	m.SelectMoon("moon-lead")
	run("/reject")
	if len(g.answers) != 0 || !strings.Contains(entriesText(m.chats["moon-lead"]), "say why") {
		t.Errorf("answers %v", g.answers)
	}
	run("/reject split step 1")
	if strings.Join(g.answers, ",") != "no ap_1 split step 1" {
		t.Errorf("answers %v", g.answers)
	}
}

func TestPlanEdited(t *testing.T) {
	g := &fakeGoals{name: "moon-lead"}
	m, lead, run := goalsModel(g, nil)
	m.Update(planUpdateMsg{aPlan})
	run("/edit")
	want := "1. moon-dev | Write the page | Build login.html with a form. Keep it small.\n2. moon-dev | Test it | Add a test for the form"
	if m.currentName() != "moon-lead" || m.ta.Value() != want {
		t.Fatalf("selected %s, prompt %q", m.currentName(), m.ta.Value())
	}
	send := func(text string) {
		m.ta.SetValue(text)
		_, cmd := m.Update(press("enter"))
		runAfter(m, cmd)
	}
	send("1. moon-dev Write the page")
	if len(g.answers) != 0 || !strings.Contains(entriesText(m.chats["moon-lead"]), "step 1: write it as") || m.ta.Value() == "" {
		t.Fatalf("a bad line: %v", g.answers)
	}
	// The server refuses the steps: they come back to fix.
	g.ansErr = errors.New("unknown_moon: step 1: there is no moon named moon-zz")
	send("1. @moon-zz | All | everything")
	if m.ta.Value() != "1. @moon-zz | All | everything" || !strings.Contains(entriesText(m.chats["moon-lead"]), "unknown_moon") {
		t.Fatalf("prompt %q", m.ta.Value())
	}
	g.ansErr = nil
	send("1. @moon-dev | All of it | build and test the page")
	if len(g.answers) != 2 || g.answers[1] != "edit ap_1" || len(g.steps) != 1 || g.steps[0] != (PlanStep{N: 1, Title: "All of it", Template: "moon-dev", Prompt: "build and test the page"}) {
		t.Fatalf("answers %v steps %+v", g.answers, g.steps)
	}
	if len(lead.sent) != 0 {
		t.Errorf("the edit went to the moon: %v", lead.sent)
	}
	if got := entriesText(m.chats["moon-lead"]); !strings.Contains(got, "edited plan approved") {
		t.Errorf("chat %q", got)
	}
	// Once answered, what's typed there goes to the moon again.
	m.Update(planUpdateMsg{PlanAsk{ID: "ap_1", Moon: "moon-lead", Done: true}})
	send("thanks")
	if len(lead.sent) != 1 {
		t.Errorf("sent %v", lead.sent)
	}
}

// Answers go to the open chat's approval, else to the oldest one.
func TestPlanAndMergeOrder(t *testing.T) {
	task := newTask("t_aaaaaaaaaaaa", "moon-dev", "reported")
	task.pending = true
	d := &fakeDelegator{tasks: []Moon{task}} // waits first
	g := &fakeGoals{name: "moon-lead"}
	m, _, run := goalsModel(g, d)
	m.Update(planUpdateMsg{aPlan})
	m.SelectMoon("moon-dev")
	run("/approve")
	if len(d.done) != 1 || len(g.answers) != 0 {
		t.Fatalf("merge first: %v %v", d.done, g.answers)
	}
	m.Update(taskUpdateMsg{TaskUpdate{ID: "t_aaaaaaaaaaaa", Moon: "moon-dev", Status: "approved"}})
	task2 := newTask("t_bbbbbbbbbbbb", "moon-dev", "reported")
	m.Update(taskUpdateMsg{TaskUpdate{ID: "t_bbbbbbbbbbbb", Moon: "moon-dev", Status: "reported", Pending: true, Task: task2}})
	// The plan is older now; the task's own chat still answers the task.
	m.SelectMoon("t_bbbbbbbbbbbb")
	run("/reject smaller")
	if len(d.done) != 2 || d.done[1] != "reject t_bbbbbbbbbbbb smaller" {
		t.Fatalf("task chat: %v", d.done)
	}
	m.SelectMoon("moon-dev")
	run("/edit")
	if m.currentName() != "moon-lead" || !strings.HasPrefix(m.ta.Value(), "1. moon-dev") {
		t.Errorf("edit went to %s: %q", m.currentName(), m.ta.Value())
	}
}

func TestParsePlan(t *testing.T) {
	steps, err := parsePlan("\n 1. @a | one | do | it \n2.b|two|x\nc | three | y\n")
	if err != nil || len(steps) != 3 || steps[0].Prompt != "do | it" || steps[0].Template != "a" || steps[1].Title != "two" || steps[2].N != 3 {
		t.Fatalf("%+v %v", steps, err)
	}
	for _, bad := range []string{"", "  \n ", "1. a | b"} {
		if _, err := parsePlan(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

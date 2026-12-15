package tui

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/charmbracelet/x/exp/golden"
)

type fakeGoals struct {
	name    string
	err     error // from Orchestrator
	ansErr  error // from AnswerPlan
	plans   []GoalAsk
	updates chan GoalAsk
	answers []string
	steps   []PlanStep
	resumed []string
	budgets []int // SetBudget's, then Resume's
	choose  []string
	asked   [][2]string // Orchestrator's to and open
}

func (g *fakeGoals) Resume(id string, budget int) error {
	g.resumed = append(g.resumed, id)
	g.budgets = append(g.budgets, budget)
	return nil
}

func (g *fakeGoals) SetBudget(_ string, tokens int) error {
	g.budgets = append(g.budgets, tokens)
	return nil
}

func (g *fakeGoals) Orchestrator(to, open string) (string, []string, error) {
	g.asked = append(g.asked, [2]string{to, open})
	if to != "" {
		return to, nil, g.err
	}
	return g.name, g.choose, g.err
}
func (g *fakeGoals) Asks() []GoalAsk { return g.plans }
func (g *fakeGoals) AskUpdates() <-chan GoalAsk {
	if g.updates == nil {
		g.updates = make(chan GoalAsk, 16)
	}
	return g.updates
}
func (g *fakeGoals) Answer(_ context.Context, id, answer, note string, steps []PlanStep) error {
	g.answers = append(g.answers, strings.TrimSpace(answer+" "+id+" "+note))
	g.steps = steps
	return g.ansErr
}

var aPlan = GoalAsk{ID: "ap_1", Goal: "g_0123456789ab", Moon: "moon-lead", Steps: []PlanStep{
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
	m.Update(planUpdateMsg{GoalAsk{ID: "ap_1", Moon: "moon-lead", Done: true}})
	run("/approve")
	if len(g.answers) != 1 || !strings.Contains(entriesText(m.chats["moon-dev"]), "nothing to approve") {
		t.Errorf("answers %v", g.answers)
	}
}

func TestPlanRejected(t *testing.T) {
	g := &fakeGoals{name: "moon-lead", plans: []GoalAsk{aPlan}} // waiting already (attach)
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
	m.Update(planUpdateMsg{GoalAsk{ID: "ap_1", Moon: "moon-lead", Done: true}})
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

var aStep = GoalAsk{ID: "ap_2", Kind: AskDelegate, Goal: "g_0123456789ab", Moon: "moon-lead", Changed: true, Steps: []PlanStep{
	{N: 2, Title: "Test it", Template: "moon-dev", Prompt: "Test the form in login.html"},
}}

// US-43: a delegation shows in the orchestrator's chat; /edit is refused,
// /approve-rest answers rest, notes only show.
func TestDelegationShown(t *testing.T) {
	g := &fakeGoals{name: "moon-lead"}
	m, _, run := goalsModel(g, nil)
	run("/approve-rest")
	if !strings.Contains(entriesText(m.chats["moon-dev"]), "no delegation waits") {
		t.Fatalf("chat %q", entriesText(m.chats["moon-dev"]))
	}
	m.Update(planUpdateMsg{aStep})
	got := entriesText(m.chats["moon-lead"])
	for _, want := range []string{"moon-lead asks to delegate step 2 of goal g_0123456789ab to @moon-dev: Test it (changed from the plan)", "Test the form in login.html", "/approve-rest also approves"} {
		if !strings.Contains(got, want) {
			t.Errorf("chat lacks %q:\n%s", want, got)
		}
	}
	m.SelectMoon("moon-lead")
	run("/edit")
	if len(g.answers) != 0 || !strings.Contains(entriesText(m.chats["moon-lead"]), "to change a delegation, /reject it") {
		t.Fatalf("edit: %v", g.answers)
	}
	run("/approve-rest go on")
	if strings.Join(g.answers, ",") != "rest ap_2 go on" {
		t.Fatalf("answers %v", g.answers)
	}
	if !strings.Contains(entriesText(m.chats["moon-lead"]), "step approved, with the rest of goal g_0123456789ab; moon-lead goes on") {
		t.Errorf("chat %q", entriesText(m.chats["moon-lead"]))
	}
	m.Update(planUpdateMsg{GoalAsk{ID: "ap_2", Kind: AskDelegate, Moon: "moon-lead", Done: true}})
	m.Update(planUpdateMsg{GoalAsk{Kind: "note", Moon: "moon-lead", Done: true, Note: "goal g_0123456789ab is done: all 2 steps are approved"}})
	if !strings.Contains(entriesText(m.chats["moon-lead"]), "is done: all 2 steps") || len(m.plans) != 0 {
		t.Errorf("note: %d waiting", len(m.plans))
	}

	m.Update(planUpdateMsg{aStep})
	run("/reject not yet")
	if g.answers[1] != "no ap_2 not yet" || !strings.Contains(entriesText(m.chats["moon-lead"]), "step rejected; moon-lead has what you said") {
		t.Errorf("answers %v", g.answers)
	}
}

func TestResumeGoal(t *testing.T) {
	g := &fakeGoals{name: "moon-lead"}
	m, _, run := goalsModel(g, nil)
	run("/resume g_0123456789ab")
	if strings.Join(g.resumed, ",") != "g_0123456789ab" || !strings.Contains(entriesText(m.chats["moon-dev"]), "goal g_0123456789ab goes on") {
		t.Errorf("resumed %v", g.resumed)
	}
	// US-49: a higher budget goes with it.
	run("/resume g_0123456789ab --budget 400k")
	if len(g.budgets) != 2 || g.budgets[0] != 0 || g.budgets[1] != 400000 {
		t.Errorf("budgets %v", g.budgets)
	}
	run("/resume g_0123456789ab --budget lots")
	run("/resume g_0123456789ab extra")
	if got := entriesText(m.chats["moon-dev"]); len(g.resumed) != 2 || !strings.Contains(got, `"lots" isn't a token count`) || !strings.Contains(got, "usage: /resume g_… [--budget <tokens>]") {
		t.Errorf("resumed %v, chat %q", g.resumed, got)
	}
}

// US-49: /goal --budget sets the next goal's budget before the text goes
// to the orchestrator; a plain /goal sets 0, the project's default.
func TestGoalBudget(t *testing.T) {
	g := &fakeGoals{name: "moon-lead"}
	m, lead, run := goalsModel(g, nil)
	run("/goal --budget 200k add a login page")
	run("/goal --budget=1.5M and a signup page")
	run("/goal no budget")
	if len(lead.sent) != 3 || lead.sent[0] != "add a login page" || lead.sent[1] != "and a signup page" {
		t.Errorf("sent %v", lead.sent)
	}
	if len(g.budgets) != 3 || g.budgets[0] != 200000 || g.budgets[1] != 1500000 || g.budgets[2] != 0 {
		t.Errorf("budgets %v", g.budgets)
	}
	// No text: /goal asks for it, and the budget goes after the answer.
	run("/goal --budget 300k")
	run("add tests")
	if len(lead.sent) != 4 || lead.sent[3] != "add tests" || g.budgets[3] != 300000 {
		t.Errorf("asked: sent %q budgets %v", lead.sent, g.budgets)
	}
	run("/goal tiny --budget 10")
	run("/goal tiny --budget")
	if got := entriesText(m.chats["moon-lead"]); len(lead.sent) != 4 || !strings.Contains(got, "--budget needs a token count") || !strings.Contains(got, `"10" isn't a token count`) {
		t.Errorf("sent %q, chat %q", lead.sent, got)
	}
}

var aMoon = GoalAsk{ID: "ap_3", Kind: AskMoon, Moon: "moon-lead", Proposal: &MoonProposal{
	Name: "moon-docs", Provider: "claude", Purpose: "writes the docs", Tasks: []string{"README"}, Access: "write", Role: "worker"}}

// US-44: /approve opens the wizard at its review, prefilled; one Enter
// writes the file and answers created. /edit opens it at the name; Esc
// answers no. A clash opens it on the name, in error.
func TestProposedMoon(t *testing.T) {
	g := &fakeGoals{name: "moon-lead"}
	m, _, run := goalsModel(g, nil)
	cfg := wizardConfig(t)
	WithNewMoon(cfg)(m)
	m.Update(planUpdateMsg{aMoon})
	if got := entriesText(m.chats["moon-lead"]); !strings.Contains(got, "moon-lead proposes a new moon @moon-docs (worker, claude, access write): writes the docs") || !strings.Contains(got, "- README") {
		t.Fatalf("chat %q", got)
	}
	m.SelectMoon("moon-lead")
	run("/approve")
	if m.wiz == nil || m.wiz.step != stepReview {
		t.Fatal("the wizard isn't at its review")
	}
	_, cmd := m.Update(press("enter"))
	runAfter(m, cmd)
	if m.wiz != nil || strings.Join(g.answers, ",") != "created ap_3 moon-docs" {
		t.Fatalf("answers %v", g.answers)
	}
	b, err := os.ReadFile(moonspec.File(cfg.Root, "moon-docs"))
	if err != nil || !strings.Contains(string(b), "access: write") || !strings.Contains(string(b), "writes the docs") || !strings.Contains(string(b), "role: worker") {
		t.Fatalf("file %s %v", b, err)
	}

	// /edit, then Esc: no.
	m.Update(planUpdateMsg{GoalAsk{ID: "ap_3", Kind: AskMoon, Moon: "moon-lead", Done: true}})
	other := aMoon
	other.ID = "ap_4"
	m.Update(planUpdateMsg{other})
	run("/edit")
	if m.wiz == nil || m.wiz.step != stepName || m.wiz.in.Value() != "moon-docs" {
		t.Fatal("not at the name")
	}
	_, cmd = m.Update(press("esc"))
	runAfter(m, cmd)
	if g.answers[1] != "no ap_4 the user closed the wizard without creating the moon" {
		t.Fatalf("answers %v", g.answers)
	}

	// A clash: the name step, in error; a new name is an edit.
	m.Update(planUpdateMsg{GoalAsk{ID: "ap_4", Kind: AskMoon, Moon: "moon-lead", Done: true}})
	clash := aMoon
	clash.ID, clash.Clash = "ap_5", true
	m.Update(planUpdateMsg{clash})
	run("/approve")
	if m.wiz == nil || m.wiz.step != stepName || !strings.Contains(m.wiz.err, "exists already") {
		t.Fatalf("clash: %+v", m.wiz)
	}
	m.wiz.in.SetValue("moon-docs2")
	for i := 0; i < 12 && m.wiz != nil; i++ {
		_, cmd = m.Update(press("enter"))
		runAfter(m, cmd)
	}
	if g.answers[2] != "edit ap_5 moon-docs2" {
		t.Fatalf("answers %v", g.answers)
	}
}

// Attached (no wizard): /approve writes it on the server; /edit can't.
func TestProposedMoonAttached(t *testing.T) {
	g := &fakeGoals{name: "moon-lead"}
	m, _, run := goalsModel(g, nil)
	m.Update(planUpdateMsg{aMoon})
	m.SelectMoon("moon-lead")
	run("/edit")
	if len(g.answers) != 0 || !strings.Contains(entriesText(m.chats["moon-lead"]), "the server's terminal") {
		t.Fatalf("edit %v", g.answers)
	}
	run("/approve")
	if strings.Join(g.answers, ",") != "yes ap_3" || !strings.Contains(entriesText(m.chats["moon-lead"]), "moon moon-docs created; moon-lead goes on") {
		t.Fatalf("answers %v", g.answers)
	}
}

// US-52: /goal --to names the orchestrator; with several and no default,
// /goal asks which one, and runs again with --to.
func TestGoalTo(t *testing.T) {
	g := &fakeGoals{}
	m, lead, run := goalsModel(g, nil)
	run("/goal --to @moon-lead --budget 200k add a login page")
	if len(lead.sent) != 1 || lead.sent[0] != "add a login page" || g.asked[0] != [2]string{"moon-lead", "moon-dev"} || g.budgets[0] != 200000 {
		t.Fatalf("sent %v asked %v budgets %v", lead.sent, g.asked, g.budgets)
	}
	run("/goal add it --to")
	if got := entriesText(m.chats["moon-lead"]); !strings.Contains(got, "--to needs an orchestrator's name") {
		t.Errorf("chat %q", got)
	}

	g.choose = []string{"moon-front", "moon-lead"}
	m.SelectMoon("moon-dev")
	run("/goal --budget 300k add a signup page")
	if m.pal.asking == nil || strings.Join(m.pal.asking.options, ",") != "@moon-front,@moon-lead" {
		t.Fatalf("no picker: %+v", m.pal.asking)
	}
	golden.RequireEqual(t, frame(m))
	_, cmd := m.Update(press("down"))
	runAfter(m, cmd)
	_, cmd = m.Update(press("enter"))
	runAfter(m, cmd)
	if len(lead.sent) != 2 || lead.sent[1] != "add a signup page" || g.budgets[len(g.budgets)-1] != 300000 {
		t.Errorf("sent %v budgets %v", lead.sent, g.budgets)
	}
}

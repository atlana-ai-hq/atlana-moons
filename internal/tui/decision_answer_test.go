package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// push opens a decision and presses one of its buttons.
func push(t *testing.T, m *Model, id, button string) {
	t.Helper()
	m.shell.layers, m.shell.chat = nil, false
	open(m, id)
	to(t, m, button)
	act(m, "enter")
}

func closed(t *testing.T, m *Model, notice string) {
	t.Helper()
	if !m.inMission() || len(m.shell.layers) != 0 || !strings.Contains(frame(m), notice) {
		t.Errorf("still open, or no %q:\n%s", notice, frame(m))
	}
}

// Approving a task names what was on screen: its commit and the destination.
func TestPanelApprovesWhatItShowed(t *testing.T) {
	m, _, r := panelTeam(t, 100, 40)
	push(t, m, reviewed, buttonYes)
	if !slices.Equal(r.done, []string{"into " + reviewed + " c0ffee1234 main deadbeef99"}) {
		t.Fatalf("done %v", r.done)
	}
	closed(t, m, "✓ task "+reviewed+" is merged into main (0123456)")
	if !strings.Contains(entriesText(m.chats[reviewed]), "is merged into main") {
		t.Error("the chat doesn't say so")
	}
	act(m, "up")
	if strings.Contains(frame(m), "is merged into") {
		t.Error("the news stays only until the next key")
	}
}

// Approve can't be pressed while something blocks, the review is on its way,
// or the task has reported again.
func TestPanelApproveIsOffWhenBlocked(t *testing.T) {
	focusable := func(m *Model) bool {
		for range 10 {
			act(m, "tab")
			if m.shell.top().panel.focus == buttonYes {
				return true
			}
		}
		return false
	}
	m, _, r := panelTeam(t, 120, 40)
	r.v.Checked = false
	open(m, reviewed)
	if focusable(m) || !strings.Contains(frame(m), "Approve (blocked)") {
		t.Errorf("not checked:\n%s", frame(m))
	}
	r.v.Checked = true
	to(t, m, buttonCheck)
	m.Update(press("enter")) // and the answer isn't back yet
	m.after = nil
	if focusable(m) || !strings.Contains(frame(m), "Approve (checking)") {
		t.Errorf("loading:\n%s", frame(m))
	}
	m.shell.layers = nil
	open(m, reviewed)
	to(t, m, buttonYes)
	m.merges[0].commit = "another" // it reports again under the focus
	act(m, "enter")
	if len(r.done) != 0 {
		t.Fatalf("done %v", r.done)
	}
	m.merges[0].commit = r.v.Commit // even back again, the focus stays on Back
	if f := m.shell.top(); f != nil && f.panel.focus == buttonYes {
		t.Error("the focus came back to Approve")
	}
}

// A refused merge keeps the panel, says why and reads the review again.
func TestPanelRefusedMerge(t *testing.T) {
	m, _, r := panelTeam(t, 100, 40)
	open(m, reviewed)
	to(t, m, buttonYes)
	r.err = errors.New("target_moved: main is somewhere else")
	_, cmd := m.Update(press("enter"))
	if !strings.Contains(frame(m), "Sending your answer") || strings.Contains(frame(m), "Approve") {
		t.Errorf("sending:\n%s", frame(m))
	}
	act(m, "tab", "enter", "down") // Back is all there is
	open(m, reviewed)
	n := len(r.asked)
	deliverReviews(m, cmd) // it was closed: the news is at the bottom
	if !strings.Contains(frame(m), "✗ target_moved") || len(r.asked) != n {
		t.Errorf("closed meanwhile:\n%s", frame(m))
	}
	r.err = nil
	act(m, "esc")
	open(m, reviewed)
	to(t, m, buttonYes)
	r.err = errors.New("target_moved: main is somewhere else")
	_, cmd = m.Update(press("enter"))
	refused := cmd()
	r.err = nil
	r.v.Into.Commit = "fresh00000"
	_, cmd = m.Update(refused)
	deliverReviews(m, cmd)
	out := text(m)
	if p := m.shell.top().panel; !strings.Contains(out, "didn't go through: target_moved") || !strings.Contains(out, "main (fresh00)") || p.focus != "" {
		t.Errorf("focus %q:\n%s", p.focus, out)
	}
	to(t, m, buttonCheck) // asked for again by hand: the refusal is old news
	_, cmd = m.Update(press("enter"))
	deliverReviews(m, cmd)
	if strings.Contains(text(m), "didn't go through") {
		t.Errorf("still says it was refused:\n%s", text(m))
	}
}

func TestPanelRejects(t *testing.T) {
	m, _, r := panelTeam(t, 100, 40)
	push(t, m, reviewed, buttonNo)
	act(m, "enter", "enter") // Send, with nothing written
	if len(r.done) != 0 || !strings.Contains(frame(m), "say what to change, or why") {
		t.Fatalf("done %v:\n%s", r.done, frame(m))
	}
	typeText(m, "smaller? q/m b") // every key is text here
	m.Update(tea.PasteMsg{Content: "\nand tested"})
	if !strings.Contains(frame(m), "smaller? q/m b and tested") {
		t.Fatalf("field:\n%s", frame(m))
	}
	act(m, "esc") // back to the request; nothing was sent, and the text stays
	if len(r.done) != 0 || len(m.shell.layers) != 1 {
		t.Fatal("Esc sent or closed it")
	}
	to(t, m, buttonNo)
	act(m, "enter", "enter")
	if len(r.done) != 0 {
		t.Fatal("Enter in the field sent it")
	}
	r.err = errors.New("reported_again: read it")
	r.fakeDelegator.err = r.err
	act(m, "enter")
	if len(r.done) != 1 || r.done[0] != "reject "+reviewed+" smaller? q/m b and tested" || r.commit != "c0ffee1234" {
		t.Fatalf("done %v, commit %s", r.done, r.commit)
	}
	if out := text(m); !strings.Contains(out, "reported_again") || asks(m.panelButtons(m.shell.top().panel)) {
		t.Errorf("refused:\n%s", out)
	}
	r.err, r.fakeDelegator.err = nil, nil
	to(t, m, buttonNo)
	act(m, "enter", "enter", "enter")
	if len(r.done) != 2 || r.done[1] != r.done[0] {
		t.Errorf("the text went away: %v", r.done)
	}
	closed(t, m, "back at work")
}

func TestPanelAnswersQuestions(t *testing.T) {
	for _, c := range []struct {
		button string
		want   bool
	}{{buttonYes, true}, {buttonNo, false}} {
		m, ans, _ := panelTeam(t, 100, 40)
		other := &answers{} // an older one, of another moon, isn't touched
		m.Update(permEv("tech-lead", other.perm("Bash", "ls")))
		m.queue[0], m.queue[1] = m.queue[1], m.queue[0]
		push(t, m, "question-3", c.button)
		if got := ans.list(); len(got) != 1 || got[0] != c.want || len(other.list()) != 0 || len(m.queue) != 1 {
			t.Errorf("%s: %v, other %v", c.button, got, other.list())
		}
		closed(t, m, "✓")

		reply := make(chan bool, 1)
		m.us6.pending = &ScriptApprovalMsg{Request: scripts.Request{Moon: "tech-lead", Script: scripts.Script{Name: "lint", Run: "x"}}, Reply: reply}
		m.us6.seq = 50
		m.shell.layers = nil
		open(m, "question-50")
		to(t, m, c.button)
		m.Update(press("enter")) // what it starts waits for the next question
		if got := <-reply; got != c.want || m.us6.pending != nil {
			t.Errorf("script %s: %v", c.button, got)
		}
	}
}

func TestPanelAnswersTheOrchestrator(t *testing.T) {
	g := &fakeGoals{name: "tech-lead"}
	m, _, r := panelTeam(t, 100, 40, WithGoals(g))
	m.onPlan(GoalAsk{ID: "p_2", Kind: AskDelegate, Goal: "g_1", Moon: "tech-lead", Steps: []PlanStep{{N: 1, Title: "Form"}}})
	m.onPlan(GoalAsk{ID: "p_3", Kind: AskMoon, Moon: "tech-lead", Proposal: &MoonProposal{Name: "db"}})
	push(t, m, "p_2", buttonRest)
	push(t, m, "p_2", buttonYes)
	push(t, m, "p_3", buttonYes) // attached: the server writes it
	push(t, m, "p_1", buttonNo)
	typeText(m, "split step 2")
	act(m, "enter", "enter")
	want := []string{"rest p_2", "yes p_2", "yes p_3", "no p_1 split step 2"}
	if !slices.Equal(g.answers, want) {
		t.Errorf("answers %q", g.answers)
	}
	closed(t, m, "tech-lead has what you said")

	m.Update(overviewMsg(records(m.now())))
	push(t, m, "a_9", buttonYes)
	m.gateDone = nil // as if it hadn't been answered
	push(t, m, "a_9", buttonNo)
	typeText(m, "not today")
	act(m, "enter", "enter")
	if !slices.Equal(r.done, []string{"gate a_9 w_1 ok true", "gate a_9 w_1 ok false not today"}) {
		t.Errorf("done %q", r.done)
	}
}

// Another terminal answers while the reason is being written.
func TestPanelAnsweredElsewhereWhileWriting(t *testing.T) {
	m, _, r := panelTeam(t, 80, 24)
	push(t, m, reviewed, buttonNo)
	typeText(m, "half a rea")
	m.dropMerge(reviewed)
	m.Update(ev("tech-lead", moon.EventTurnStart, ""))
	if out := frame(m); !strings.Contains(out, "This doesn't wait any more") || strings.Contains(out, "Send") {
		t.Errorf("frame:\n%s", out)
	}
	act(m, "enter")
	if len(r.done) != 0 || len(m.shell.layers) != 0 {
		t.Errorf("done %v, layers %v", r.done, m.shell.layers)
	}
}

// Groups are answered by ID too, not the oldest first.
func TestPanelAnswersGroups(t *testing.T) {
	m, b, g := proposalModel(t, t.TempDir())
	_ = b.Propose("moon-a", "first", []string{"moon-b"})
	_ = b.Propose("moon-b", "second", []string{"moon-a"})
	deliver(m)
	m.shell.on = true
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 40})
	chat := m.currentName()
	push(t, m, m.props.queue[1].p.ID, buttonYes)
	closed(t, m, "✓ Approved")
	deliver(m)
	if list := g.List(); len(list) != 1 || list[0].Topic != "second" || m.currentName() != chat {
		t.Fatalf("groups %+v, chat %s", list, m.currentName())
	}
	push(t, m, m.props.queue[0].p.ID, buttonNo)
	deliver(m)
	if len(g.List()) != 1 || len(m.props.queue) != 0 || !slices.Contains(statuses(t, b), "first=rejected") {
		t.Errorf("groups %v, %v", g.List(), statuses(t, b))
	}
}

// Where the moon files are, a proposed moon goes through the wizard: the
// button writes nothing.
func TestPanelOpensTheWizard(t *testing.T) {
	g := &fakeGoals{name: "tech-lead"}
	m, _, _ := panelTeam(t, 100, 40, WithGoals(g))
	m.newMoon = &NewMoonConfig{}
	m.onPlan(GoalAsk{ID: "p_3", Kind: AskMoon, Moon: "tech-lead", Proposal: &MoonProposal{Name: "db", Role: "worker"}})
	push(t, m, "p_3", buttonYes)
	if m.wiz == nil || m.inMission() || m.currentName() != "tech-lead" || len(g.answers) != 0 {
		t.Errorf("wizard %v, mission %v, answers %v", m.wiz != nil, m.inMission(), g.answers)
	}
}

// An answered gate leaves the list at once, not at the next reading; one that
// asks again has a new ID and is listed.
func TestAnsweredGateLeavesAtOnce(t *testing.T) {
	listed := func(m *Model, id string) bool {
		return slices.ContainsFunc(m.missionState().Decisions, func(d mission.Decision) bool { return d.ID == id })
	}
	answer := map[string]func(*testing.T, *Model){
		"panel": func(t *testing.T, m *Model) { push(t, m, "a_9", buttonYes) },
		"chat": func(t *testing.T, m *Model) {
			m.openChat("tech-lead")
			typeText(m, "/workflow approve w_1 ok")
			_, cmd := m.Update(press("enter"))
			deliverReviews(m, cmd)
		},
	}
	for name, do := range answer {
		t.Run(name, func(t *testing.T) {
			m, _, r := panelTeam(t, 100, 40)
			o := records(m.now())
			m.Update(overviewMsg(o))
			r.err = errors.New("no")
			do(t, m)
			if !listed(m, "a_9") {
				t.Fatal("a refused answer took it off")
			}
			r.err = nil
			do(t, m)
			if len(r.done) != 2 || listed(m, "a_9") {
				t.Fatalf("done %q, still listed %v", r.done, listed(m, "a_9"))
			}
			m.Update(overviewMsg(o)) // a reading from before the answer
			if listed(m, "a_9") {
				t.Error("an old reading brought it back")
			}
			for i := range o.Runs.Items {
				for j := range o.Runs.Items[i].Steps {
					if s := &o.Runs.Items[i].Steps[j]; s.Approval == "a_9" {
						s.Approval = "a_10"
					}
				}
			}
			m.Update(overviewMsg(o))
			if !listed(m, "a_10") || len(m.gateDone) != 0 {
				t.Errorf("asks again: listed %v, kept %v", listed(m, "a_10"), m.gateDone)
			}
		})
	}
}

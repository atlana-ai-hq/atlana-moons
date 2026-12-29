package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

func scriptAsk(name string) (ScriptApprovalMsg, chan bool) {
	reply := make(chan bool, 1)
	return ScriptApprovalMsg{Request: scripts.Request{Moon: name, Script: scripts.Script{Name: "lint-ui", Run: "scripts/lint-ui.sh"}}, Reply: reply}, reply
}

// A permission prompt that opens while the person types takes none of it.
func TestTypingNeverAnswersAPermission(t *testing.T) {
	ans := &answers{}
	m := model(newFake("moon-a-ui"))
	typeText(m, "ple")
	m.Update(permEv("moon-a-ui", ans.perm("Bash", "rm -rf build")))
	typeText(m, "ase wait, any day now")
	if len(ans.list()) != 0 || m.ta.Value() != "please wait, any day now" {
		t.Fatalf("answers %v, draft %q", ans.list(), m.ta.Value())
	}
	if out := frame(m); !strings.Contains(out, "Allow Bash?") || !strings.Contains(out, "Tab to answer") || !strings.Contains(out, "any day now") {
		t.Fatalf("the question and the draft must both show:\n%s", out)
	}
	// Esc gives the keys back without an answer; Tab and y answer, and the
	// draft is still there.
	m.Update(press("tab"))
	m.Update(press("esc"))
	typeText(m, "y")
	if len(ans.list()) != 0 || !strings.HasSuffix(m.ta.Value(), "nowy") {
		t.Fatalf("after Esc: answers %v, draft %q", ans.list(), m.ta.Value())
	}
	m.Update(press("tab"))
	m.Update(press("y"))
	if got := ans.list(); !slices.Equal(got, []bool{true}) || !strings.HasSuffix(m.ta.Value(), "nowy") {
		t.Fatalf("answers %v, draft %q", got, m.ta.Value())
	}
}

// One Tab answers one question: a second y can't allow the next request.
func TestEachQuestionNeedsItsOwnTab(t *testing.T) {
	ans := &answers{}
	m := model(newFake("moon-a-ui"), newFake("moon-b-dev"))
	m.Update(permEv("moon-a-ui", ans.perm("Bash", "ls")))
	m.Update(permEv("moon-a-ui", ans.perm("Bash", "rm -rf build")))
	m.Update(press("tab"))
	m.Update(press("y"))
	m.Update(press("y"))
	if got := ans.list(); len(got) != 1 {
		t.Fatalf("answers %v", got)
	}
	// Leaving the chat, or the turn ending, gives the keys back too.
	m.Update(press("tab"))
	m.SelectMoon("moon-b-dev")
	m.SelectMoon("moon-a-ui")
	m.Update(press("y"))
	m.Update(press("tab"))
	m.Update(ev("moon-a-ui", moon.EventCancelled, ""))
	m.Update(permEv("moon-a-ui", ans.perm("Bash", "make deploy")))
	m.Update(press("y"))
	if got := ans.list(); len(got) != 1 {
		t.Fatalf("answers %v", got)
	}
}

// Another moon's script question shows as a badge, and only its own chat
// answers it.
func TestScriptQuestionOfAnotherMoon(t *testing.T) {
	m := model(newFake("moon-a-ui"), newFake("moon-b-dev"))
	m.us6.approvals = NewScriptApprovals()
	msg, reply := scriptAsk("moon-b-dev")
	m.Update(msg)
	m.Update(press("tab"))
	typeText(m, "yes, try it")
	if len(reply) != 0 || m.ta.Value() != "yes, try it" || !strings.Contains(frame(m), "moon-b-dev !1") {
		t.Fatalf("answered %d, draft %q:\n%s", len(reply), m.ta.Value(), frame(m))
	}
	m.SelectMoon("moon-b-dev")
	if !strings.Contains(frame(m), "Tab to answer") {
		t.Fatalf("no question:\n%s", frame(m))
	}
	m.Update(press("tab"))
	if !strings.Contains(frame(m), "Your answer?") || !strings.Contains(frame(m), "Run script lint-ui") {
		t.Fatalf("no modal:\n%s", frame(m))
	}
	m.Update(press("n"))
	if len(reply) != 1 || <-reply {
		t.Fatal("want no")
	}
}

// A question of a moon with no chat here shows in the open one.
func TestScriptQuestionWithoutAChat(t *testing.T) {
	m := model(newFake("moon-a-ui"))
	m.us6.approvals = NewScriptApprovals()
	msg, reply := scriptAsk("moon-gone")
	m.Update(msg)
	if !strings.Contains(frame(m), "Run script lint-ui") {
		t.Fatalf("no question:\n%s", frame(m))
	}
	m.Update(press("tab"))
	m.Update(press("y"))
	if len(reply) != 1 || !<-reply {
		t.Fatal("want yes")
	}
}

// The / list and its Tab come first: a question they hide can't get the keys.
func TestPaletteKeepsTab(t *testing.T) {
	ans := &answers{}
	m := model(newFake("moon-a-ui"))
	m.Update(permEv("moon-a-ui", ans.perm("Bash", "ls")))
	typeText(m, "/usa")
	m.Update(press("tab"))
	if m.askFocus != nil || m.ta.Value() != "/usage " {
		t.Fatalf("focus %v, draft %q", m.askFocus, m.ta.Value())
	}
}

// A script question goes away when nobody waits for its answer any more.
func TestScriptQuestionWithdrawn(t *testing.T) {
	a := NewScriptApprovals()
	m := New([]Moon{newFake("moon-a-ui")}, PlainText(), WithScriptApprovals(a))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		_, _ = a.Approve(ctx, scripts.Request{Moon: "moon-a-ui", Script: scripts.Script{Name: "lint-ui"}})
	}()
	_, cmd := m.Update(m.listenApprovals()())
	cancel()
	got := make(chan tea.Msg, 1)
	go func() { got <- cmd() }()
	select {
	case msg := <-got:
		if _, next := m.Update(msg); next == nil || m.us6.pending != nil || m.question() != nil {
			t.Fatal("the question must go, and the next one be listened for")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("not withdrawn")
	}
	// A late withdrawal doesn't touch a newer question.
	msg, _ := scriptAsk("moon-a-ui")
	m.Update(msg)
	m.Update(scriptGoneMsg{&ScriptApprovalMsg{}})
	if m.us6.pending == nil {
		t.Fatal("the newer question must stay")
	}
}

// /approve and /reject answer the task they name, never another one.
func TestAnswerNamedTask(t *testing.T) {
	a, b := newTask("t_aaaaaaaaaaaa", "moon-b-dev", "reported"), newTask("t_bbbbbbbbbbbb", "moon-b-dev", "reported")
	a.pending, b.pending = true, true
	d := &fakeDelegator{tasks: []Moon{a, b, newTask("t_cccccccccccc", "moon-b-dev", "working")}}
	m, _ := delegateModel(d)
	run := func(line string) {
		t.Helper()
		m.ta.Reset()
		typeText(m, line)
		_, cmd := m.Update(press("enter"))
		runAfter(m, cmd)
	}
	for _, tc := range []struct{ line, want, says string }{
		{"/approve t_bbbbbbbbbbbb ship it", "approve t_bbbbbbbbbbbb ship it", ""},
		{"/approve @t_bbbbbbbbbbbb", "approve t_bbbbbbbbbbbb ", ""},
		{"/reject t_bbbbbbbbbbbb smaller steps", "reject t_bbbbbbbbbbbb smaller steps", ""},
		{"/reject t_bbbbbbbbbbbb", "", "say what to change"},
		{"/approve t_cccccccccccc", "", "task t_cccccccccccc isn't waiting"},
		{"/reject t_cccccccccccc no", "", "task t_cccccccccccc isn't waiting"},
		{"/approve t_bbbbbbbbbbbd", "", "there is no task t_bbbbbbbbbbbd"},
		{"/approve t_bbbb ship it", "", "there is no task t_bbbb"},
		{"/approve t_bbbb", "", ""}, // Enter only writes the rest of the ID
		{"/approve ship it", "approve t_aaaaaaaaaaaa ship it", ""},
	} {
		d.done = nil
		run(tc.line)
		if got := strings.Join(d.done, ","); strings.TrimSpace(got) != strings.TrimSpace(tc.want) {
			t.Errorf("%s: did %q, want %q", tc.line, got, tc.want)
		}
		if tc.says != "" && !strings.Contains(entriesText(m.chats["moon-a-ui"]), tc.says) {
			t.Errorf("%s: doesn't say %q", tc.line, tc.says)
		}
	}
	// A named task goes before a plan that waits in the open chat.
	m.plans = append(m.plans, waitingPlan{ask: GoalAsk{ID: "p1", Kind: AskPlan, Moon: "moon-a-ui"}})
	d.done = nil
	run("/approve t_bbbbbbbbbbbb")
	if len(d.done) != 1 || !strings.HasPrefix(d.done[0], "approve t_bbbbbbbbbbbb") {
		t.Errorf("done %v", d.done)
	}
}

// A question that ended while it was on screen can't be answered: nobody
// would get the answer, and the chat would say the opposite of what happened.
func TestEndedPermissionGoesAway(t *testing.T) {
	f := newFake("moon-a")
	m := model(f)
	ans, done := &answers{}, make(chan struct{})
	e := permEv("moon-a", ans.perm("Bash", "ls"))
	e.Event.Perm.Done = done
	m.Update(e)
	m.Update(press("tab"))
	close(done)
	m.Update(press("n"))
	if out := frame(m); len(ans.list()) != 0 || len(m.queue) != 0 || strings.Contains(out, "denied") {
		t.Errorf("answers %v, %d waiting:\n%s", ans.list(), len(m.queue), out)
	}
	m.Update(e) // it ended before it got here
	if len(m.queue) != 0 {
		t.Error("queued a question that is over")
	}
}

package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func records(at time.Time) mission.Overview {
	return mission.Overview{
		At: at,
		Goals: mission.Section[mission.Goal]{Read: true, Items: []mission.Goal{
			{ID: "g_1", Request: "Add a\nlogin page", Status: "running", Steps: []mission.Step{{N: 1, Status: "done"}, {N: 2, Status: "skipped"}, {N: 3, Status: "delegated", Task: "t_bbbbbbbbbbbb"}}},
			{ID: "g_2", Request: "finished one", Status: "done"},
		}},
		Runs: mission.Section[mission.Run]{Read: true, Items: []mission.Run{{ID: "w_1", Workflow: "ship", Chat: "tech-lead", Status: "waiting",
			Steps: []mission.RunStep{{ID: "ok", Status: "waiting", Approval: "a_9", Question: "Ship \x1b[31mit?"}}}}},
	}
}

func TestMissionOverviewFrame(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		t.Run(string(lang), func(t *testing.T) {
			m, _, _ := team(t, 100, 30)
			m.Update(overviewMsg(records(m.now())))
			checkScreen(t, m, 100, 30)
			golden.RequireEqual(t, frame(m))
		})
	}
}

// Enter shows a gate's question and command; Enter again opens the chat its
// run started in. Nothing is answered.
func TestGateIsADecision(t *testing.T) {
	m, _, d := team(t, 120, 40)
	m.Update(overviewMsg(records(m.now())))
	n := m.gateSeq["a_9"]
	m.Update(overviewMsg(records(m.now())))
	if n == 0 || m.gateSeq["a_9"] != n {
		t.Errorf("place %d, then %d", n, m.gateSeq["a_9"])
	}
	m.shell.mainFocus, m.shell.mainKey = true, keyDecision+"a_9"
	keys(m, "enter")
	out := frame(m)
	if m.shell.chat || !strings.Contains(out, "Ship it?") || !strings.Contains(out, "/workflow approve w_1 ok") {
		t.Fatalf("enter:\n%s", out)
	}
	keys(m, "enter")
	if !m.shell.chat || m.currentName() != "tech-lead" || m.ta.Value() != "" || len(d.done) != 0 {
		t.Errorf("chat %v on %s, draft %q, done %v", m.shell.chat, m.currentName(), m.ta.Value(), d.done)
	}
	// Answered elsewhere while it was open.
	o := records(m.now())
	o.Runs.Items = nil
	m.Update(overviewMsg(o))
	keys(m, "shift+tab")
	if out := frame(m); !strings.Contains(out, "It isn't there any more.") || len(m.gateSeq) != 0 {
		t.Errorf("answered:\n%s", out)
	}
}

func TestOldOverviewSaysSo(t *testing.T) {
	m, _, _ := team(t, 120, 40)
	m.Update(overviewMsg(records(m.now().Add(-time.Minute))))
	out := frame(m)
	for _, want := range []string{"Goal progress may be out of date", "1 of 3 steps approved, 1 skipped · Add a login page", "Workflow gates may be missing", "ship (may be out of date)"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	o := records(m.now())
	o.Goals = mission.Section[mission.Goal]{Err: "can't read g_7"}
	m.Update(overviewMsg(o))
	if out := frame(m); !strings.Contains(out, "Goal progress: unknown · can't read g_7") || strings.Contains(out, "gates may be missing") {
		t.Errorf("unread:\n%s", out)
	}
}

// lastTask knows what it did before this app listened.
type lastTask struct {
	fakeTask
	last  moon.Last
	facts mission.TaskFacts
}

func (l lastTask) LastEvent() moon.Last         { return l.last }
func (l lastTask) TaskFacts() mission.TaskFacts { return l.facts }

func TestTaskDetails(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)
	id := "t_dddddddddddd"
	busy := newTask(id, "go-engineer", "working")
	busy.setState(moon.Running)
	ago := now.Add(-2 * time.Minute)
	d := &fakeDelegator{tasks: []Moon{lastTask{busy, moon.Last{Kind: moon.EventToolCall, Tool: "Bash", At: ago, Seen: ago}, mission.TaskFacts{ParentKind: "workflow", Parent: "w_1", Commit: "abcdef1234"}}}}
	m := New([]Moon{newFake("go-engineer")}, PlainText(), WithDelegate(d), WithUI(UIMission, false))
	m.now = func() time.Time { return now }
	details := func() string { return strings.Join(m.inspectorLines(keyAgent+id), "\n") }
	out := details()
	if !strings.Contains(out, "for 2 min · no events for 2 min") || !strings.Contains(out, "workflow run w_1") || strings.Contains(out, "Commit") {
		t.Errorf("attached mid-turn:\n%s", out)
	}
	m.Update(MoonEventMsg{Event: moon.Event{Moon: id, Kind: moon.EventToolResult, Tool: &provider.ToolInfo{Name: "Bash"}, At: now}})
	if out := details(); !strings.Contains(out, "working, no output yet") || strings.Contains(out, "no events") {
		t.Errorf("after the tool:\n%s", out)
	}
	busy.setState(moon.Idle)
	*busy.status = "reported"
	if out := details(); !strings.Contains(out, "abcdef1") || strings.Contains(out, "Activity") {
		t.Errorf("reported:\n%s", out)
	}
	m.removeTask(id)
	if len(m.last) != 0 {
		t.Errorf("kept %v", m.last)
	}
}

// The overview is read in a command, never while drawing or handling a key.
func TestOverviewIsReadAwayFromTheUI(t *testing.T) {
	n := 0
	m := New([]Moon{newFake("a")}, PlainText(), WithUI(UIMission, false), WithOverview(func() mission.Overview { n++; return records(time.Now()) }))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	_ = m.Render()
	if n != 0 {
		t.Fatalf("read %d times", n)
	}
	m.Update(m.pollOverview(0)())
	if n != 1 || len(m.missionState().Goals.Items) != 2 {
		t.Errorf("read %d times", n)
	}
	if (&Model{}).pollOverview(0) != nil {
		t.Error("polls with nothing to read")
	}
}

func TestSpanAndParentText(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0 s", 59 * time.Second: "59 s", 90 * time.Second: "1 min", 125 * time.Minute: "2 h 5 min"} {
		if got := spanText(d); got != want {
			t.Errorf("%v: %q", d, got)
		}
	}
	for want, a := range map[string]mission.Agent{
		"goal g_1, step 3": {Goal: "g_1", Step: 3}, "goal g_1": {Goal: "g_1"}, "unknown": {},
		"you": {Facts: mission.TaskFacts{ParentKind: "user"}}, "a fix for task t_1": {Facts: mission.TaskFacts{ParentKind: "fix", Parent: "t_1"}},
		"plan stream api": {Facts: mission.TaskFacts{ParentKind: "plan", Parent: "api"}},
	} {
		if got := parentText(a); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
}

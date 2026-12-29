package tui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func records(at time.Time) mission.Overview {
	return mission.Overview{
		At: at,
		Goals: mission.Section[mission.Goal]{Read: true, More: 4, Items: []mission.Goal{
			{ID: "g_0", Orchestrator: "tech-lead", Request: "Rename the tool", Status: "done", Steps: []mission.Step{{N: 1, Title: "Rename", Status: "done"}}},
			{ID: "g_1", Orchestrator: "tech-lead", Request: "Add a\nlogin page", Status: "running", Budget: 200000, Spent: 41234, Steps: []mission.Step{
				{N: 1, Title: "Schema", Moon: "go-engineer", Status: "done", Task: "t_cccccccccccc"}, {N: 2, Title: "Docs", Moon: "go-engineer", Status: "skipped", Failures: 2},
				{N: 3, Title: "Handler", Moon: "go-engineer", Status: "delegated", Task: "t_bbbbbbbbbbbb"}, {N: 4, Title: "Tests", Moon: "go-engineer", Status: "planned"}}},
			{ID: "g_2", Orchestrator: "gone", Request: "Port to Windows", Status: "stopped", StopReason: "budget", Parent: "g_1", ParentStep: 2, Steps: []mission.Step{{N: 1, Status: "planned"}}},
		}},
		Runs: mission.Section[mission.Run]{Read: true, Items: []mission.Run{
			{ID: "w_0", Workflow: "old", Status: "failed"},
			{ID: "w_1", Workflow: "ship", Chat: "tech-lead", Status: "waiting",
				Steps: []mission.RunStep{{ID: "test", Status: "done"}, {ID: "ok", Status: "waiting", Approval: "a_9", Question: "Ship \x1b[31mit?"}}}}},
		Budget: mission.Section[mission.Budget]{Read: true, Items: []mission.Budget{{Tokens: 91234, Estimated: 12000, Calls: 40, MaxTokens: 500000}}},
		Alerts: mission.Section[mission.Alert]{Read: true, Items: []mission.Alert{
			{ID: "al_1", At: at.Add(-50 * time.Hour), Severity: "low", Moon: "sentry", Summary: "first"},
			{ID: "al_2", At: at.Add(-3 * time.Hour), Severity: "low", Moon: "sentry", Summary: "second"},
			{ID: "al_3", At: at.Add(-2 * time.Hour), Severity: "medium", Moon: "sentry", Summary: "third"},
			{ID: "al_4", At: at.Add(-time.Minute), Severity: "high", Rule: "secret", Moon: "go-engineer", Task: "t_bbbbbbbbbbbb", Summary: "a key in a file", Action: "paused"}}},
	}
}

func TestMissionOverviewFrame(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		for _, s := range shellSizes {
			name := fmt.Sprintf("%s-%dx%d", lang, s[0], s[1])
			m, _, _ := team(t, s[0], s[1])
			m.Update(overviewMsg(records(m.now())))
			t.Run(name, func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			m.shell.mainFocus, m.shell.mainKey = true, keyGoal+"g_1"
			keys(m, "enter")
			t.Run(name+"-goal", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
		}
	}
}

// Every row can be reached and opened at any size, and none of it does more
// than show or open a chat.
func TestEveryMissionRowOpens(t *testing.T) {
	for _, s := range [][2]int{{160, 48}, {80, 24}, {40, 12}, {8, 3}, {1, 1}} {
		m, _, d := team(t, s[0], s[1])
		m.Update(overviewMsg(records(m.now())))
		n := 0
		for _, r := range m.mainRows(m.missionState()) {
			if r.key == "" {
				continue
			}
			n++
			m.shell.chat, m.shell.layers, m.shell.mainFocus, m.shell.mainKey = false, nil, true, r.key
			keys(m, "enter")
			if s[0] >= 40 && !m.shell.chat { // the classic chat needs more room
				checkScreen(t, m, s[0], s[1])
			}
			if !m.shell.chat && (m.shell.top() == nil || m.shell.top().panel == nil && strings.Contains(strings.Join(m.inspectorLines(r.key), ""), "any more")) {
				t.Errorf("%s shows nothing", r.key)
			}
			keys(m, "enter", "shift+tab", "esc")
			_ = m.Render()
		}
		if n != 4+3+2+1+1+3 || len(d.done) != 0 || m.ta.Value() != "" {
			t.Errorf("%v: %d rows, done %v, draft %q", s, n, d.done, m.ta.Value())
		}
	}
}

func TestRecordDetails(t *testing.T) {
	m, _, _ := team(t, 120, 40)
	m.Update(overviewMsg(records(m.now())))
	for key, wants := range map[string][]string{
		keyGoal + "g_0":   {"all registered steps approved", "no limit"},
		keyGoal + "g_1":   {"1 of 4 steps approved, 1 skipped", "Add a login page", "41k of 200k tokens", "2 ○ skipped · Docs · go-engineer · failed 2×", "t_bbbbbbbbbbbb needs an answer", "Enter opens the chat"},
		keyGoal + "g_2":   {"✗ stopped", "its token budget ran out", "goal g_1, step 2"},
		keyRun + "w_1":    {"1 of 2 steps done", "waiting · ok · Ship it?"},
		keyAlert + "al_4": {"a key in a file", "high", "secret", "1 min ago", "paused", "task t_bbbbbbbbbbbb"},
		keyBudget:         {"91k of 500k tokens", "40 calls, no limit", "12k of the tokens are estimates", "/budget project"},
		keyGoal + "g_x":   {"It isn't there any more."},
	} {
		out := ansi.Strip(strings.Join(m.inspectorLines(key), "\n"))
		for _, w := range wants {
			if !strings.Contains(out, w) {
				t.Errorf("%s: no %q in:\n%s", key, w, out)
			}
		}
	}
	for key, want := range map[string]string{keyGoal + "g_1": "tech-lead", keyGoal + "g_2": "", keyRun + "w_1": "tech-lead", keyAlert + "al_4": "t_bbbbbbbbbbbb", keyAlert + "al_3": "sentry", keyBudget: ""} {
		if got := m.layerChat(key); got != want {
			t.Errorf("%s opens %q, want %q", key, got, want)
		}
	}
}

func TestBudgetAndCountText(t *testing.T) {
	for want, b := range map[string]mission.Budget{
		"stopped after repeated rate limits": {Stopped: true, Tokens: 9, MaxTokens: 5}, "limit reached": {Calls: 5, MaxCalls: 5}, "": {Tokens: 4, MaxTokens: 5},
	} {
		if _, got := budgetTone(b); got != want {
			t.Errorf("%+v: %q", b, got)
		}
	}
	for n, want := range map[int]string{0: "0", 9999: "9999", 10_999: "10k", 9_999_999: "9999k", 12_900_000: "12M"} {
		if got := countText(n); got != want {
			t.Errorf("%d: %q", n, got)
		}
	}
}

// The panel shows a gate's question and command, and opens the chat its run
// started in. Nothing is answered.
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
	to(t, m, buttonChat)
	keys(m, "enter")
	if !m.shell.chat || m.currentName() != "tech-lead" || m.ta.Value() != "" || len(d.done) != 0 {
		t.Errorf("chat %v on %s, draft %q, done %v", m.shell.chat, m.currentName(), m.ta.Value(), d.done)
	}
	// Answered elsewhere while it was open.
	o := records(m.now())
	o.Runs.Items = nil
	m.Update(overviewMsg(o))
	keys(m, "shift+tab")
	if out := frame(m); !strings.Contains(out, "This doesn't wait any more") || strings.Contains(out, "Open the chat") || len(m.gateSeq) != 0 {
		t.Errorf("answered:\n%s", out)
	}
}

func TestOldOverviewSaysSo(t *testing.T) {
	m, _, _ := team(t, 120, 40)
	m.Update(overviewMsg(records(m.now().Add(-time.Minute))))
	out := frame(m)
	for _, want := range []string{"budget and alerts may be out of date (1 min ago)", "● running · Add a login page", "1 of 4 steps approved, 1 skipped", "Workflow gates may be missing", "ship (may be out of date)"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	o := records(m.now())
	o.Goals = mission.Section[mission.Goal]{Err: "can't read g_7"}
	m.Update(overviewMsg(o))
	if out := frame(m); !strings.Contains(out, "? unknown · can't read g_7") || strings.Contains(out, "gates may be missing") {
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
	if n != 1 || len(m.missionState().Goals.Items) != 3 {
		t.Errorf("read %d times", n)
	}
	if (&Model{}).pollOverview(0) != nil {
		t.Error("polls with nothing to read")
	}
}

func TestSpanAndParentText(t *testing.T) {
	for d, want := range map[time.Duration]string{0: "0 s", 59 * time.Second: "59 s", 90 * time.Second: "1 min", 125 * time.Minute: "2 h 5 min", 2 * time.Hour: "2 h", 75 * time.Hour: "3 d"} {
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

// The events that fill the chat of a terminal that attached in the middle of
// a turn are older than what it already knows: an allowed tool still runs.
func TestOldEventsDontMoveTheLastOneBack(t *testing.T) {
	m := model(newFake("moon-a"))
	now := time.Now()
	m.last["moon-a"] = moon.Last{Kind: moon.EventToolCall, Tool: "Bash", At: now, Seen: now}
	m.onEvent(moon.Event{Moon: "moon-a", Kind: moon.EventTurnStart, Text: "go", At: now.Add(-time.Minute)})
	m.onEvent(moon.Event{Moon: "moon-a", Kind: moon.EventDelta, Text: "so far", At: now.Add(-time.Second)})
	m.refresh()
	if l := m.last["moon-a"]; l.Kind != moon.EventToolCall || !l.Seen.Equal(now) {
		t.Errorf("last %+v", l)
	}
	if out := frame(m); !strings.Contains(out, "so far") {
		t.Errorf("the chat lacks the reply:\n%s", out)
	}
}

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
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// pressKey is press with the names the shell uses too.
func pressKey(s string) tea.KeyPressMsg {
	switch s {
	case "up":
		return tea.KeyPressMsg{Code: tea.KeyUp}
	case "down":
		return tea.KeyPressMsg{Code: tea.KeyDown}
	case "pgup":
		return tea.KeyPressMsg{Code: tea.KeyPgUp}
	case "pgdown":
		return tea.KeyPressMsg{Code: tea.KeyPgDown}
	case "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case "ctrl+c":
		return tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
	}
	return press(s)
}

func keys(m *Model, ks ...string) {
	for _, k := range ks {
		m.Update(pressKey(k))
	}
}

// team is a session with every kind of agent and three decisions waiting.
func team(t *testing.T, w, h int, opts ...Option) (*Model, *answers, *fakeDelegator) {
	t.Helper()
	reported, working, over := newTask("t_aaaaaaaaaaaa", "go-engineer", "reported"), newTask("t_bbbbbbbbbbbb", "go-engineer", "working"), newTask("t_cccccccccccc", "go-engineer", "approved")
	reported.pending = true
	d := &fakeDelegator{tasks: []Moon{reported, working, over}}
	lead := roledMoon{newFake("tech-lead"), moonspec.RoleOrchestrator}
	m := New([]Moon{lead, newFake("go-engineer"), roledMoon{newFake("sentry"), moonspec.RoleWatcher}},
		append([]Option{PlainText(), WithDelegate(d), WithUI(UIMission, false)}, opts...)...)
	m.now = func() time.Time { return time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC) }
	m.shell.log = nil // times from before now was set
	m.Update(tea.WindowSizeMsg{Width: w, Height: h})
	m.onPlan(GoalAsk{ID: "p_1", Kind: AskPlan, Goal: "g_1", Moon: "tech-lead"})
	ans := &answers{}
	working.setState(moon.WaitingApproval)
	m.Update(permEv("t_bbbbbbbbbbbb", ans.perm("Bash", "make deploy")))
	return m, ans, d
}

func checkScreen(t *testing.T, m *Model, w, h int) {
	t.Helper()
	checkBlock(t, strings.Split(m.Render(), "\n"), w, h)
}

var shellSizes = [][2]int{{80, 24}, {120, 40}, {160, 48}}

func TestMissionFrames(t *testing.T) {
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		t.Cleanup(func() { i18n.Set(i18n.English) })
		for _, s := range shellSizes {
			name := fmt.Sprintf("%s-%dx%d", lang, s[0], s[1])
			m, _, _ := team(t, s[0], s[1])
			t.Run(name+"-mission", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			keys(m, "tab", "down", "down", "down", "enter")
			t.Run(name+"-inspector", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			keys(m, "l")
			t.Run(name+"-drawer", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			keys(m, "?")
			t.Run(name+"-help", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			keys(m, "c")
			t.Run(name+"-chat", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
		}
	}
}

func TestAttachedMissionFrame(t *testing.T) {
	m, _, _ := team(t, 80, 24, WithAttached("build-box"), WithAutoApprove())
	checkScreen(t, m, 80, 24)
	golden.RequireEqual(t, frame(m))
	// Nobody reads the pauses there: unknown, not "no".
	keys(m, "down", "down", "down", "down", "enter")
	if out := frame(m); !strings.Contains(out, "tech-lead") || !strings.Contains(out, "Paused: unknown") {
		t.Errorf("inspector:\n%s", out)
	}
}

func TestASCIIMissionFrame(t *testing.T) {
	m, _, _ := team(t, 80, 24)
	m.shell.ascii = true
	keys(m, "?")
	out := frame(m)
	for _, r := range out {
		if r > 126 {
			t.Fatalf("%q in:\n%s", r, out)
		}
	}
	golden.RequireEqual(t, out)
}

// Every size keeps its rows and columns, with any layers open.
func TestMissionSizesNeverBreak(t *testing.T) {
	for _, s := range [][2]int{{160, 48}, {40, 12}, {80, 24}, {119, 29}, {120, 30}, {20, 5}, {61, 10}, {8, 3}, {1, 1}} {
		for _, layers := range [][]string{nil, {"enter"}, {"l"}, {"tab", "down", "down", "down", "enter", "l", "?"}, {"b", "?"}} {
			m, _, _ := team(t, 80, 24)
			keys(m, layers...)
			m.Update(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
			if s[0] >= 40 && s[1] >= 10 {
				checkScreen(t, m, s[0], s[1])
			} else {
				_ = m.Render() // too small to use, but it must not crash
			}
			keys(m, "down", "pgdown", "up", "esc", "esc", "esc")
			_ = m.Render()
		}
	}
}

// No key of the Mission view answers, sends or cancels anything.
func TestMissionKeysDecideNothing(t *testing.T) {
	m, ans, d := team(t, 120, 40)
	busy := m.moons[0].(roledMoon)
	busy.setState(moon.Running)
	for r := ' '; r <= '~'; r++ {
		for _, before := range [][]string{nil, {"tab"}, {"l"}, {"?"}, {"f"}, {"f", "tab"}, {"f", "s"}, {"f", "s", "enter"}, {"tab", "enter"}, {"tab", "enter", "tab"}, {"tab", "down", "enter"}} {
			m.shell.chat = false
			m.shell.show(false)
			keys(m, before...)
			m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
			if m.inMission() { // Esc in the chat cancels, as in the classic view
				keys(m, "esc")
			}
		}
	}
	if len(ans.list()) != 0 || len(d.done) != 0 || len(d.calls) != 0 || busy.cancels != 0 || len(busy.sent) != 0 {
		t.Fatalf("answers %v, tasks %v, cancels %d, sent %v", ans.list(), d.done, busy.cancels, busy.sent)
	}
	if v := m.ta.Value(); v != "/" { // only "/" starts a command, and it is there once
		t.Errorf("draft %q", v)
	}
	if len(m.missionState().Decisions) != 3 {
		t.Error("a decision went away")
	}
}

// The panel of a decision opens the chat that answers it, and that chat's own
// commands do the rest.
func TestDecisionOpensItsChat(t *testing.T) {
	m, ans, d := team(t, 120, 40)
	keys(m, "tab", "enter") // the permission comes first: a turn waits for it
	to(t, m, buttonChat)
	keys(m, "enter")
	if !m.shell.chat || m.currentName() != "t_bbbbbbbbbbbb" || !strings.Contains(frame(m), "Allow Bash?") {
		t.Fatalf("chat %q:\n%s", m.currentName(), frame(m))
	}
	keys(m, "tab", "y")
	if got := ans.list(); len(got) != 1 || !got[0] {
		t.Fatalf("answers %v", got)
	}
	keys(m, "shift+tab", "esc", "enter")
	to(t, m, buttonChat)
	keys(m, "enter") // now the oldest: the task's merge
	if m.currentName() != "t_aaaaaaaaaaaa" {
		t.Fatalf("chat %q", m.currentName())
	}
	typeText(m, "/approve")
	_, cmd := m.Update(press("enter"))
	runAfter(m, cmd)
	if len(d.done) != 1 || !strings.HasPrefix(d.done[0], "approve t_aaaaaaaaaaaa") {
		t.Fatalf("done %v", d.done)
	}
}

// Going back and forth, and leaving Mission Control, keeps the draft, the
// stream and what waits.
func TestSwitchingViewsLosesNothing(t *testing.T) {
	m, ans, _ := team(t, 80, 24)
	m.Update(ev("tech-lead", moon.EventTurnStart, "go"))
	m.Update(ev("tech-lead", moon.EventDelta, "half "))
	m.openChat("tech-lead")
	typeText(m, "a draft with m, c and ?")
	keys(m, "shift+tab")
	if !m.inMission() {
		t.Fatal("Shift+Tab goes back to Mission")
	}
	m.Update(tea.PasteMsg{Content: "pasted out of sight"})
	m.Update(ev("tech-lead", moon.EventDelta, "an answer"))
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})
	keys(m, "c")
	if out := frame(m); !strings.Contains(out, "half an answer") || !strings.Contains(out, "a draft with m, c and ?") || strings.Contains(out, "pasted") {
		t.Fatalf("chat:\n%s", out)
	}
	if err := m.runCommand("/ui classic"); err != nil {
		t.Fatal(err)
	}
	out := frame(m)
	if m.shell.on || strings.Contains(out, "MOONS") || !strings.Contains(out, "half an answer") || !strings.Contains(out, "a draft with") {
		t.Fatalf("classic:\n%s", out)
	}
	if len(m.queue) != 1 || len(m.merges) != 1 || len(m.plans) != 1 || len(ans.list()) != 0 {
		t.Fatal("something that waited is gone")
	}
	if err := m.runCommand("/ui"); err != nil || !m.inMission() {
		t.Fatalf("back: %v", err)
	}
	if err := m.runCommand("/ui fancy"); err == nil || !m.shell.on {
		t.Error("an unknown view must be refused")
	}
}

// Esc closes one layer at a time and focus returns to the same row, even when
// the list changed under it.
func TestLayersAndFocusReturn(t *testing.T) {
	m, _, _ := team(t, 80, 24)
	lead := m.moons[0].(roledMoon)
	lead.setState(moon.Running)
	keys(m, "tab", "down", "down", "down", "enter", "l", "?")
	if len(m.shell.layers) != 3 || m.shell.mainKey != keyAgent+"t_aaaaaaaaaaaa" {
		t.Fatalf("layers %v, selected %q", m.shell.layers, m.shell.mainKey)
	}
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 48})
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	keys(m, "esc", "esc")
	if top := m.shell.top(); top == nil || top.kind != layerInspector {
		t.Fatalf("layers %v", m.shell.layers)
	}
	m.Update(ev("t_bbbbbbbbbbbb", moon.EventCancelled, "")) // its question goes away
	keys(m, "esc", "esc")
	if len(m.shell.layers) != 0 || m.shell.mainKey != keyAgent+"t_aaaaaaaaaaaa" || !strings.Contains(frame(m), "› ! report ready · t_aaaaaaaaaaaa") {
		t.Fatalf("selected %q:\n%s", m.shell.mainKey, frame(m))
	}
	if lead.cancels != 0 {
		t.Error("Esc in Mission must not cancel a reply")
	}
	m.openChat("tech-lead")
	keys(m, "esc")
	if lead.cancels != 1 {
		t.Error("Esc in the chat cancels the reply, as before")
	}
}

func TestSidebarGroups(t *testing.T) {
	m, _, _ := team(t, 80, 24)
	if out := frame(m); !strings.Contains(out, "▸ Moons [1]") || strings.Contains(out, "○ go-engineer") {
		t.Fatalf("moons start closed:\n%s", out)
	}
	m.shell.sideKey = keyGroup + "templates"
	keys(m, "enter")
	if out := frame(m); !strings.Contains(out, "▾ Moons [1]") || !strings.Contains(out, "○ go-engineer") {
		t.Fatalf("open:\n%s", out)
	}
	keys(m, "b")
	if strings.Contains(frame(m), "Moons [1]") {
		t.Error("b hides the sidebar")
	}
	keys(m, "enter") // the main pane has the focus then
	if l := m.shell.top(); l == nil || l.kind != layerPanel {
		t.Error("Enter opens the first decision")
	}
}

func TestClicksInCommunications(t *testing.T) {
	m, _, _ := team(t, 80, 24)
	m.Update(tea.MouseClickMsg{X: 3, Y: 5, Button: tea.MouseLeft})
	if m.sel != 0 {
		t.Error("Mission has no clicks yet")
	}
	keys(m, "c")
	m.Update(tea.MouseClickMsg{X: 3, Y: 5, Button: tea.MouseLeft}) // one row lower than in the classic view
	if m.currentName() != "go-engineer" {
		t.Errorf("clicked %q", m.currentName())
	}
}

func TestHelpIsTranslatedAndLogIsBounded(t *testing.T) {
	i18n.Set(i18n.Portuguese)
	t.Cleanup(func() { i18n.Set(i18n.English) })
	for _, h := range shellHelp {
		if i18n.T(h.does) == h.does {
			t.Errorf("%q has no pt-BR entry", h.does)
		}
	}
	m, _, _ := team(t, 80, 24)
	for range maxLog + 50 {
		m.Update(ev("tech-lead", moon.EventTurnStart, "the secret plan"))
	}
	if len(m.shell.log) != maxLog || strings.Contains(strings.Join(m.logLines(), "\n"), "secret plan") {
		t.Errorf("%d entries", len(m.shell.log))
	}
}

// The runtime's names can't draw on the screen.
func TestMissionCleansNames(t *testing.T) {
	m, _, _ := team(t, 80, 24)
	m.onPlan(GoalAsk{ID: "p_2", Kind: AskMoon, Moon: "tech-lead", Proposal: &MoonProposal{Name: "x\x1b[2Jy\nz"}})
	out := m.Render()
	if strings.Contains(out, "\x1b[2J") {
		t.Error("an escape sequence reached the screen")
	}
	checkBlock(t, strings.Split(ansi.Strip(out), "\n"), 80, 24)
}

// The app isn't told about workflow gates, so an empty list must not claim
// that nothing waits.
func TestEmptyMissionMentionsGates(t *testing.T) {
	m := New([]Moon{newFake("moon-a-ui")}, PlainText(), WithUI(UIMission, false))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if out := frame(m); !strings.Contains(out, "No decision is listed.") || !strings.Contains(out, "Workflow gates may be missing: /workflow") {
		t.Errorf("frame:\n%s", out)
	}
}

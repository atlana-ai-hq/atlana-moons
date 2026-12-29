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
)

// fleet is team in the Fleet view, with its records, a task the person
// delegated and a proposed moon.
func fleet(t *testing.T, w, h int) (*Model, *fakeDelegator) {
	t.Helper()
	mine := newTask("t_dddddddddddd", "go-engineer", "working")
	m, _, d := team(t, w, h)
	d.tasks = append(d.tasks, mine)
	m.addTask(lastTask{mine, moon.Last{}, mission.TaskFacts{ParentKind: "user"}})
	m.onPlan(GoalAsk{ID: "p_2", Kind: AskMoon, Moon: "tech-lead", Proposal: &MoonProposal{Name: "db-expert", Provider: "claude"}})
	m.Update(overviewMsg(records(m.now())))
	keys(m, "f")
	return m, d
}

func fleetText(m *Model) string {
	rows, _ := m.fleetRows(m.missionState())
	var out []string
	for _, r := range rows {
		out = append(out, ansi.Strip(r.text))
	}
	return strings.Join(out, "\n")
}

func TestFleetFrames(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		for _, s := range shellSizes {
			name := fmt.Sprintf("%s-%dx%d", lang, s[0], s[1])
			m, _ := fleet(t, s[0], s[1])
			t.Run(name, func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			keys(m, "s")
			typeText(m, "t_b")
			t.Run(name+"-filter", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
		}
	}
}

// A proposed moon is listed apart and never looks like one that exists.
func TestProposedMoonIsNotInTheTeam(t *testing.T) {
	m, _ := fleet(t, 120, 40)
	out := fleetText(m)
	_, after, ok := strings.Cut(out, "Proposed, not created\n")
	if !ok || strings.Count(out, "db-expert") != 1 || !strings.Contains(after, "! waits for your answer · db-expert · proposed by tech-lead") {
		t.Fatalf("fleet:\n%s", out)
	}
	if _, ok := m.missionState().Agent("db-expert"); ok {
		t.Error("it is an agent")
	}
	m.shell.mainFocus, m.shell.fleetKey = true, keyDecision+"p_2"
	keys(m, "enter")
	to(t, m, buttonChat)
	keys(m, "enter")
	if !m.shell.chat || m.currentName() != "tech-lead" {
		t.Errorf("Enter opened %q", m.currentName())
	}
	keys(m, "shift+tab", "esc")
	if !m.inMission() || !m.shell.fleet {
		t.Error("Shift+Tab goes back to Fleet")
	}
	// With no decision left open, what waits in the chat comes first.
	keys(m, "c")
	if out := frame(m); !strings.Contains(out, "Shift+Tab Mission") {
		t.Errorf("chat:\n%s", out)
	}
	keys(m, "shift+tab")
	if out := frame(m); m.shell.fleet || !strings.Contains(out, "› ! Answer the") {
		t.Errorf("Shift+Tab:\n%s", out)
	}
	keys(m, "f", "c")
	m.SelectMoon("sentry")
	keys(m, "shift+tab")
	if !m.shell.fleet {
		t.Error("nothing waits there: back to Fleet")
	}
}

func TestEveryFleetRowOpens(t *testing.T) {
	for _, s := range [][2]int{{160, 48}, {80, 24}, {40, 12}, {8, 3}, {1, 1}} {
		m, d := fleet(t, s[0], s[1])
		rows, _ := m.fleetRows(m.missionState())
		seen := map[string]bool{}
		for _, r := range rows {
			if r.key == "" {
				continue
			}
			if seen[r.key] {
				t.Errorf("%s is there twice", r.key)
			}
			seen[r.key] = true
			m.shell.chat, m.shell.mainFocus = false, true
			m.shell.show(true)
			m.shell.fleetKey = r.key
			keys(m, "enter")
			if s[0] >= 40 && !m.shell.chat {
				checkScreen(t, m, s[0], s[1])
			}
			if !m.shell.chat && (m.shell.top() == nil || m.shell.top().panel == nil && strings.Contains(strings.Join(m.inspectorLines(r.key), ""), "any more")) {
				t.Errorf("%s shows nothing", r.key)
			}
			keys(m, "enter", "shift+tab", "esc")
			_ = m.Render()
		}
		// Three moons, one open goal, three open tasks and the proposed moon.
		if len(seen) != 3+1+3+1 || len(d.done) != 0 || m.ta.Value() != "" {
			t.Errorf("%v: rows %v, done %v, draft %q", s, seen, d.done, m.ta.Value())
		}
	}
}

func TestFleetFilter(t *testing.T) {
	m, d := fleet(t, 120, 40)
	keys(m, "s")
	// Every one of these does something else when no filter is open.
	typeText(m, "mfclb?/s")
	if m.shell.filter != "mfclb?/s" || !m.shell.fleet || m.shell.chat || m.shell.top() != nil || m.ta.Value() != "" {
		t.Fatalf("filter %q, chat %v, layer %v, draft %q", m.shell.filter, m.shell.chat, m.shell.top(), m.ta.Value())
	}
	if out := frame(m); !strings.Contains(out, "Filter: mfclb?/s") || !strings.Contains(out, "found: 0") || !strings.Contains(out, "Nothing listed here matches.") {
		t.Errorf("nothing found:\n%s", out)
	}
	keys(m, "enter") // there is no row
	if m.shell.chat || m.shell.top() != nil {
		t.Error("Enter opened something")
	}
	for range 10 {
		keys(m, "backspace")
	}
	if m.shell.filter != "" || !strings.Contains(frame(m), "Watchers") {
		t.Errorf("filter %q", m.shell.filter)
	}

	typeText(m, "NEEDS t_b") // every word, in any case
	out := fleetText(m)
	if m.shell.fleetKey != keyAgent+"t_bbbbbbbbbbbb" || strings.Contains(out, "t_aaaaaaaaaaaa") || strings.Contains(out, "sentry") {
		t.Errorf("selected %q:\n%s", m.shell.fleetKey, out)
	}
	for _, above := range []string{"Orchestrators", "tech-lead", "Add a login page"} { // where it belongs
		if !strings.Contains(out, above) {
			t.Errorf("no %q in:\n%s", above, out)
		}
	}
	keys(m, "enter")
	if top := m.shell.top(); top == nil || top.key != keyAgent+"t_bbbbbbbbbbbb" {
		t.Fatalf("Enter opened %v", top)
	}
	keys(m, "x", "esc") // what is on top has the keys, and closes first
	if m.shell.top() != nil || m.shell.filter != "NEEDS t_b" {
		t.Errorf("layers %v, filter %q", m.shell.layers, m.shell.filter)
	}
	keys(m, "esc")
	if m.shell.filtering || m.shell.filter != "" || m.shell.fleetKey != keyAgent+"t_bbbbbbbbbbbb" || !strings.Contains(fleetText(m), "sentry") {
		t.Errorf("closed: filter %q, selected %q", m.shell.filter, m.shell.fleetKey)
	}
	if len(d.done) != 0 {
		t.Errorf("done %v", d.done)
	}
}

func TestFilterTakesPasteAndStaysShort(t *testing.T) {
	m, _ := fleet(t, 80, 24)
	m.Update(tea.PasteMsg{Content: "out of sight"})
	keys(m, "s")
	m.Update(tea.PasteMsg{Content: "sen\x1b[31mtry\n"})
	if m.shell.filter != "sentry" || m.shell.fleetKey != keyAgent+"sentry" || m.ta.Value() != "" {
		t.Errorf("filter %q, selected %q, draft %q", m.shell.filter, m.shell.fleetKey, m.ta.Value())
	}
	m.Update(tea.PasteMsg{Content: strings.Repeat("界", 500)})
	if n := len([]rune(m.shell.filter)); n != maxFilter {
		t.Errorf("%d characters", n)
	}
	for _, s := range [][2]int{{160, 48}, {80, 24}, {60, 12}, {40, 12}} {
		m.Update(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		checkScreen(t, m, s[0], s[1])
	}
	keys(m, "esc", "s")
	typeText(m, "a b")
	if m.shell.filter != "a b" {
		t.Errorf("a space: %q", m.shell.filter)
	}
}

// What couldn't be read is said, also while a filter hides the rest.
func TestFleetSaysWhatItDoesNotKnow(t *testing.T) {
	m, _ := fleet(t, 120, 40)
	o := records(m.now())
	o.Goals = mission.Section[mission.Goal]{Err: "can't read g_7"}
	m.Update(overviewMsg(o))
	keys(m, "s")
	typeText(m, "nobody")
	if out := fleetText(m); !strings.Contains(out, "? Goals: unknown · can't read g_7") {
		t.Errorf("unread:\n%s", out)
	}
	keys(m, "esc")
	m.Update(overviewMsg(records(m.now().Add(-time.Minute))))
	out := fleetText(m)
	for _, want := range []string{"Goals may be out of date (1 min ago)", "as set, not checked", "Finished tasks not shown: 1"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	details := ansi.Strip(strings.Join(m.inspectorLines(keyAgent+"sentry"), "\n"))
	if !strings.Contains(details, "Model: not set") || !strings.Contains(details, "Ready: not checked here") {
		t.Errorf("details:\n%s", details)
	}
}

func TestSidebarOpensFleet(t *testing.T) {
	m, _, _ := team(t, 80, 24)
	keys(m, "down", "enter")
	if !m.shell.fleet || !strings.Contains(frame(m), "MOONS · Fleet") {
		t.Fatalf("Enter on Fleet:\n%s", frame(m))
	}
	keys(m, "m")
	if m.shell.fleet || m.shell.sideKey != keyView+viewMission {
		t.Errorf("m: fleet %v, selected %q", m.shell.fleet, m.shell.sideKey)
	}
	keys(m, "s") // only Fleet has a filter
	if m.shell.filtering {
		t.Error("s opened a filter in Mission")
	}
}

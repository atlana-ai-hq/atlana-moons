package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// twoTeams is the workspace screen over two projects whose moons, tasks and
// questions have the same names, and one that isn't running.
func twoTeams(t *testing.T, w, h int) (ws *Workspace, a, b *answers) {
	t.Helper()
	ws = NewWorkspace(WorkspaceConfig{Name: "acme", Projects: []string{"app", "docs", "site"}, Attention: AttentionHighlight})
	t.Cleanup(func() { setAttention(AttentionPulse) })
	ws.Update(tea.WindowSizeMsg{Width: w, Height: h})
	open := func(i int) *answers {
		m, ans, _ := team(t, w, h, WithAttached(ws.places[i].id))
		ws.Update(placeOpenMsg{i: i, sess: &WorkspaceSession{App: m, Done: make(chan struct{}), Close: func() {}}})
		return ans
	}
	a, b = open(0), open(2)
	ws.Update(placeOpenMsg{i: 1, err: errors.New("project docs isn't running; start the workspace with `moons workspace serve`")})
	ws.Update(workspaceReadMsg{Branches: map[string]string{"app": "main", "site": "release"}, Goals: []WorkspaceGoal{{ID: "g_1", Title: "Rename the --root flag", Tokens: "39k of 300k tokens", Done: 1, Steps: []WorkspaceStep{
		{Name: "contract", Project: "app", Moon: "go-engineer", Task: "t_cccccccccccc", Status: "done", Why: "merged into main (1a2b3c4d5e6f)", State: mission.StatusApproved},
		{Name: "client", Project: "site", Moon: "go-engineer", Task: "t_aaaaaaaaaaaa", Status: "to approve", State: mission.StatusReportReady},
		{Name: "page", Project: "docs", Moon: "writer", Status: "waiting", Why: "client isn't merged yet", State: mission.StatusIdle},
	}}}})
	return ws, a, b
}

func wsKeys(w *Workspace, ks ...string) {
	for _, k := range ks {
		w.Update(pressKey(k))
	}
}

func wsFrame(w *Workspace) string { return ansi.Strip(w.Render()) }

// pick goes down the list to the row with every text.
func pick(t *testing.T, w *Workspace, texts ...string) {
	t.Helper()
	wsKeys(w, "pgup", "pgup", "pgup")
	for range 40 {
		for _, r := range w.rows() {
			if r.key != w.key {
				continue
			}
			ok := true
			for _, s := range texts {
				ok = ok && strings.Contains(ansi.Strip(r.text), s)
			}
			if ok {
				return
			}
		}
		wsKeys(w, "down")
	}
	t.Fatalf("no row %q:\n%s", texts, wsFrame(w))
}

// Until a key is pressed, the first thing that waits is selected, also while
// the projects are still connecting.
func TestWorkspaceStartsAtWhatWaits(t *testing.T) {
	w, _, _ := twoTeams(t, 100, 40)
	for range 3 {
		if _, _, _, ok := askedAt(w.key); !ok {
			t.Fatalf("selected %s", w.key)
		}
		w.Update(placeMsg{i: 0, gen: 1, msg: frameMsg{}})
	}
}

func TestWorkspaceFrames(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		for _, s := range [][2]int{{80, 24}, {120, 40}} {
			w, _, _ := twoTeams(t, s[0], s[1])
			name := fmt.Sprintf("%s-%dx%d", lang, s[0], s[1])
			check := func(part string) {
				t.Run(name+"-"+part, func(t *testing.T) {
					checkBlock(t, strings.Split(w.Render(), "\n"), s[0], s[1])
					golden.RequireEqual(t, wsFrame(w))
				})
			}
			check("list")
			wsKeys(w, "?")
			check("help")
			wsKeys(w, "?", "enter")
			check("question")
			wsKeys(w, "esc")
			check("project")
		}
	}
}

// Both projects have a question with the same ID about the same tool. Enter
// opens the one of the row, and the answer reaches only that one.
func TestWorkspaceOpensTheRightQuestion(t *testing.T) {
	for _, c := range []struct{ project, head string }{{"app", "project app (main)"}, {"site", "project site (release)"}} {
		w, a, b := twoTeams(t, 100, 40)
		mine, other := a, b
		if c.project == "site" {
			mine, other = b, a
		}
		pick(t, w, c.project, "Allow Bash?")
		wsKeys(w, "enter")
		if out := wsFrame(w); !strings.Contains(out, c.head) || !strings.Contains(out, "Allow once") || !strings.Contains(out, "make deploy") {
			t.Fatalf("%s:\n%s", c.project, out)
		}
		if len(mine.got)+len(other.got) != 0 {
			t.Fatal("opening answered")
		}
		wsKeys(w, "tab", "enter")
		if len(mine.got) != 1 || !mine.got[0] || len(other.got) != 0 {
			t.Errorf("%s: %v and %v", c.project, mine.got, other.got)
		}
		wsKeys(w, "esc", "esc")
		if w.open != -1 || strings.Count(wsFrame(w), "Allow Bash?") != 1 {
			t.Errorf("back:\n%s", wsFrame(w))
		}
	}
}

// The count is the sum of the projects', and the list has each once.
func TestWorkspaceCountsOnce(t *testing.T) {
	w, _, _ := twoTeams(t, 120, 40)
	sum := 0
	for _, p := range w.places {
		if m := p.app(); m != nil {
			sum += len(m.missionState().Decisions)
		}
	}
	rows := 0
	for _, r := range w.rows() {
		if strings.HasPrefix(r.key, keyAsk) {
			rows++
		}
	}
	if sum != 6 || rows != sum || !strings.Contains(wsFrame(w), "[! 6 waiting for you]") {
		t.Errorf("sum %d, rows %d:\n%s", sum, rows, wsFrame(w))
	}
}

// No key of the list answers anything.
func TestWorkspaceListAnswersNothing(t *testing.T) {
	w, a, b := twoTeams(t, 100, 40)
	for _, r := range w.rows() {
		if r.key == "" {
			continue
		}
		w.key = r.key
		wsKeys(w, "y", "n", "a", "A", "r", "tab", "space", "y")
		w.Update(tea.PasteMsg{Content: "/approve t_aaaaaaaaaaaa"})
	}
	if len(a.got)+len(b.got) != 0 || w.open != -1 {
		t.Errorf("answered: %v %v", a.got, b.got)
	}
}

// When the selected question goes, an Enter on its way opens no other one.
func TestWorkspaceQuestionGoes(t *testing.T) {
	w, _, _ := twoTeams(t, 100, 40)
	pick(t, w, "site", "Allow Bash?")
	if !w.chose {
		t.Fatal("the selection still moves by itself")
	}
	site := w.places[2]
	site.app().queue = nil // answered elsewhere
	w.Update(placeMsg{i: 2, gen: site.gen, msg: frameMsg{}})
	if w.key != keyPlace+"2" || !strings.Contains(wsFrame(w), "that question in site doesn't wait any more") {
		t.Errorf("selected %s:\n%s", w.key, wsFrame(w))
	}
	wsKeys(w, "enter")
	if w.open != 2 || site.app().shell.top() != nil {
		t.Error("it opened a question")
	}
}

// A project whose connection ends is shown as such. Its old messages and its
// old questions are gone, also when a new connection has the same IDs.
func TestWorkspaceProjectGoes(t *testing.T) {
	w, _, _ := twoTeams(t, 100, 40)
	pick(t, w, "site", "Allow Bash?")
	old, gen := w.key, w.places[2].gen
	wsKeys(w, "enter")
	w.Update(placeGoneMsg{i: 2, gen: gen})
	if out := wsFrame(w); w.open != -1 || !strings.Contains(out, "the connection to site closed") || !strings.Contains(out, "[! 3 waiting for you]") {
		t.Fatalf("gone:\n%s", out)
	}
	w.Update(placeMsg{i: 2, gen: gen, msg: frameMsg{}})
	m, _, _ := team(t, 100, 40)
	w.Update(placeOpenMsg{i: 2, sess: &WorkspaceSession{App: m, Done: make(chan struct{}), Close: func() {}}})
	w.Update(placeGoneMsg{i: 2, gen: gen}) // of the connection before
	if w.places[2].app() != m {
		t.Error("an old message closed the new connection")
	}
	for _, r := range w.rows() {
		if r.key == old {
			t.Error("the old question's row came back")
		}
	}
}

// Leaving a project keeps its drafts, and ends nothing.
func TestWorkspaceLeavingKeepsWork(t *testing.T) {
	w, a, _ := twoTeams(t, 100, 40)
	pick(t, w, "app", "moons: 3")
	wsKeys(w, "enter", "c", "h", "i", "esc") // Esc in a chat is the chat's
	if w.open != 0 {
		t.Fatal("Esc left from a chat")
	}
	_, c := w.Update(pressKey("ctrl+c"))
	msg := c()
	if _, ok := msg.(tea.QuitMsg); ok {
		t.Fatal("it would end the whole screen")
	}
	w.Update(msg)
	if w.open != -1 {
		t.Fatal("still open")
	}
	pick(t, w, "site", "moons: 3")
	wsKeys(w, "enter")
	if strings.Contains(wsFrame(w), "hi") && w.places[2].app().ta.Value() != "" {
		t.Error("the draft is in the other project")
	}
	wsKeys(w, "esc")
	pick(t, w, "app", "moons: 3")
	wsKeys(w, "enter")
	if got := w.places[0].app().ta.Value(); got != "hi" {
		t.Errorf("the draft: %q", got)
	}
	if len(a.got) != 0 {
		t.Error("leaving answered")
	}
	if _, c := twoTeamsList(t).Update(pressKey("ctrl+c")); c == nil {
		t.Error("Ctrl+C in the list leaves")
	}
}

func twoTeamsList(t *testing.T) *Workspace { w, _, _ := twoTeams(t, 80, 24); return w }

// A step leads to its task's question; a project that can't be opened says why.
func TestWorkspaceSteps(t *testing.T) {
	w, _, _ := twoTeams(t, 100, 40)
	pick(t, w, "client", "to approve")
	wsKeys(w, "enter")
	if out := wsFrame(w); w.open != 2 || !strings.Contains(out, "Review task t_aaaaaaaaaaaa") {
		t.Errorf("step:\n%s", out)
	}
	wsKeys(w, "esc", "esc")
	w.goals[0].Steps[0].Task = "g_1" // an orchestrator's step is a goal, and its plan waits
	pick(t, w, "contract")
	wsKeys(w, "enter")
	if out := wsFrame(w); w.open != 0 || !strings.Contains(out, "Answer the plan of tech-lead") || !strings.Contains(out, "[Decision]") {
		t.Errorf("orchestrator's step:\n%s", out)
	}
	wsKeys(w, "esc", "esc")
	pick(t, w, "page", "waiting")
	wsKeys(w, "enter")
	if out := wsFrame(w); w.open != -1 || !strings.Contains(out, "docs: project docs isn't running") {
		t.Errorf("stopped:\n%s", out)
	}
}

func TestWorkspaceSmallAndASCII(t *testing.T) {
	for _, s := range [][2]int{{160, 48}, {40, 12}, {20, 5}, {8, 3}, {1, 1}} {
		w, _, _ := twoTeams(t, s[0], s[1])
		if s[0] >= 40 {
			checkBlock(t, strings.Split(w.Render(), "\n"), s[0], s[1])
		}
		wsKeys(w, "?", "?", "down", "pgdown", "end", "enter", "esc")
		_ = w.Render()
	}
	w, _, _ := twoTeams(t, 80, 24)
	w.cfg.ASCII = true
	for _, open := range []bool{false, true} {
		if open {
			wsKeys(w, "?")
		}
		for _, r := range wsFrame(w) {
			if r > 126 {
				t.Fatalf("%q in:\n%s", r, wsFrame(w))
			}
		}
	}
}

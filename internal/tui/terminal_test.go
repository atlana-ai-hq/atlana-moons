package tui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

// Mission-control US-5: every view on the terminals people have.

// oddName has an accent, a combining accent, wide characters and an emoji of
// several code points.
const oddName = "ação cafe\u0301 日本語 👩‍🚀"

// everything is a session where each view has something to show.
type everything struct {
	*reviewer
	git *gitReader
	ev  *evidenceReader
	rep *reporter
}

func (e everything) Git(ctx context.Context, q mission.GitRequest) (mission.GitPage, error) {
	return e.git.Git(ctx, q)
}

func (e everything) Evidence(ctx context.Context, q mission.EvidenceRequest) (mission.EvidencePage, error) {
	return e.ev.Evidence(ctx, q)
}

func (e everything) TaskReport(ctx context.Context, q mission.ReportRequest) (mission.ReportPage, error) {
	return e.rep.TaskReport(ctx, q)
}

// fullTeam has every view filled and every kind of decision waiting, with
// name wherever a person or a moon can write text.
func fullTeam(t *testing.T, w, h int, name string) (*Model, *answers, *reviewer) {
	t.Helper()
	m, _ := busyTeam(t, w, h)
	r := &reviewer{fakeDelegator: m.tasks.(*fakeDelegator), v: goodReview(), pages: patchPage}
	r.v.Report = "# " + name + "\n\n" + strings.Repeat(name+" ", 30) + "\n\n- done"
	r.v.Files[0].Path = "web/" + name + ".go"
	r.v.Conflicts, r.v.Trial = []string{name}, mission.TrialConflicts
	m.merges[0].commit = r.v.Commit
	page := gitProject()
	page.Branch, page.Names = name, []string{name}
	page.Uncommitted.Files[0].Path = name
	page.Uncommitted.Files[1].Path = "logo.png"
	page.Commits[0].Author, page.Commits[0].Subject = name, strings.Repeat(name+" ", 12)
	g := &gitReader{pages: map[string]mission.GitPage{"||0": page, "|" + name + "|0": patchOf("@@ -1 +1 @@\n-"+name+"\n+\t"+strings.Repeat(name+" ", 12)+"\n", 0)}}
	e := &evidenceReader{page: mission.EvidencePage{TotalRuns: 1, Watcher: true,
		Runs:   []mission.SavedRun{{ID: "op_000000000001", At: clock10, Operation: "go.test", Status: "failed", Task: reviewed, Commit: headA, Log: true}},
		Alerts: []mission.Alert{{ID: "a_1", At: clock10, Rule: "secret_leak", Severity: "high", Moon: "go-engineer", Summary: name, Action: name}}},
		texts: map[string]mission.RunText{"op_000000000001|false|0": {Text: "{\"name\": \"" + strings.Repeat(name+" ", 12) + "\"}", Complete: true}}}
	m.usageReport = func(usage.By) ([]usage.Row, error) { return []usage.Row{{Name: "tech-lead", In: 90, Out: 10}}, nil }
	m.tasks = everything{r, g, e, &reporter{pages: []mission.ReportPage{reportPageOf(r.v.Report)}}}
	m.Update(MoonEventMsg{Event: moon.Event{Moon: "tech-lead", Kind: moon.EventToolCall, At: clock10, Tool: &provider.ToolInfo{ID: "odd", Name: "Bash", Input: `{"command":"echo ` + strings.Repeat(name+" ", 12) + `"}`}}})

	step := []PlanStep{{N: 1, Title: name, Template: "go-engineer", Prompt: strings.Repeat(name+" ", 40)}}
	m.plans[0].ask.Steps = step
	m.onPlan(GoalAsk{ID: "p_3", Kind: AskDelegate, Goal: "g_1", Moon: "tech-lead", Changed: true, Steps: step})
	m.onPlan(GoalAsk{ID: "p_4", Kind: AskMoon, Moon: "tech-lead", Clash: true, Proposal: &MoonProposal{Name: "db", Role: "worker", Provider: "p", Purpose: name, Tasks: []string{name}}})
	m.onProposal("general", bus.ChannelMsg{Proposal: &bus.Proposal{ID: "gp_1", Topic: name, Members: []string{"tech-lead", "go-engineer"}, From: "tech-lead", Status: bus.ProposalPending}}, false)
	m.us6.pending = &ScriptApprovalMsg{Request: scripts.Request{Moon: "tech-lead", Script: scripts.Script{Name: "lint", Run: "echo " + strings.Repeat(name+" ", 30)}, Changed: true}, Reply: make(chan bool, 1)}
	m.us6.seq = 99
	o := records(m.now())
	o.Goals.Items[1].Request, o.Goals.Items[1].Steps[0].Title = name, name
	o.Runs.Items[1].Steps[1].Question = name
	o.Alerts.Items[3].Summary = name
	m.Update(overviewMsg(o))
	ans := &answers{}
	m.queue[0].perm = ans.perm("Bash", "echo "+name)
	return m, ans, r
}

// scene is a view, and the keys that open it from Mission.
type scene struct {
	name string
	do   func(m *Model)
}

func scenes() []scene {
	press := func(ks ...string) func(*Model) { return func(m *Model) { hit(m, ks...) } }
	row := func(key string, ks ...string) func(*Model) {
		return func(m *Model) {
			m.shell.mainFocus, m.shell.mainKey = true, key
			hit(m, append([]string{"enter"}, ks...)...)
		}
	}
	list := []scene{
		{"mission", press()},
		{"goal", row(keyGoal + "g_1")},
		{"task", row(keyAgent + "t_bbbbbbbbbbbb")},
		{"fleet", press("f")},
		{"filter", func(m *Model) { hit(m, "f", "s"); m.Update(tea.PasteMsg{Content: "go"}) }},
		{"help", press("?")},
		{"activity", press("l")},
		{"output", press("l", "enter")},
		{"git", press("g")},
		{"patch", press("g", "enter")},
		{"evidence", press("e")},
		{"run", press("e", "enter")},
		{"report", func(m *Model) { m.shell.sideKey = keyAgent + reviewed; hit(m, "enter", "tab", "enter") }},
		{"file", row(keyDecision+reviewed, "shift+tab", "enter")},
		{"chat", press("c")},
	}
	for _, id := range everyDecision {
		list = append(list, scene{"decision-" + id, row(keyDecision + id)})
	}
	return list
}

var everyDecision = []string{reviewed, "question-3", "question-99", "p_1", "p_3", "p_4", "gp_1", "a_9"}

func inBoth(t *testing.T, do func(t *testing.T, lang i18n.Lang)) {
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		t.Cleanup(func() { i18n.Set(i18n.English) })
		t.Run(string(lang), func(t *testing.T) { do(t, lang) })
	}
}

// Every scene opens what its name says, so the tests below aren't about the
// Mission view twenty times.
func TestScenesOpen(t *testing.T) {
	seen := map[string]string{}
	for _, s := range scenes() {
		m, _, _ := fullTeam(t, 80, 24, oddName)
		s.do(m)
		out := frame(m)
		if other, ok := seen[out]; ok {
			t.Errorf("%s shows the same as %s:\n%s", s.name, other, out)
		}
		seen[out] = s.name
		if l := m.shell.top(); strings.HasPrefix(s.name, "decision-") && (l == nil || l.panel == nil || l.panel.d.ID != strings.TrimPrefix(s.name, "decision-")) {
			t.Errorf("%s: %+v", s.name, l)
		}
	}
}

// Accents, wide characters and emoji keep every row at the screen's width,
// at every size, and a frame of each view shows how they look.
func TestOddNamesKeepTheFrame(t *testing.T) {
	inBoth(t, func(t *testing.T, lang i18n.Lang) {
		for _, s := range scenes() {
			sizes := append([][2]int{{61, 12}, {40, 12}}, shellSizes...)
			if lang != i18n.English {
				sizes = [][2]int{{40, 12}, {80, 24}} // the views' own frames cover the rest
			}
			for _, size := range sizes {
				m, _, _ := fullTeam(t, size[0], size[1], oddName)
				s.do(m)
				if s.name != "chat" { // the classic view under a header; its own frames cover it
					checkScreen(t, m, size[0], size[1])
				}
				if lang == i18n.English && size == [2]int{80, 24} {
					t.Run(s.name, func(t *testing.T) { golden.RequireEqual(t, frame(m)) })
				}
			}
		}
	})
}

// On a terminal without UTF-8, what moons draws is ASCII in every view. Text
// in another alphabet stays: moons doesn't rewrite names or translations.
func TestASCIIEveryView(t *testing.T) {
	inBoth(t, func(t *testing.T, lang i18n.Lang) {
		for _, s := range scenes() {
			m, _, _ := fullTeam(t, 120, 40, "plain")
			m.shell.ascii = true
			s.do(m)
			for _, r := range frame(m) {
				if r > 126 && (lang == i18n.English || !unicode.IsLetter(r)) {
					t.Errorf("%s: %q in:\n%s", s.name, r, frame(m))
					break
				}
			}
		}
	})
}

// Without colour the focus still shows: moving it changes the text.
func TestFocusShowsWithoutColour(t *testing.T) {
	for _, s := range scenes() {
		m, _, _ := fullTeam(t, 80, 24, "plain")
		s.do(m)
		if s.name == "help" || s.name == "chat" || s.name == "output" || s.name == "goal" || s.name == "patch" || s.name == "report" {
			continue // nothing to choose there
		}
		before := frame(m)
		for _, k := range []string{"tab", "up", "down"} {
			hit(m, k)
			if frame(m) != before {
				break
			}
			if k == "down" {
				t.Errorf("%s: nothing shows where the focus is:\n%s", s.name, before)
			}
		}
	}
}

// Resizing keeps what is open, the selection and what was typed.
func TestResizeKeepsYourPlace(t *testing.T) {
	for _, s := range scenes() {
		for _, before := range [][]string{nil, {"tab", "down"}} {
			m, _, _ := fullTeam(t, 80, 24, oddName)
			s.do(m)
			hit(m, before...)
			want := frame(m)
			for _, size := range [][2]int{{160, 48}, {40, 12}, {61, 10}, {120, 40}, {20, 5}, {80, 24}} {
				m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				if out := m.Render(); s.name != "chat" && size[0] >= 40 {
					checkBlock(t, strings.Split(out, "\n"), size[0], size[1])
				}
			}
			if got := frame(m); got != want {
				t.Errorf("%s after %v: was\n%s\nis\n%s", s.name, before, want, got)
			}
		}
	}
}

// A half-written reason survives a resize and is what is sent.
func TestResizeKeepsTheReason(t *testing.T) {
	m, _, r := fullTeam(t, 80, 24, oddName)
	open(m, reviewed)
	to(t, m, buttonNo)
	act(m, "enter")
	typeText(m, "fix the ")
	for _, size := range [][2]int{{40, 12}, {160, 48}, {80, 24}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		_ = m.Render()
	}
	m.Update(tea.PasteMsg{Content: oddName})
	act(m, "enter", "enter")
	if want := "reject " + reviewed + " fix the " + oddName; !slices.Equal(r.done, []string{want}) {
		t.Errorf("done %q, want %q", r.done, want)
	}
}

// At the smallest size every decision can be read to its end, and each of its
// buttons shows when it has the focus.
func TestEveryDecisionFitsSmallScreens(t *testing.T) {
	inBoth(t, func(t *testing.T, _ i18n.Lang) {
		for _, id := range everyDecision {
			m, _, _ := fullTeam(t, 80, 24, oddName)
			open(m, id)
			p := m.shell.top().panel
			var labels []string
			for range m.panelButtons(p) {
				act(m, "tab")
				list := m.panelButtons(p)
				label := list[focusedButton(p, list)].label
				labels = append(labels, label)
				if !strings.Contains(frame(m), "[ "+label+" ]") {
					t.Errorf("%s: %q isn't on the screen:\n%s", id, label, frame(m))
				}
			}
			if !slices.Contains(labels, i18n.T("Reject")) && !slices.Contains(labels, i18n.T("Deny")) {
				t.Errorf("%s: no way to say no in %q", id, labels)
			}
			var shown strings.Builder
			for range 40 {
				shown.WriteString(frame(m))
				act(m, "down")
			}
			for _, l := range m.panelLines(p, 78) {
				if l = strings.TrimSpace(ansi.Strip(l)); l != "" && !strings.Contains(shown.String(), l) {
					t.Errorf("%s: %q can't be reached", id, l)
				}
			}
		}
	})
}

// Going to the classic view and back, from anywhere, keeps what waits; an
// answer given in one view is gone from the other.
func TestSwitchingKeepsEveryDecision(t *testing.T) {
	ids := func(m *Model) (out []string) {
		for _, d := range m.missionState().Decisions {
			out = append(out, d.ID)
		}
		return out
	}
	for _, s := range scenes() {
		m, ans, r := fullTeam(t, 80, 24, oddName)
		s.do(m)
		want := ids(m)
		if len(want) != len(everyDecision) {
			t.Fatalf("waiting %v", want)
		}
		goals := len(m.missionState().Goals.Items)
		for _, view := range []string{"classic", "mission", "classic"} {
			if err := m.runCommand("/ui " + view); err != nil {
				t.Fatal(err)
			}
			_ = m.Render()
			if got := ids(m); !slices.Equal(got, want) || len(m.missionState().Goals.Items) != goals {
				t.Fatalf("%s, %s: %v, want %v", s.name, view, got, want)
			}
		}
		if len(ans.list()) != 0 || len(r.done) != 0 || m.us6.pending == nil {
			t.Fatalf("%s: switching answered something: %v %v", s.name, ans.list(), r.done)
		}
		m.openChat(reviewed)
		m.shell.chat = false
		typeText(m, "/approve "+reviewed)
		_, cmd := m.Update(pressKey("enter"))
		runNow(m, cmd)
		if len(r.done) != 1 {
			t.Fatalf("%s: done %v", s.name, r.done)
		}
		m.onTaskUpdate(TaskUpdate{ID: reviewed, Moon: "go-engineer", Status: "approved"}) // what the runtime says next
		if err := m.runCommand("/ui mission"); err != nil {
			t.Fatal(err)
		}
		if got := ids(m); slices.Contains(got, reviewed) || len(got) != len(want)-1 {
			t.Errorf("%s: %v", s.name, got)
		}
	}
}

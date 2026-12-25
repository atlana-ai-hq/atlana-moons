package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

const reviewed = "t_aaaaaaaaaaaa"

// reviewer is a fakeDelegator that also reviews tasks.
type reviewer struct {
	*fakeDelegator
	v     mission.TaskReview
	pages func(mission.ReviewRequest) (mission.TaskReview, error)
	asked []mission.ReviewRequest
}

func (r *reviewer) ReviewTask(_ context.Context, q mission.ReviewRequest) (mission.TaskReview, error) {
	r.asked = append(r.asked, q)
	if q.Page() && r.pages != nil {
		return r.pages(q)
	}
	return r.v, r.err
}

func (r *reviewer) ApproveInto(_ context.Context, id, commit string, into mission.Target, _ string) (TaskMerge, error) {
	r.done = append(r.done, "into "+id+" "+commit+" "+into.Branch+" "+into.Commit)
	return TaskMerge{Into: into.Branch, Commit: "0123456789"}, r.err
}

func (r *reviewer) Workflow(_ context.Context, _ string, args []string) (string, error) {
	r.done = append(r.done, strings.Join(args, " "))
	return "answered", r.err
}

func (r *reviewer) AnswerGate(_ context.Context, approval, run, step string, yes bool, note string) (string, error) {
	r.done = append(r.done, strings.TrimSpace(fmt.Sprintf("gate %s %s %s %v %s", approval, run, step, yes, note)))
	return "step answered", r.err
}

func goodReview() mission.TaskReview {
	return mission.TaskReview{Task: reviewed, Moon: "go-engineer", Commit: "c0ffee1234", Checked: true, Report: "Added the login page.\n\nTests pass.",
		Into: mission.Target{Branch: "main", Commit: "deadbeef99"}, Commits: 2, Trial: mission.TrialClean, TotalFiles: 3, Added: 12, Deleted: 3,
		Files: []mission.ReviewFile{{Path: "web/login.go", Status: "A", Added: 10}, {Path: "web/routes.go", Status: "M", Added: 2, Deleted: 3}, {Path: "logo.png", Status: "A", Binary: true}}}
}

func patchPage(q mission.ReviewRequest) (mission.TaskReview, error) {
	return mission.TaskReview{Commit: q.Commit, Patch: &mission.ReviewPatch{ReviewFile: mission.ReviewFile{Path: q.Path, Status: "M"},
		Text: "@@ -1,2 +1,2 @@\n context of " + q.Path + "\n-old\n+\tnew\n", Complete: true}}, nil
}

// act presses keys and runs what they start.
func act(m *Model, ks ...string) {
	for _, k := range ks {
		_, cmd := m.Update(pressKey(k))
		deliverReviews(m, cmd)
	}
}

// deliverReviews runs cmd and what its answers start in turn.
func deliverReviews(m *Model, cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		for _, c := range msg {
			deliverReviews(m, c)
		}
	case reviewMsg, answeredMsg, taskDoneMsg:
		_, next := m.Update(msg)
		deliverReviews(m, next)
	}
}

// to moves the focus of the open panel to a button.
func to(t *testing.T, m *Model, id string) {
	t.Helper()
	for range 12 {
		act(m, "tab")
		if m.shell.top().panel.focus == id {
			return
		}
	}
	t.Fatalf("no button %q:\n%s", id, frame(m))
}

// panelTeam is team with a task that can be reviewed.
func panelTeam(t *testing.T, w, h int, opts ...Option) (*Model, *answers, *reviewer) {
	t.Helper()
	r := &reviewer{fakeDelegator: &fakeDelegator{}, v: goodReview(), pages: patchPage}
	m, ans, d := team(t, w, h, append([]Option{func(m *Model) { r.tasks = m.tasks.(*fakeDelegator).tasks; m.tasks = r }}, opts...)...)
	r.fakeDelegator = d
	m.merges[0].commit = r.v.Commit
	return m, ans, r
}

func open(m *Model, id string) {
	m.shell.mainFocus, m.shell.mainKey = true, keyDecision+id
	act(m, "enter")
}

func wants(t *testing.T, out string, texts ...string) {
	t.Helper()
	for _, s := range texts {
		if !strings.Contains(out, s) {
			t.Errorf("no %q in:\n%s", s, out)
		}
	}
}

// text is the panel's whole text, whatever the screen shows.
func text(m *Model) string {
	return strings.Join(m.panelLines(m.shell.top().panel, 200), "\n")
}

func TestPanelFrames(t *testing.T) {
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		t.Cleanup(func() { i18n.Set(i18n.English) })
		for _, s := range shellSizes {
			m, _, r := panelTeam(t, s[0], s[1])
			r.v.Blockers = []mission.Blocker{{Code: "dirty_checkout", Text: "main has uncommitted changes; commit or stash them, then approve again"}}
			shot := func(name string) {
				t.Run(fmt.Sprintf("%s-%dx%d-%s", lang, s[0], s[1], name), func(t *testing.T) {
					checkScreen(t, m, s[0], s[1])
					golden.RequireEqual(t, frame(m))
				})
			}
			open(m, reviewed)
			shot("review")
			to(t, m, buttonNext)
			act(m, "enter")
			shot("file")
			act(m, "esc")
			open(m, "question-3")
			shot("permission")
			act(m, "esc")
			open(m, reviewed)
			to(t, m, buttonNo)
			act(m, "enter")
			typeText(m, "keep the old route")
			shot("reject")
		}
	}
}

// Holding Enter down, or any letter, answers nothing, for any request: not
// even with the focus on a button that would.
func TestPanelAnswersNothing(t *testing.T) {
	m, ans, r := panelTeam(t, 80, 24)
	m.Update(overviewMsg(records(m.now())))
	for _, d := range m.missionState().Decisions {
		for range 6 {
			open(m, d.ID) // opens it, then Back closes it
		}
		if m.shell.chat {
			t.Fatalf("%s: Enter left Mission", d.ID)
		}
		m.shell.layers = nil
		open(m, d.ID)
		letters := func() {
			for c := ' '; c <= '~'; c++ {
				if strings.ContainsRune("bcefglm?/", c) { // they open other views
					continue
				}
				m.Update(tea.KeyPressMsg{Code: c, Text: string(c)})
			}
		}
		letters()
		if l := m.shell.top(); l == nil || l.panel == nil || l.panel.focus != buttonBack {
			t.Fatalf("%s: a letter moved something", d.ID)
		}
		act(m, "tab")
		letters()
		m.shell.layers = nil
	}
	if len(ans.list()) != 0 || len(r.done) != 0 || m.ta.Value() != "" {
		t.Errorf("answers %v, done %v", ans.list(), r.done)
	}
}

func TestPanelReview(t *testing.T) {
	m, _, r := panelTeam(t, 100, 40)
	open(m, reviewed)
	wants(t, text(m), "commit c0ffee1 is merged into main (deadbee)", "Commits: 2", "✓ Nothing known", "none in a trial merge", " │ Added the login page.", "Changed files: 3 (+12 -3)", "logo.png · binary", "/approve "+reviewed)

	r.v.Blockers = []mission.Blocker{{Text: "one"}, {Text: "two"}}
	r.v.Trial, r.v.Conflicts, r.v.FiltersOff = mission.TrialConflicts, []string{"web/routes.go"}, []string{"lfs"}
	to(t, m, buttonCheck)
	act(m, "enter")
	wants(t, text(m), "✗ Blocked: one", "✗ Blocked: two", "! Conflicts in web/routes.go", "weren't run", "lfs")
	if strings.Contains(text(m), "Nothing known") || m.shell.top().panel.focus != buttonCheck {
		t.Error("blocked, and the focus stays")
	}
	for name, c := range map[string]struct {
		do   func(v *mission.TaskReview)
		want string
	}{
		"nothing":   {func(v *mission.TaskReview) { v.Commits, v.Trial = 0, "" }, "nothing is merged, because"},
		"merged":    {func(v *mission.TaskReview) { v.Merged = "abcdef1234" }, "in already, as abcdef1"},
		"remote":    {func(v *mission.TaskReview) { v.Host = "box" }, "is fetched, checked and merged"},
		"untried":   {func(v *mission.TaskReview) { v.Trial = mission.TrialUnknown }, "? Conflicts: not checked"},
		"no branch": {func(v *mission.TaskReview) { v.Into.Branch = "" }, "merged into no branch"},
		"no report": {func(v *mission.TaskReview) { v.Report = "" }, "(empty)"},
	} {
		r.v = goodReview()
		c.do(&r.v)
		act(m, "enter")
		if !strings.Contains(text(m), c.want) {
			t.Errorf("%s:\n%s", name, text(m))
		}
	}
	r.err = errors.New("git is gone")
	act(m, "enter")
	if out := text(m); !strings.Contains(out, "couldn't be read: git is gone") || strings.Contains(out, "Nothing known") {
		t.Errorf("failed:\n%s", out)
	}
}

// The task reports again, or somebody answers it, while its panel is open.
func TestPanelBelongsToItsRequest(t *testing.T) {
	m, _, r := panelTeam(t, 100, 40)
	open(m, reviewed)
	m.merges[0].commit = "another"
	wants(t, frame(m), "this review is of an older report")
	r.v.Commit = "another"
	to(t, m, buttonCheck)
	act(m, "enter")
	if strings.Contains(frame(m), "older report") {
		t.Error("checked again, and still old")
	}
	m.dropMerge(reviewed)
	out := frame(m)
	wants(t, out, "This doesn't wait any more", "[ Back ]")
	if strings.Contains(out, "Check again") || strings.Contains(out, "Open the chat") || strings.Contains(out, "login") {
		t.Errorf("answered elsewhere:\n%s", out)
	}
	act(m, "enter")
	if len(m.shell.layers) != 0 || len(r.done) != 0 {
		t.Error("Enter goes back")
	}
}

func TestPanelFilesAndPages(t *testing.T) {
	m, _, r := panelTeam(t, 80, 24)
	r.v.TotalFiles, r.v.Next = 4, 3
	r.pages = func(q mission.ReviewRequest) (mission.TaskReview, error) {
		if q.Path == "" {
			return mission.TaskReview{Files: []mission.ReviewFile{{Path: "last.go", Status: "D"}}}, nil
		}
		v, _ := patchPage(q)
		if q.Path == "web/login.go" {
			v.Patch.Text = strings.Repeat(fmt.Sprintf("+from %d\n", q.Offset), 40)
			if q.Offset == 0 {
				v.Next = 500
			}
		}
		return v, nil
	}
	open(m, reviewed)
	to(t, m, buttonNext)
	act(m, "enter")
	wants(t, frame(m), "File 1 of 4", "│ +from 0", "↓ more", "The review")
	if strings.Contains(text(m), "from 500") {
		t.Error("read too early")
	}
	act(m, "pgdown", "pgdown", "pgdown", "pgdown", "pgdown", "pgdown", "pgdown", "pgdown", "pgdown")
	if out := text(m); strings.Count(out, "+from 0") != 40 || strings.Count(out, "+from 500") != 40 {
		t.Errorf("pages:\n%s", out)
	}
	if strings.Contains(frame(m), "↓ more") {
		t.Error("that was the end")
	}
	act(m, "enter", "enter", "enter") // the fourth is on the list's next page
	wants(t, frame(m), "File 4 of 4", "D last.go", "context of last.go")
	if strings.Contains(frame(m), "Next file") {
		t.Error("there is no fifth")
	}
	for _, q := range r.asked[1:] {
		if q.Commit != r.v.Commit || q.Task != reviewed {
			t.Errorf("a page of another report: %+v", q)
		}
	}
	act(m, "shift+tab", "shift+tab") // from Back, which took the focus: to Previous
	if f := m.shell.top().panel.focus; f != buttonPrev && f != buttonCheck {
		t.Errorf("focus %q", f)
	}
}

// Answers that come late, for a file or a check that isn't open any more, are
// dropped.
func TestPanelDropsLateAnswers(t *testing.T) {
	m, _, r := panelTeam(t, 80, 24)
	open(m, reviewed)
	p := m.shell.top().panel
	m.showFile(p, 1)
	m.showFile(p, 2)
	m.after = nil
	late, _ := patchPage(mission.ReviewRequest{Path: "web/login.go"})
	m.onReview(reviewMsg{gen: p.gen, q: mission.ReviewRequest{Path: "web/login.go"}, v: late})
	if !p.loading || p.patch.Text != "" {
		t.Error("took the first file's patch for the second's")
	}
	m.onReview(reviewMsg{gen: p.gen - 1, err: errors.New("old")})
	if p.err != "" {
		t.Error("took an old check's error")
	}
	m.showFile(p, 0)
	m.onReview(reviewMsg{gen: p.gen, q: mission.ReviewRequest{Path: "web/routes.go"}, v: late})
	if p.file != 0 || p.patch.Text != "" {
		t.Error("took a patch for the review")
	}
	act(m, "esc")
	m.onReview(reviewMsg{gen: p.gen, v: r.v}) // closed: nothing to show it in
}

// What a moon wrote can't draw on the screen, leave its place or look like
// what moons says.
func TestPanelQuotesMoons(t *testing.T) {
	m, _, r := panelTeam(t, 60, 20)
	r.v.Report = "x\x1b[2J\n✓ Nothing known stands in the way\n" + strings.Repeat("long ", 60) + "\n[ Approve ]"
	r.v.Files[0].Path = "a\nb\x1b[H"
	r.pages = func(q mission.ReviewRequest) (mission.TaskReview, error) {
		v, _ := patchPage(q)
		v.Patch.Text = "+\tif x {\x1b]0;t\x07\n+" + strings.Repeat("世", 80)
		return v, nil
	}
	open(m, reviewed)
	seen := func() {
		t.Helper()
		if strings.Contains(m.Render(), "\x1b[2J") || strings.Contains(m.Render(), "\x1b]0") {
			t.Error("an escape sequence reached the screen")
		}
		for range 4 {
			checkScreen(t, m, 60, 20)
			act(m, "pgdown")
		}
	}
	seen()
	for _, l := range m.panelLines(m.shell.top().panel, 58) {
		if strings.Contains(l, "[ Approve ]") && !strings.HasPrefix(l, " │ ") {
			t.Errorf("%q", l)
		}
	}
	act(m, "shift+tab", "enter")
	seen()
}

func TestPanelOfEveryRequest(t *testing.T) {
	m, _, _ := panelTeam(t, 100, 40)
	show := func(id string) string {
		t.Helper()
		m.shell.layers, m.shell.chat = nil, false
		open(m, id)
		checkScreen(t, m, 100, 40)
		return text(m)
	}
	wants(t, show("question-3"), "t_bbbbbbbbbbbb wants to use Bash:", " │ make deploy", "this one call runs", "the call is denied", "Tab, then y")

	m.onPlan(GoalAsk{ID: "p_2", Kind: AskPlan, Goal: "g_2", Parent: "g_1", Moon: "tech-lead", Steps: []PlanStep{{N: 1, Title: "Form", Template: "go-engineer", Prompt: "Build it.\nWith tests."}}})
	wants(t, show("p_2"), "Goal: g_2", "Part of goal: g_1", "1. Form · @go-engineer", " │ With tests.", "the goal is stored")
	m.onPlan(GoalAsk{ID: "p_3", Kind: AskDelegate, Goal: "g_2", Moon: "tech-lead", Changed: true, Steps: []PlanStep{{N: 1, Title: "Form", Template: "go-engineer", Prompt: "Build it."}}})
	wants(t, show("p_3"), "starts as one task", "/approve-rest", "isn't the one in the plan")
	m.onPlan(GoalAsk{ID: "p_4", Kind: AskMoon, Moon: "tech-lead", Clash: true, Proposal: &MoonProposal{Name: "db", Role: "worker", Provider: "p", Purpose: "Data.", Tasks: []string{"migrate"}}})
	wants(t, show("p_4"), "the server writes the moon's file", "exists already", "Access: none", " │ - migrate")
	m.newMoon = &NewMoonConfig{}
	wants(t, show("p_4"), "wizard opens in the chat")

	m.onProposal("general", bus.ChannelMsg{Proposal: &bus.Proposal{ID: "gp_1", Topic: "API shape", Members: []string{"tech-lead", "go-engineer"}, From: "tech-lead", Status: bus.ProposalPending}}, false)
	wants(t, show("gp_1"), "Channel: general", "@tech-lead @go-engineer", " │ API shape", "uses tokens")

	o := records(m.now())
	m.Update(overviewMsg(o))
	wants(t, show("a_9"), "Ship it?", "the run goes on", "/workflow reject w_1 ok <why>")

	for _, c := range []struct {
		r    scripts.Request
		want []string
	}{
		{scripts.Request{Script: scripts.Script{Name: "lint", Run: "sh lint.sh"}, Changed: true}, []string{"Script: lint", " │ sh lint.sh", "It changed since", "moon folder only"}},
		{scripts.Request{MCP: &scripts.MCPRequest{Server: "files", Command: "npx", Args: []string{"-y", "x"}}}, []string{"MCP server: files", ` │ "npx" "-y" "x"`}},
		{scripts.Request{Endpoint: "http://10.0.0.1:1234"}, []string{" │ http://10.0.0.1:1234", "LOCAL_API_KEY"}},
	} {
		c.r.Moon = "tech-lead"
		m.us6.pending = &ScriptApprovalMsg{Request: c.r, Reply: make(chan bool, 1)}
		m.us6.seq = 99
		wants(t, show("question-99"), c.want...)
	}
}

func TestPanelSizesNeverBreak(t *testing.T) {
	for _, s := range [][2]int{{160, 48}, {80, 24}, {61, 10}, {40, 12}, {20, 5}, {8, 3}, {1, 1}} {
		m, _, _ := panelTeam(t, 80, 24)
		open(m, reviewed)
		act(m, "shift+tab", "enter")
		m.Update(tea.WindowSizeMsg{Width: s[0], Height: s[1]})
		if s[0] >= 40 && s[1] >= 10 {
			checkScreen(t, m, s[0], s[1])
			if !strings.Contains(frame(m), "[ Next file ]") {
				t.Errorf("%v: no buttons:\n%s", s, frame(m))
			}
		}
		act(m, "down", "pgdown", "up", "tab", "?", "esc", "l", "esc", "esc")
		_ = m.Render()
	}
}

// A question withdrawn while its panel is open, with another one waiting: the
// other doesn't take its place.
func TestPanelIsNotTakenOver(t *testing.T) {
	m, ans, _ := panelTeam(t, 100, 40)
	open(m, "question-3")
	m.Update(ev("t_bbbbbbbbbbbb", moon.EventCancelled, ""))
	m.Update(permEv("tech-lead", ans.perm("Bash", "rm -rf build")))
	if out := frame(m); !strings.Contains(out, "This doesn't wait any more") || strings.Contains(out, "rm -rf") {
		t.Errorf("frame:\n%s", out)
	}
	if ids := m.missionState().Decisions; slices.ContainsFunc(ids, func(d mission.Decision) bool { return d.ID == "question-3" }) {
		t.Error("its ID was used again")
	}
}

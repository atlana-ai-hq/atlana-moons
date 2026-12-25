package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

type evidenceReader struct {
	*fakeDelegator
	page  mission.EvidencePage
	texts map[string]mission.RunText // by run, log and offset
	asked []mission.EvidenceRequest
	err   error
}

func (e *evidenceReader) Evidence(_ context.Context, q mission.EvidenceRequest) (mission.EvidencePage, error) {
	e.asked = append(e.asked, q)
	if e.err != nil {
		return mission.EvidencePage{}, e.err
	}
	if q.Run == "" {
		return e.page, nil
	}
	x, ok := e.texts[fmt.Sprintf("%s|%t|%d", q.Run, q.Log, q.Offset)]
	if !ok {
		return mission.EvidencePage{}, errors.New("no such page")
	}
	return mission.EvidencePage{Text: &x}, nil
}

func evidenceTeam(t *testing.T, w, h int) (*Model, *evidenceReader) {
	t.Helper()
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	m, _, d := team(t, w, h, WithUsage(func(usage.By) ([]usage.Row, error) {
		return []usage.Row{{Name: "go-engineer", In: 1200, Out: 300, CostKnown: true, CostUSD: 0.0125}, {Name: "tech-lead", In: 90, Out: 10}}, nil
	}))
	e := &evidenceReader{fakeDelegator: d, page: mission.EvidencePage{TotalRuns: 60, Watcher: true, MoreAlerts: true,
		Runs: []mission.SavedRun{
			{ID: "op_000000000001", At: clock10, Operation: "go.test", Status: "failed", Task: reviewed, Commit: headA, Dirty: true, Log: true},
			{ID: "op_000000000002", At: clock10.Add(-time.Hour), Operation: "git.summary", Status: "success", Commit: headB},
			{ID: "op_000000000003", At: clock10.Add(-2 * time.Hour), Unreadable: "the saved run was changed"}},
		Alerts: []mission.Alert{{ID: "a_1", At: clock10, Rule: "secret_leak", Severity: "high", Moon: "go-engineer", Summary: "a key\x1b[2J in a.txt", Action: "paused go-engineer"}}},
		texts: map[string]mission.RunText{
			"op_000000000001|false|0": {Text: "{\n  \"status\": \"failed\"\n}", Bytes: 24, Complete: true},
			"op_000000000001|true|0":  {Text: "--- FAIL: TestOne\x1b[2J\n", Bytes: 30, Next: 22},
			"op_000000000001|true|22": {Text: "FAIL", Bytes: 30},
			"op_000000000002|false|0": {Bytes: 0, Complete: true},
		}}
	m.tasks = e
	return m, e
}

func TestEvidenceFrames(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		t.Cleanup(func() { i18n.Set(i18n.English) })
		for _, s := range shellSizes {
			name := fmt.Sprintf("%s-%dx%d", lang, s[0], s[1])
			m, _ := evidenceTeam(t, s[0], s[1])
			check := func(part string) {
				t.Run(name+part, func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			}
			hit(m, "e")
			check("-list")
			hit(m, "enter")
			check("-run")
			hit(m, "esc", "tab", "tab", "enter")
			check("-access")
		}
	}
}

func TestEvidenceRunText(t *testing.T) {
	m, e := evidenceTeam(t, 80, 24)
	hit(m, "e", "enter")
	if out := frame(m); !strings.Contains(out, `"status": "failed"`) || !strings.Contains(out, "aaaaaaa and uncommitted changes") || !strings.Contains(out, "This is what was true then") {
		t.Fatalf("result:\n%s", out)
	}
	hit(m, "tab", "end")
	if q := e.asked[len(e.asked)-1]; q != (mission.EvidenceRequest{Run: "op_000000000001", Log: true, Offset: 22}) {
		t.Fatalf("%+v", q)
	}
	if out := frame(m); !strings.Contains(out, "--- FAIL: TestOne") || !strings.Contains(out, "│ FAIL ") || strings.Contains(out, `"status"`) || !strings.Contains(out, "already missing") {
		t.Errorf("raw output:\n%s", out)
	}
	hit(m, "tab")
	if !strings.Contains(frame(m), `"status": "failed"`) {
		t.Error("Tab goes back to the result")
	}
	hit(m, "esc", "down", "enter")
	n := len(e.asked)
	hit(m, "tab")
	if out := frame(m); len(e.asked) != n || !strings.Contains(out, "(no output)") {
		t.Errorf("a run without raw output has one text:\n%s", out)
	}
	hit(m, "esc", "down", "enter")
	if out := frame(m); len(e.asked) != n || !strings.Contains(out, "the saved run was changed") {
		t.Errorf("an unreadable run isn't asked for:\n%s", out)
	}
	hit(m, "esc")
	if v := m.shell.top().ev; v == nil || v.sel != evRun+"op_000000000003" {
		t.Error("Esc goes back to the same row")
	}
}

func TestEvidenceParts(t *testing.T) {
	m, e := evidenceTeam(t, 80, 24)
	hit(m, "e")
	v := m.shell.top().ev
	for _, want := range []string{evAlert + "a_1", evAccess + "tech-lead", evTokens + "go-engineer", evRun + "op_000000000001"} {
		hit(m, "tab")
		if v.sel != want {
			t.Fatalf("Tab: %q, want %q", v.sel, want)
		}
	}
	hit(m, "shift+tab", "enter")
	if v.sel != evTokens+"go-engineer" || m.shell.top().ev != v {
		t.Errorf("%q", v.sel)
	}
	if out := frame(m); !strings.Contains(out, "go-engineer: 1500 tokens (1200 in / 300 out) · $0.0125") || !strings.Contains(out, "tech-lead: 100 tokens (90 in / 10 out) · cost unknown") {
		t.Errorf("tokens:\n%s", out)
	}
	hit(m, "shift+tab", "shift+tab", "enter")
	if out := frame(m); !strings.Contains(out, "What moons did: paused go-engineer") || !strings.Contains(out, "a key in a.txt") {
		t.Errorf("alert:\n%s", out)
	}

	// What can't be read says so and hides nothing else.
	hit(m, "esc")
	e.page.RunsErr, e.page.Runs, e.page.Watcher, e.page.Alerts = "disk\x1b[2J on fire", nil, false, nil
	m.usageReport = func(usage.By) ([]usage.Row, error) { return nil, errors.New("no log") }
	hit(m, "r", "home")
	m.Update(activityPress("home"))
	if out := frame(m); !strings.Contains(out, "disk on fire") || !strings.Contains(out, "no watcher") || !strings.Contains(out, "tech-lead · access") || !strings.Contains(out, "no log") {
		t.Errorf("missing:\n%s", out)
	}
	e.err = errors.New("no connection")
	hit(m, "r")
	if out := frame(m); !strings.Contains(out, "no connection") || !strings.Contains(out, "tech-lead · access") {
		t.Errorf("error:\n%s", out)
	}
	gen := v.gen
	hit(m, "e")
	m.Update(evidenceMsg{gen: gen})
	if m.shell.top() != nil {
		t.Error("an answer after closing does nothing")
	}
}

func TestAccessSaysWhoEnforces(t *testing.T) {
	m, _ := evidenceTeam(t, 160, 48)
	text := func(s moonspec.Moon) string {
		p := &panelText{w: 400}
		m.accessText(p, s)
		return strings.Join(p.out, "\n")
	}
	for _, c := range []struct {
		spec      moonspec.Moon
		row, full string
	}{
		{moonspec.Moon{Provider: "claude", Auth: "subscription", Access: "ask"}, "can ask you", "can ask you"},
		{moonspec.Moon{Provider: "claude", Auth: "subscription", Access: "write"}, "can ask you", "A command still asks you"},
		{moonspec.Moon{Provider: "claude", Auth: "subscription"}, "its built-in tools are off", "provider's CLI are off"},
		{moonspec.Moon{Provider: "openai", Auth: "subscription", Access: "write"}, "sandbox only, can't ask", "Only the sandbox"},
		{moonspec.Moon{Provider: "claude", Auth: "api_key"}, "no built-in tools", "no built-in file or shell tools"},
		{moonspec.Moon{Provider: "gemini", Auth: "subscription"}, "no built-in tools", "no built-in file or shell tools"},
	} {
		if got, full := enforcement(c.spec), text(c.spec); got != c.row || !strings.Contains(full, c.full) || !strings.Contains(full, "moons doesn't know the tools") {
			t.Errorf("%+v: %q\n%s", c.spec, got, full)
		}
	}
	m.autoApprove = true
	if !strings.Contains(text(moonspec.Moon{Provider: "claude", Auth: "subscription", Access: "ask"}), "answered yes without you") {
		t.Error("auto-approve changes what asking means")
	}
	hit(m, "e")
	if !strings.Contains(frame(m), "answered yes without you") {
		t.Error("the list says it too")
	}
}

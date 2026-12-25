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
)

type reporter struct {
	*fakeDelegator
	pages []mission.ReportPage // the answers, in turn; the last one stays
	asked []mission.ReportRequest
	err   error
}

func (r *reporter) TaskReport(_ context.Context, q mission.ReportRequest) (mission.ReportPage, error) {
	r.asked = append(r.asked, q)
	if r.err != nil {
		return mission.ReportPage{}, r.err
	}
	p := r.pages[0]
	if len(r.pages) > 1 {
		r.pages = r.pages[1:]
	}
	return p, nil
}

func reportPageOf(text string) mission.ReportPage {
	return mission.ReportPage{Task: reviewed, Moon: "go-engineer", Status: "reported", Version: "v1", Text: text, Bytes: len(text), At: clock10}
}

// readReport opens the report of the task that waits, from its details.
func readReport(t *testing.T, w, h int, pages ...mission.ReportPage) (*Model, *reporter) {
	t.Helper()
	local := time.Local
	time.Local = time.UTC
	t.Cleanup(func() { time.Local = local })
	m, _, d := team(t, w, h)
	r := &reporter{fakeDelegator: d, pages: pages}
	m.tasks = r
	m.shell.sideKey = keyAgent + reviewed
	hit(m, "enter", "tab", "enter")
	return m, r
}

func TestReportFrames(t *testing.T) {
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		t.Cleanup(func() { i18n.Set(i18n.English) })
		for _, s := range shellSizes {
			name := fmt.Sprintf("%s-%dx%d", lang, s[0], s[1])
			p := reportPageOf("Added the login page.\n\n- web/login.go\n- web/routes.go\n\nTests pass.")
			p.Partial, p.Redacted, p.Status, p.At = true, true, "working", time.Time{}
			m, _ := readReport(t, s[0], s[1], p)
			t.Run(name, func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
			hit(m, "esc")
			t.Run(name+"-details", func(t *testing.T) { checkScreen(t, m, s[0], s[1]); golden.RequireEqual(t, frame(m)) })
		}
	}
}

func TestReportReadsOn(t *testing.T) {
	first, second := reportPageOf(strings.Repeat("a line\n", 30)), reportPageOf("the end\x1b[2J")
	first.Next, second.Offset = 210, 210
	m, r := readReport(t, 80, 24, first, second)
	if out := frame(m); !strings.Contains(out, "t_aaaaaaaaaaaa · go-engineer · 2026-12-23 10:00:00") || len(r.asked) != 1 {
		t.Fatalf("asked %v:\n%s", r.asked, out)
	}
	hit(m, "pgdown", "pgdown", "pgdown")
	if len(r.asked) != 2 || r.asked[1] != (mission.ReportRequest{Task: reviewed, Offset: 210, Version: "v1"}) {
		t.Fatalf("asked %+v", r.asked)
	}
	hit(m, "end", "pgdown", "down")
	if out := frame(m); !strings.Contains(out, "│ the end ") || len(r.asked) != 2 {
		t.Errorf("asked %d times:\n%s", len(r.asked), out)
	}
	hit(m, "home", "up")
	if m.shell.top().rep.top != 0 {
		t.Error("Home goes to the start")
	}
	hit(m, "esc")
	if l := m.shell.top(); l == nil || l.focus != buttonReport {
		t.Errorf("Esc goes back to the details: %+v", l)
	}
}

func TestReportEndReadsEveryPage(t *testing.T) {
	var pages []mission.ReportPage
	for i := range 4 {
		p := reportPageOf(strings.Repeat(fmt.Sprintf("page %d\n", i), 40))
		p.Next = i + 1
		pages = append(pages, p)
	}
	pages[3].Next, pages[3].Text = 0, "last line"
	m, r := readReport(t, 80, 24, pages...)
	hit(m, "end")
	if len(r.asked) != 4 || !strings.Contains(frame(m), "last line") {
		t.Errorf("asked %d times:\n%s", len(r.asked), frame(m))
	}
}

func TestReportThatChangesAndFails(t *testing.T) {
	first, other := reportPageOf(strings.Repeat("old\n", 30)), reportPageOf("a new report")
	first.Next, other.Version = 120, "v2"
	m, r := readReport(t, 80, 24, first, other)
	r.err = errors.New("no\x1b[2J connection")
	hit(m, "end")
	if out := frame(m); !strings.Contains(out, "no connection") || !strings.Contains(out, "│ old") {
		t.Fatalf("a failed page keeps the others:\n%s", out)
	}
	r.err = nil
	hit(m, "end")
	if out := frame(m); !strings.Contains(out, "The task reported again") || !strings.Contains(out, "a new report") || strings.Contains(out, "│ old") {
		t.Errorf("two reports mixed:\n%s", out)
	}
	gen := m.shell.top().rep.gen
	hit(m, "esc", "esc")
	m.Update(reportMsg{gen: gen, page: first})
	if m.shell.top() != nil {
		t.Error("an answer after closing does nothing")
	}
}

func TestReportSaysWhatIsMissing(t *testing.T) {
	none := mission.ReportPage{Task: reviewed, Moon: "go-engineer", Status: "working"}
	m, _ := readReport(t, 120, 40, none)
	if out := frame(m); !strings.Contains(out, "The task hasn't reported yet.") {
		t.Errorf("none:\n%s", out)
	}
	far := reportPageOf("short")
	far.Partial, far.Host = true, "build-box"
	m, _ = readReport(t, 120, 40, far)
	if out := frame(m); !strings.Contains(out, "The task ran on build-box and only the shortened report is here") {
		t.Errorf("remote:\n%s", out)
	}
	// A moon that isn't a task has no report.
	m.shell.layers, m.shell.sideKey = nil, keyAgent+"tech-lead"
	hit(m, "enter")
	if strings.Contains(frame(m), "Full report") {
		t.Error("a moon has no task report")
	}
}

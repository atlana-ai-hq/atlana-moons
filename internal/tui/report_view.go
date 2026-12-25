package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// A task's last report, in full (docs/adr/0012-engineering-views.md). The
// chats and the decision panel show the one of 8 KiB that moons keeps.

type reportView struct {
	task    string
	gen     int
	loading bool
	have    bool
	toEnd   bool // End was pressed: read on until the last page
	changed bool // the task reported again while this was open
	page    mission.ReportPage
	text    string // the pages read so far, as one
	err     string
	top     int
	lines   []string // drawn for lineW
	lineW   int
}

type reportMsg struct {
	gen  int
	page mission.ReportPage
	err  error
}

func (m *Model) openReport(task string) {
	v := &reportView{task: task}
	m.shell.layers = append(m.shell.layers, layer{kind: layerReport, key: task, rep: v})
	m.askReport(v)
}

// askReport asks for the page after those there are.
func (m *Model) askReport(v *reportView) {
	r, ok := m.tasks.(Reporter)
	if !ok {
		return
	}
	m.shell.gen++
	v.gen, v.loading, v.err, v.lines = m.shell.gen, true, "", nil
	ctx, gen, q := m.ctx, v.gen, mission.ReportRequest{Task: v.task, Offset: v.page.Next, Version: v.page.Version}
	m.after = append(m.after, func() tea.Msg {
		p, err := r.TaskReport(ctx, q)
		return reportMsg{gen: gen, page: p, err: err}
	})
}

// onReport takes an answer, unless its view closed or asked again since.
func (m *Model) onReport(msg reportMsg) {
	var v *reportView
	for _, l := range m.shell.layers {
		if l.rep != nil && l.rep.gen == msg.gen {
			v = l.rep
		}
	}
	if v == nil || !v.loading {
		return
	}
	v.loading, v.lines = false, nil
	if msg.err != nil {
		v.err, v.toEnd = msg.err.Error(), false
		return
	}
	if v.have && msg.page.Version != v.page.Version {
		v.text, v.top, v.toEnd, v.changed = "", 0, false, true
	}
	v.have, v.page = true, msg.page
	v.text += msg.page.Text
	if v.toEnd && v.page.Next > 0 {
		m.askReport(v)
		return
	}
	if v.toEnd {
		v.toEnd, v.top = false, m.reportEnd(v)
	}
}

// reportEnd is the last scroll position.
func (m *Model) reportEnd(v *reportView) int {
	w, h := m.bodySize()
	return max(len(m.reportLines(v, w-2))-(h-2), 0)
}

func (m *Model) reportKey(v *reportView, k string) {
	_, h := m.bodySize()
	step := map[string]int{"up": -1, "down": 1, "pgup": -max(h-3, 1), "pgdown": max(h-3, 1)}[k]
	end := m.reportEnd(v)
	more := v.have && v.page.Next > 0 || v.err != ""
	switch k {
	case "esc":
		m.closeTop()
		return
	case "home":
		v.top, v.toEnd = 0, false
		return
	case "end":
		v.top = end
		if more || v.loading {
			v.toEnd = true
		}
	case "up", "pgup":
		v.toEnd = false
	case "down", "pgdown":
	default:
		return
	}
	if more && !v.loading && (k == "end" || step > 0 && v.top+step > end) {
		m.askReport(v)
	}
	v.top = max(min(v.top+step, end), 0)
}

func (m *Model) reportPane(v *reportView, w, h int, focused bool) []string {
	lines, _ := window(m.reportLines(v, w-2), v.top, h-2)
	return pane(i18n.T("Full report"), lines, w, h, focused)
}

// reportLines is all that was read, wrapped to w cells.
func (m *Model) reportLines(v *reportView, w int) []string {
	if v.lines != nil && v.lineW == w {
		return v.lines
	}
	p := v.page
	note := func(t tone, text string) []string { return prose(t, text, w) }
	var out []string
	if v.have {
		head := " " + nameText(p.Task) + " · " + nameText(p.Moon)
		if !p.At.IsZero() {
			head += " · " + p.At.Local().Format("2006-01-02 15:04:05")
		}
		if p.Bytes > 0 {
			head += " · " + i18n.Sprintf("%d bytes", p.Bytes)
		}
		out = append(out, head)
		if v.changed {
			out = append(out, note(toneDecision, i18n.T("The task reported again. This is the new report, from its start."))...)
		}
		switch {
		case p.Version == "":
			out = append(out, note(toneIdle, i18n.T("The task hasn't reported yet."))...)
		case p.Status == "working":
			out = append(out, note(toneActive, i18n.T("The task is working again. This is its last report."))...)
		}
		switch {
		case p.Partial && p.Host != "":
			out = append(out, note(toneUnknown, i18n.Sprintf("The task ran on %s and only the shortened report is here: its middle may be missing. Ask in the task's chat for the rest.", nameText(p.Host)))...)
		case p.Partial:
			out = append(out, note(toneUnknown, i18n.T("The task's log doesn't have this report, so this is the shortened one moons keeps: its middle may be missing. Ask in the task's chat for the rest."))...)
		}
		if p.Redacted {
			out = append(out, note(toneDecision, i18n.T("A secret was hidden."))...)
		}
		out = append(out, "")
	}
	if v.text != "" {
		out = append(out, quoted(v.text, w)...)
	}
	switch {
	case v.err != "":
		out = append(out, note(toneCritical, nameText(v.err))...)
	case v.loading:
		out = append(out, note(toneIdle, i18n.T("Loading…"))...)
	case p.Next > 0:
		out = append(out, note(toneIdle, i18n.T("↓ more"))...)
	}
	v.lines, v.lineW = out, w
	return out
}

// prose is moons' own text with a mark, wrapped to w cells.
func prose(t tone, text string, w int) []string {
	var out []string
	for part := range strings.SplitSeq(ansi.Wrap(t.mark()+" "+text, max(w-2, 1), ""), "\n") {
		out = append(out, " "+toned(t, part))
	}
	return out
}

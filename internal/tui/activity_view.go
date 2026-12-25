package tui

import (
	"cmp"
	"context"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// The activity of everyone or of one agent (docs/adr/0012-engineering-views.md).
// It only reads: nothing here answers, cancels or sends.

// ActivityPoll is how often an open Activity view asks for what changed.
const ActivityPoll = time.Second

// Activity reads what the running moons did.
type Activity interface {
	Activity(ctx context.Context, q mission.ActivityRequest) (mission.ActivityPage, error)
}

// activityFollower is an Activity that this app fills. An attached one is
// filled by its server.
type activityFollower interface {
	Follow(e moon.Event)
	Drop(agent string)
}

// WithActivity turns the Activity view on.
func WithActivity(a Activity) Option { return func(m *Model) { m.activity = a } }

// activityView is the open list.
type activityView struct {
	agent string // "" is everyone
	gen   int    // of the last request; an answer to an older one is dropped
	have  bool
	page  mission.ActivityPage // the last one, without its rows
	rows  []mission.ActivityRow
	err   string
	// sel is the selected row. While follow is set it is the newest one.
	sel    int64
	follow bool
	top    int
}

// outputView is the text of one row, over the list.
type outputView struct {
	row   mission.ActivityRow
	gen   int
	text  *mission.ActivityText
	err   string
	top   int
	lines []string // drawn for lineW
	lineW int
}

// activityMsg answers one request.
type activityMsg struct {
	gen  int
	page mission.ActivityPage
	err  error
}

// toggleActivity is the l key: everyone's activity, or back.
func (m *Model) toggleActivity() {
	s := &m.shell
	on := slices.ContainsFunc(s.layers, func(l layer) bool { return l.kind == layerActivity && l.act.agent == "" })
	s.layers = slices.DeleteFunc(s.layers, func(l layer) bool { return l.act != nil })
	if !on {
		m.openActivity("")
	}
}

func (m *Model) openActivity(agent string) {
	v := &activityView{agent: agent, follow: true}
	m.shell.layers = slices.DeleteFunc(m.shell.layers, func(l layer) bool { return l.act != nil })
	m.shell.layers = append(m.shell.layers, layer{kind: layerActivity, key: agent, act: v})
	m.askActivity(v, 0)
}

// pollTick waits for the next reading; tests put in one that never comes.
var pollTick = tea.Tick

// askActivity asks for what changed since the last answer.
func (m *Model) askActivity(v *activityView, wait time.Duration) {
	if m.activity == nil {
		return
	}
	v.gen = m.readActivity(mission.ActivityRequest{Agent: v.agent, Epoch: v.page.Epoch, After: v.page.Rev}, wait)
}

// readActivity sends a request and returns its number.
func (m *Model) readActivity(q mission.ActivityRequest, wait time.Duration) int {
	m.shell.gen++
	a, ctx, gen := m.activity, m.ctx, m.shell.gen
	read := func() tea.Msg {
		p, err := a.Activity(ctx, q)
		return activityMsg{gen: gen, page: p, err: err}
	}
	if wait > 0 {
		m.after = append(m.after, pollTick(wait, func(time.Time) tea.Msg { return read() }))
	} else {
		m.after = append(m.after, read)
	}
	return gen
}

func (m *Model) onActivity(msg activityMsg) {
	for _, l := range m.shell.layers {
		switch {
		case l.out != nil && l.out.gen == msg.gen:
			o := l.out
			o.err, o.lines = "", nil
			if msg.err != nil {
				o.err = msg.err.Error()
				return
			}
			if o.text = msg.page.Text; len(msg.page.Rows) == 1 {
				o.row = msg.page.Rows[0]
			}
			return
		case l.kind == layerActivity && l.act.gen == msg.gen:
			m.showActivity(l.act, msg)
			l.act.gen = 0
			if m.inMission() { // a view nobody sees asks for nothing
				m.askActivity(l.act, ActivityPoll)
			}
			return
		}
	}
}

// resumeActivity asks again for a view that was left open under the chats.
func (m *Model) resumeActivity() {
	for _, l := range m.shell.layers {
		if m.inMission() && l.kind == layerActivity && l.act.gen == 0 {
			m.askActivity(l.act, 0)
		}
	}
}

func (m *Model) showActivity(v *activityView, msg activityMsg) {
	if msg.err != nil {
		v.err = msg.err.Error()
		return
	}
	v.rows = mission.MergeActivity(v.rows, v.page.Epoch, msg.page)
	changed := msg.page.Rows
	msg.page.Rows = nil
	v.err, v.have, v.page = "", true, msg.page
	if i := v.index(); i >= 0 {
		v.sel = v.rows[i].Seq
	}
	if l := m.shell.top(); l != nil && l.out != nil && slices.ContainsFunc(changed, func(r mission.ActivityRow) bool { return r.Seq == l.out.row.Seq && r.Rev != l.out.row.Rev }) {
		l.out.gen = m.readActivity(mission.ActivityRequest{Agent: v.agent, Row: l.out.row.Seq}, 0)
	}
}

// index is the place of the selected row: the newest while following, else
// the selected one or, when it is no longer kept, the one after it.
func (v *activityView) index() int {
	if len(v.rows) == 0 {
		return -1
	}
	i := slices.IndexFunc(v.rows, func(r mission.ActivityRow) bool { return r.Seq >= v.sel })
	if v.follow || i < 0 {
		return len(v.rows) - 1
	}
	return i
}

// activityKey is a key in the list or in a row's text.
func (m *Model) activityKey(v *activityView, k string) {
	if k == "esc" {
		m.closeTop()
		return
	}
	if o := m.shell.top().out; o != nil {
		w, h := m.bodySize()
		n := len(m.outputLines(o, w-2))
		o.top += map[string]int{"up": -1, "down": 1, "pgup": -(h - 3), "pgdown": h - 3, "home": -n, "end": n}[k]
		o.top = max(min(o.top, n-(h-2)), 0)
		return
	}
	i := v.index()
	if i < 0 {
		return
	}
	switch k {
	case "up":
		i--
	case "down":
		i++
	case "pgup":
		i -= 10
	case "pgdown":
		i += 10
	case "home":
		i = 0
	case "end":
		i = len(v.rows) - 1
	case "enter":
		o := &outputView{row: v.rows[i]}
		o.gen = m.readActivity(mission.ActivityRequest{Agent: v.agent, Row: o.row.Seq}, 0)
		m.shell.layers = append(m.shell.layers, layer{kind: layerOutput, act: v, out: o})
		v.sel, v.follow = o.row.Seq, false // stay on it when coming back
		return
	default:
		return
	}
	i = max(min(i, len(v.rows)-1), 0)
	v.sel, v.follow = v.rows[i].Seq, i == len(v.rows)-1
}

func (m *Model) activityPane(v *activityView, w, h int, focused bool) []string {
	title := i18n.T("Activity")
	if v.agent != "" {
		title += " · " + nameText(v.agent)
	}
	note := m.activityNotes(v)
	room := max(h-2-len(note), 0)
	sel := v.index()
	v.top = reveal(v.top, max(sel, 0), room)
	rows := make([]string, 0, room)
	first := max(min(v.top, len(v.rows)-room), 0)
	for i := first; i < min(first+room, len(v.rows)); i++ { // only what shows is drawn
		rows = append(rows, listRow(m.activityLine(v.rows[i], v.agent == ""), i == sel, focused, w-2))
	}
	v.top = first
	return pane(title, append(note, rows...), w, h, focused)
}

// activityNotes says what the list can't show.
func (m *Model) activityNotes(v *activityView) []string {
	idle := func(s string) string { return " " + toned(toneIdle, s) }
	if m.activity == nil {
		return []string{idle(i18n.T("Activity isn't available in this session."))}
	}
	var out []string
	if v.err != "" {
		out = append(out, " "+toned(toneCritical, toneCritical.mark()+" "+nameText(v.err)))
	}
	if !v.have {
		return append(out, idle(i18n.T("Loading…")))
	}
	out = append(out, idle(i18n.Sprintf("Kept in memory since %s; gone when moons stops.", v.page.Since.Local().Format("2006-01-02 15:04"))))
	if v.page.Older > 0 {
		out = append(out, idle(i18n.Sprintf("Older rows not shown: %d.", v.page.Older)))
	}
	var silent []string
	for _, mo := range m.moons {
		spec := mo.Spec()
		mode := cmp.Or(provider.Mode(spec.Auth), provider.ModeSubscription)
		if v.agent != "" && v.agent != mo.Name() || provider.ReportsTools(spec.Provider, mode) {
			continue
		}
		name := nameText(spec.Provider)
		if mode != provider.ModeSubscription { // the same provider may report them with its CLI
			name += " (" + nameText(string(mode)) + ")"
		}
		if !slices.Contains(silent, name) {
			silent = append(silent, name)
		}
	}
	if len(silent) > 0 {
		slices.Sort(silent)
		out = append(out, idle(i18n.Sprintf("Tool calls aren't reported by: %s", strings.Join(silent, ", "))))
	}
	if len(v.rows) == 0 {
		out = append(out, "", idle(i18n.T("Nothing happened yet.")))
	}
	return out
}

func activityState(r mission.ActivityRow) (tone, string) {
	switch r.Kind {
	case mission.ActQuestion:
		return toneIdle, i18n.T("asked")
	case mission.ActWarning:
		return toneUnknown, i18n.T("warning")
	}
	switch r.State {
	case mission.ActRunning:
		return toneActive, i18n.T("running")
	case mission.ActDone:
		return toneDone, i18n.T("done")
	case mission.ActFailed:
		return toneCritical, i18n.T("failed")
	case mission.ActCancelled:
		return toneIdle, i18n.T("cancelled")
	case mission.ActNoResult:
		return toneUnknown, i18n.T("no result")
	}
	return toneUnknown, i18n.T("unknown")
}

func (m *Model) tookText(r mission.ActivityRow) string {
	if d, ok := r.Took(); ok {
		return spanText(d)
	}
	if r.State == mission.ActRunning {
		return i18n.Sprintf("for %s", spanText(max(m.now().Sub(r.At), 0)))
	}
	return ""
}

func activityWhat(r mission.ActivityRow) string {
	switch r.Kind {
	case mission.ActTurn:
		return i18n.T("turn")
	case mission.ActWarning:
		return ""
	}
	return nameText(toolLabel(r.Tool))
}

// activityLine is one row. What it took comes before the summary, which can
// be cut.
func (m *Model) activityLine(r mission.ActivityRow, who bool) string {
	t, state := activityState(r)
	text := toned(toneIdle, r.At.Local().Format("15:04:05")) + " "
	if who {
		text += nameText(r.Agent) + " "
	}
	text += toned(t, t.mark()+" "+state)
	for _, part := range []string{activityWhat(r), m.tookText(r), nameText(r.Summary)} {
		if part != "" {
			text += " · " + part
		}
	}
	return text
}

func (m *Model) outputPane(o *outputView, w, h int, focused bool) []string {
	lines, _ := window(m.outputLines(o, w-2), o.top, h-2)
	return pane(i18n.T("Details"), lines, w, h, focused)
}

// outputLines is one row in full. Its text comes from an agent or a tool.
func (m *Model) outputLines(o *outputView, w int) []string {
	if o.lines != nil && o.lineW == w && o.row.State != mission.ActRunning {
		return o.lines
	}
	r := o.row
	field := func(name, value string) string { return " " + toned(toneIdle, name+": ") + value }
	t, state := activityState(r)
	out := []string{" " + toned(t, t.mark()+" "+state) + " · " + nameText(r.Agent)}
	switch r.Kind {
	case mission.ActTurn:
		out = append(out, " "+i18n.T("A turn: a message and the work on its reply."))
	case mission.ActWarning:
	default:
		out = append(out, field(i18n.T("Tool"), nameText(toolLabel(r.Tool))))
	}
	out = append(out, field(i18n.T("Time"), r.At.Local().Format("2006-01-02 15:04:05")))
	if took := m.tookText(r); took != "" {
		out = append(out, field(i18n.T("Took"), took))
	} else if r.NoStart {
		out = append(out, field(i18n.T("Took"), i18n.T("unknown: only its end was reported")))
	}
	head := func(s string) { out = append(out, "", " "+s) }
	switch {
	case o.err != "":
		head(toned(toneCritical, toneCritical.mark()+" "+nameText(o.err)))
	case o.text == nil:
		head(toned(toneIdle, i18n.T("Loading…")))
	case o.text.Gone:
		head(toned(toneUnknown, i18n.T("Its text is no longer kept, to save memory.")))
	default:
		x := o.text
		cut := func(n int) string { return " " + toned(toneUnknown, i18n.Sprintf("… %d bytes left out here", n)) }
		if x.Redacted {
			head(toned(toneDecision, toneDecision.mark()+" "+i18n.T("A secret was hidden.")))
		}
		if x.Input != "" {
			title := i18n.T("Input")
			if r.Kind == mission.ActWarning {
				title = i18n.T("Text")
			}
			head(title)
			out = append(out, quoted(x.Input, w)...)
			if x.InputCut > 0 {
				out = append(out, cut(x.InputCut))
			}
		}
		if x.Output != "" {
			title := i18n.T("Output")
			if r.Kind == mission.ActTurn {
				title = i18n.T("Error")
			}
			head(title)
			out = append(out, quoted(x.Output, w)...)
			if x.Cut > 0 {
				out = append(out, cut(x.Cut))
				out = append(out, quoted(x.Tail, w)...)
			}
		} else if r.Kind == mission.ActTool && (r.State == mission.ActDone || r.State == mission.ActFailed) {
			head(toned(toneIdle, i18n.T("(no output)")))
		}
	}
	o.lines, o.lineW = out, w
	return out
}

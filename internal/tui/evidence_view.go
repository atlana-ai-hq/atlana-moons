package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

// Evidence and safety (docs/adr/0012-engineering-views.md): the saved runs,
// the alerts, what each moon may do and the tokens it used. It only reads.

// Row keys of the view: its part, then an ID or a name.
const (
	evRun    = "run:"
	evAlert  = "alert:"
	evAccess = "access:"
	evTokens = "tokens:"
)

type evidenceView struct {
	gen     int
	loading bool
	have    bool
	page    mission.EvidencePage
	tokens  []usage.Row
	noUsage string // why the tokens aren't known
	err     string
	sel     string
	top     int
}

// evidenceText is one row in full: a run's pages, or what is known already.
type evidenceText struct {
	pager
	run      mission.SavedRun
	log      bool // the raw output, else the result
	complete bool
	bytes    int
	plain    func(t *panelText) // of a row with no pages; nil for a run
}

type evidenceMsg struct {
	gen     int
	page    mission.EvidencePage
	tokens  []usage.Row
	noUsage string
	err     error
}

// toggleEvidence is the e key: the view, or back.
func (m *Model) toggleEvidence() {
	s := &m.shell
	on := slices.ContainsFunc(s.layers, func(l layer) bool { return l.ev != nil })
	s.layers = slices.DeleteFunc(s.layers, func(l layer) bool { return l.ev != nil || l.evt != nil })
	if !on {
		v := &evidenceView{}
		s.layers = append(s.layers, layer{kind: layerEvidence, ev: v})
		m.askEvidence(v)
	}
}

func (m *Model) readEvidence(gen int, q mission.EvidenceRequest) evidenceMsg {
	r, ok := m.tasks.(EvidenceReader)
	if !ok {
		return evidenceMsg{gen: gen, err: i18n.New("this session can't read saved runs and alerts")}
	}
	p, err := r.Evidence(m.ctx, q)
	return evidenceMsg{gen: gen, page: p, err: err}
}

func (m *Model) askEvidence(v *evidenceView) {
	m.shell.gen++
	v.gen, v.loading, v.err = m.shell.gen, true, ""
	gen, report := v.gen, m.usageReport
	m.after = append(m.after, func() tea.Msg {
		msg := m.readEvidence(gen, mission.EvidenceRequest{})
		if report == nil {
			msg.noUsage = i18n.T("usage reports aren't available")
			return msg
		}
		var err error
		if msg.tokens, err = report(usage.ByMoon); err != nil {
			msg.noUsage = err.Error()
		}
		return msg
	})
}

func (m *Model) askRun(v *evidenceText) {
	q := mission.EvidenceRequest{Run: v.run.ID, Log: v.log, Offset: v.next}
	m.ask(&v.pager, func(gen int) tea.Msg { return m.readEvidence(gen, q) })
}

// onEvidence takes an answer, unless its view closed or asked again since.
func (m *Model) onEvidence(msg evidenceMsg) {
	for _, l := range m.shell.layers {
		switch {
		case l.evt != nil && l.evt.gen == msg.gen && l.evt.loading:
			v := l.evt
			if !v.answered(msg.err) || msg.page.Text == nil {
				return
			}
			v.complete, v.bytes = msg.page.Text.Complete, msg.page.Text.Bytes
			v.add(msg.page.Text.Text, msg.page.Text.Next, false)
			m.settle(&v.pager, func(w int) []string { return m.evidenceTextLines(v, w) }, func() { m.askRun(v) })
			return
		case l.ev != nil && l.ev.gen == msg.gen && l.ev.loading:
			v := l.ev
			v.loading, v.have = false, true
			v.tokens, v.noUsage = msg.tokens, msg.noUsage
			if msg.err != nil { // what was read before stays
				v.err = msg.err.Error()
				return
			}
			v.page = msg.page
			return
		}
	}
}

func (m *Model) evidenceKey(v *evidenceView, k string) {
	switch k {
	case "esc":
		m.closeTop()
		return
	case "r":
		if !v.loading {
			m.askEvidence(v)
		}
		return
	}
	rows := m.evidenceRows(v)
	if k == "tab" || k == "shift+tab" {
		v.sel = nextPart(rows, v.sel, k == "shift+tab")
		if rowIndex(rows, v.sel) == nextRow(rows, -1, 1) {
			v.top = 0
		}
		return
	}
	if key := listKey(rows, &v.sel, &v.top, k); key != "" {
		v.sel = key
		m.openEvidenceRow(v, key)
	}
}

// nextPart is the first row of the part after the selected one, or before it,
// and around the ends.
func nextPart(rows []shellRow, sel string, back bool) string {
	var parts []string
	kind := func(key string) string { k, _, _ := strings.Cut(key, ":"); return k }
	at := 0
	i := rowIndex(rows, sel)
	if i < 0 {
		return sel
	}
	for _, r := range rows {
		if r.key == "" || len(parts) > 0 && kind(parts[len(parts)-1]) == kind(r.key) {
			continue
		}
		if kind(r.key) == kind(rows[i].key) {
			at = len(parts)
		}
		parts = append(parts, r.key)
	}
	if back {
		return parts[(at+len(parts)-1)%len(parts)]
	}
	return parts[(at+1)%len(parts)]
}

func (m *Model) openEvidenceRow(v *evidenceView, key string) {
	var t *evidenceText
	kind, id, _ := strings.Cut(key, ":")
	switch kind + ":" {
	case evRun:
		for _, r := range v.page.Runs {
			if r.ID == id {
				t = &evidenceText{run: r}
				if r.Unreadable != "" {
					t.plain = func(p *panelText) { p.add(toneUnknown, nameText(r.Unreadable)) }
				}
			}
		}
	case evAlert:
		for _, a := range v.page.Alerts {
			if a.ID == id {
				t = &evidenceText{plain: func(p *panelText) { alertText(p, a) }}
			}
		}
	case evAccess:
		if mo := m.byName(id); mo != nil {
			spec := mo.Spec()
			t = &evidenceText{plain: func(p *panelText) { m.accessText(p, spec) }}
		}
	}
	if t == nil { // a row of tokens has nothing more to show
		return
	}
	m.shell.layers = append(m.shell.layers, layer{kind: layerEvidenceText, evt: t})
	if t.plain == nil {
		m.askRun(t)
	}
}

func (m *Model) evidencePane(v *evidenceView, w, h int, focused bool) []string {
	return listPane(i18n.T("Evidence and safety"), m.evidenceRows(v), v.sel, &v.top, w, h, focused)
}

// runState is how an operation ended.
func runState(s string) (tone, string) {
	switch ops.Status(s) {
	case ops.Success:
		return toneDone, i18n.T("success")
	case ops.Failed:
		return toneCritical, i18n.T("failed")
	case ops.Denied:
		return toneCritical, i18n.T("denied")
	case ops.Unsupported:
		return toneUnknown, i18n.T("unsupported")
	case ops.TimedOut:
		return toneCritical, i18n.T("timed out")
	case ops.Cancelled:
		return toneIdle, i18n.T("cancelled")
	case ops.Blocked:
		return toneDecision, i18n.T("blocked")
	}
	return toneUnknown, i18n.T("unknown")
}

func runCommit(r mission.SavedRun) string {
	switch {
	case r.Commit == "":
		return i18n.T("no commit recorded")
	case r.Dirty:
		return i18n.Sprintf("%s and uncommitted changes", shortCommit(r.Commit))
	}
	return shortCommit(r.Commit)
}

// evidenceRows is the view's text; a row with a key can be selected.
func (m *Model) evidenceRows(v *evidenceView) []shellRow {
	w, _ := m.bodySize()
	var out []shellRow
	text := func(lines ...string) {
		for _, l := range lines {
			out = append(out, shellRow{text: l})
		}
	}
	note := func(t tone, s string) { text(prose(t, s, w-2)...) }
	idle := func(s string) {
		t := &panelText{w: w - 2}
		t.add(toneIdle, s)
		text(t.out...)
	}
	part := func(title, more string) {
		if len(out) > 0 {
			text("")
		}
		if more != "" {
			title += " · " + more
		}
		text(" " + title)
	}
	if v.err != "" {
		note(toneCritical, nameText(v.err))
	}
	if v.loading {
		note(toneIdle, i18n.T("Loading…"))
	}
	p := v.page
	if v.have && v.err == "" {
		more := ""
		if n := p.TotalRuns - len(p.Runs); n > 0 {
			more = i18n.Sprintf("older ones not listed: %d", n)
		}
		part(i18n.T("Saved runs: what was true then"), more)
		switch {
		case p.RunsErr != "":
			note(toneCritical, nameText(p.RunsErr))
		case len(p.Runs) == 0:
			idle(i18n.T("No operation has saved a run."))
		}
		for _, r := range p.Runs {
			when := toned(toneIdle, r.At.Local().Format("2006-01-02 15:04")) + " "
			if r.Unreadable != "" {
				out = append(out, shellRow{key: evRun + r.ID, text: when + toned(toneUnknown, toneUnknown.mark()+" "+i18n.T("unreadable")) + " · " + nameText(r.ID)})
				continue
			}
			t, state := runState(r.Status)
			row := when + toned(t, t.mark()+" "+state) + " · " + nameText(r.Operation) + " · " + runCommit(r)
			if r.Task != "" {
				row += " · " + nameText(r.Task)
			}
			out = append(out, shellRow{key: evRun + r.ID, text: row})
		}

		more = ""
		if p.MoreAlerts {
			more = i18n.T("older ones aren't listed")
		}
		part(i18n.T("Alerts"), more)
		switch {
		case !p.Watcher:
			idle(i18n.T("The project has no watcher, so nothing writes alerts."))
		case p.AlertsErr != "":
			note(toneCritical, nameText(p.AlertsErr))
		case len(p.Alerts) == 0:
			idle(i18n.T("No alerts."))
		}
		for _, a := range p.Alerts {
			t := severityTone(a.Severity)
			out = append(out, shellRow{key: evAlert + a.ID, text: toned(toneIdle, a.At.Local().Format("2006-01-02 15:04")) + " " +
				toned(t, t.mark()+" "+severityText(a.Severity)) + " · " + nameText(a.Rule) + " · " + nameText(cmp.Or(a.Task, a.Moon)) + " · " + nameText(cmp.Or(a.Action, a.Summary))})
		}
	}

	part(i18n.T("What each moon may do with files and commands"), "")
	if m.autoApprove {
		note(toneDecision, i18n.T("Auto-approve is on: questions from a worktree are answered yes without you."))
	}
	for _, mo := range m.moons {
		if _, ok := mo.(taskRun); ok {
			continue // it has its moon's
		}
		spec := mo.Spec()
		out = append(out, shellRow{key: evAccess + mo.Name(), text: nameText(mo.Name()) + " · " + accessWord(spec) + " · " + nameText(spec.Provider) + ": " + enforcement(spec)})
	}
	if !v.have {
		return out
	}

	part(i18n.T("Tokens by moon, groups and channels included"), "")
	idle(i18n.T("A moon's row includes its tasks, group turns and channel summary refreshes. Tasks on a remote worker and tasks whose folders were removed aren't counted."))
	switch {
	case v.noUsage != "":
		note(toneUnknown, nameText(v.noUsage))
	case len(v.tokens) == 0:
		idle(i18n.T("no token usage recorded yet"))
	}
	for _, r := range v.tokens {
		cost := i18n.T("cost unknown")
		if r.CostKnown {
			cost = fmt.Sprintf("$%.4f", r.CostUSD)
		}
		out = append(out, shellRow{key: evTokens + r.Name, text: i18n.Sprintf("%s: %d tokens (%d in / %d out)", nameText(r.Name), r.Tokens(), r.In, r.Out) + " · " + cost})
	}
	return out
}

func accessWord(spec moonspec.Moon) string {
	if spec.Access == "" {
		return i18n.T("access not set")
	}
	return i18n.Sprintf("access %s", nameText(spec.Access))
}

// levels is what the moon's provider can do, from the table moons checks the
// moon files against.
func levels(spec moonspec.Moon) []string {
	return provider.AccessLevels(spec.Provider, cmp.Or(provider.Mode(spec.Auth), provider.ModeSubscription))
}

// enforcement says how the provider keeps a moon to its access.
func enforcement(spec moonspec.Moon) string {
	can := levels(spec)
	switch {
	case len(can) == 0:
		return i18n.T("no built-in tools")
	case spec.Access == "" && slices.Contains(can, provider.AccessAsk):
		return i18n.T("its built-in tools are off")
	case slices.Contains(can, provider.AccessAsk):
		return i18n.T("can ask you")
	}
	return i18n.T("sandbox only, can't ask")
}

func (m *Model) accessText(t *panelText, spec moonspec.Moon) {
	t.say(nameText(spec.Name))
	t.gap()
	t.field(i18n.T("Access"), cmp.Or(nameText(spec.Access), i18n.T("not set")))
	t.field(i18n.T("Provider"), nameText(spec.Provider))
	t.gap()
	switch spec.Access {
	case provider.AccessRead:
		t.say(i18n.T("It may read the files of its folder, and change nothing."))
	case provider.AccessAsk:
		t.say(i18n.T("It may read the files of its folder. To change one or run a command, it asks you."))
	case provider.AccessWrite:
		t.say(i18n.T("It may read and change the files of its folder without asking."))
	default:
		t.say(i18n.T("Its file sets no access, so moons gives it none to your files."))
	}
	can := levels(spec)
	switch {
	case len(can) == 0:
		t.say(i18n.T("Nothing has to be enforced: reached this way, moons gives the provider no built-in file or shell tools."))
	case slices.Contains(can, provider.AccessAsk) && spec.Access == "":
		t.say(i18n.T("The built-in file and shell tools of the provider's CLI are off."))
	case slices.Contains(can, provider.AccessAsk):
		if spec.Access == provider.AccessWrite {
			t.say(i18n.T("A command still asks you."))
		}
		if m.autoApprove && spec.Access != provider.AccessRead {
			t.add(toneDecision, i18n.T("Auto-approve is on: in a worktree, its questions are answered yes without you."))
		}
		t.say(i18n.T("The provider's CLI enforces it, and can ask you."))
	default:
		t.say(i18n.T("Only the sandbox of the provider's CLI enforces it. It can't ask you before it acts."))
	}
	t.gap()
	t.add(toneUnknown, i18n.T("This covers the provider's built-in tools. The moon's scripts and MCP servers have their own approvals, and moons doesn't know the tools your provider's own settings add."))
}

func alertText(t *panelText, a mission.Alert) {
	tn := severityTone(a.Severity)
	t.add(tn, tn.mark()+" "+severityText(a.Severity)+" · "+nameText(a.Rule))
	t.gap()
	t.field(i18n.T("Time"), a.At.Local().Format("2006-01-02 15:04:05"))
	t.field(i18n.T("Moon"), nameText(a.Moon))
	t.field(i18n.T("Task"), nameText(a.Task))
	t.field(i18n.T("What moons did"), nameText(a.Action))
	t.gap()
	t.quote(a.Summary)
}

func (m *Model) evidenceTextKey(v *evidenceText, k string) {
	if (k == "tab" || k == "shift+tab") && v.plain == nil && v.run.Log {
		v.log, v.pager = !v.log, pager{}
		m.askRun(v)
		return
	}
	m.pagerKey(&v.pager, k, func(w int) []string { return m.evidenceTextLines(v, w) }, func() { m.askRun(v) })
}

func (m *Model) evidenceTextPane(v *evidenceText, w, h int, focused bool) []string {
	title := i18n.T("Details")
	if v.run.ID != "" {
		title = i18n.T("Saved run")
	}
	lines, _ := window(m.evidenceTextLines(v, w-2), v.top, h-2)
	return pane(title, lines, w, h, focused)
}

// evidenceTextLines is all that was read, wrapped to w cells.
func (m *Model) evidenceTextLines(v *evidenceText, w int) []string {
	if v.lines != nil && v.lineW == w {
		return v.lines
	}
	t := &panelText{w: w}
	if v.run.ID != "" {
		t.say(nameText(v.run.ID))
	}
	if v.plain != nil {
		v.plain(t)
	} else {
		r := v.run
		tn, state := runState(r.Status)
		t.add(tn, tn.mark()+" "+state+" · "+nameText(r.Operation))
		t.field(i18n.T("Time"), r.At.Local().Format("2006-01-02 15:04:05"))
		t.field(i18n.T("Commit"), runCommit(r))
		t.field(i18n.T("Task"), nameText(r.Task))
		t.add(toneIdle, i18n.T("This is what was true then. The files may have changed since."))
		if v.have && !v.complete {
			t.add(toneUnknown, i18n.T("A piece was already missing when it was saved."))
		}
		title := i18n.T("Result")
		if v.log {
			title = i18n.T("Raw output")
		}
		if v.have {
			title += " · " + i18n.Sprintf("%d bytes", v.bytes)
		}
		t.gap()
		t.say(title)
		t.out = append(t.out, v.body(w)...)
		switch {
		case v.err != "":
			t.out = append(t.out, prose(toneCritical, nameText(v.err), w)...)
		case v.loading:
			t.out = append(t.out, prose(toneIdle, i18n.T("Loading…"), w)...)
		case v.next > 0:
			t.out = append(t.out, prose(toneIdle, i18n.T("↓ more"), w)...)
		case v.text == "":
			t.add(toneIdle, i18n.T("(no output)"))
		}
	}
	v.lines, v.lineW = t.out, w
	return t.out
}

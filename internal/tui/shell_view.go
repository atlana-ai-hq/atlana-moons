package tui

import (
	"fmt"
	"image/color"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// Row keys: what a row is, then its ID.
const (
	keyView     = "view:"
	keyGroup    = "group:"
	keyAgent    = "agent:"
	keyProvider = "provider:"
	keyDecision = "decision:"
	keyGoal     = "goal:"
	keyRun      = "run:"
	keyAlert    = "alert:"
	keyBudget   = "budget:"

	viewMission = "mission"
	viewFleet   = "fleet"
	viewChat    = "chat"
)

// shellRow is a line of a pane; one with no key can't be selected.
type shellRow struct {
	key, text string
	fill      color.Color // the background of a row that waits for the person; nil for none
}

// nameText is a name or topic from the runtime, on one line.
func nameText(s string) string { return strings.Join(strings.Fields(cleanText(s)), " ") }

func questionID(seq int) string { return "question-" + strconv.Itoa(seq) }

// rowIndex is the row with key, else the first that can be selected, else -1.
func rowIndex(rows []shellRow, key string) int {
	first := -1
	for i, r := range rows {
		if r.key == "" {
			continue
		}
		if r.key == key {
			return i
		}
		if first < 0 {
			first = i
		}
	}
	return first
}

// nextRow is the closest row after i, by step, that can be selected; i when
// there is none.
func nextRow(rows []shellRow, i, step int) int {
	for j := i + step; j >= 0 && j < len(rows); j += step {
		if rows[j].key != "" {
			return j
		}
	}
	return i
}

// listKey moves the selection of a list, or returns the row Enter opens.
func listKey(rows []shellRow, sel *string, k string) string {
	i := rowIndex(rows, *sel)
	step := map[string]int{"up": -1, "down": 1, "pgup": -10, "pgdown": 10, "home": -len(rows), "end": len(rows)}[k]
	switch {
	case i < 0:
		return ""
	case k == "enter":
		return rows[i].key
	case step == 0:
		return ""
	}
	for range max(step, -step) {
		i = nextRow(rows, i, max(min(step, 1), -1))
	}
	*sel = rows[i].key
	return ""
}

// statusTone is what a status means to the person.
func statusTone(s mission.Status) tone {
	switch s {
	case mission.StatusWorking:
		return toneActive
	case mission.StatusNeedsAnswer, mission.StatusReportReady, mission.StatusPaused, mission.StatusOverBudget:
		return toneDecision
	case mission.StatusFailed:
		return toneCritical
	case mission.StatusApproved, mission.StatusReported:
		return toneDone
	case mission.StatusUnknown:
		return toneUnknown
	}
	return toneIdle
}

func statusText(s mission.Status) string {
	switch s {
	case mission.StatusIdle:
		return i18n.T("idle")
	case mission.StatusWorking:
		return i18n.T("working")
	case mission.StatusNeedsAnswer:
		return i18n.T("needs an answer")
	case mission.StatusReportReady:
		return i18n.T("report ready")
	case mission.StatusReported:
		return i18n.T("reported")
	case mission.StatusPaused:
		return i18n.T("paused")
	case mission.StatusOverBudget:
		return i18n.T("over budget")
	case mission.StatusFailed:
		return i18n.T("failed")
	case mission.StatusApproved:
		return i18n.T("approved")
	case mission.StatusCancelled:
		return i18n.T("cancelled")
	}
	return i18n.T("unknown")
}

func statusLine(s mission.Status) string {
	t := statusTone(s)
	return toned(t, t.mark()+" "+statusText(s))
}

// decisionText says what is asked and by whom.
func decisionText(d mission.Decision) string {
	who, about := nameText(d.Actor), nameText(d.About)
	switch d.Kind {
	case mission.DecideMerge:
		return i18n.Sprintf("Review task %s · %s", about, who)
	case mission.DecidePlan:
		return i18n.Sprintf("Answer the plan of %s", who)
	case mission.DecideDelegation:
		return i18n.Sprintf("Answer the next step of %s", who)
	case mission.DecideMoon:
		return i18n.Sprintf("Answer the new moon %s · %s", about, who)
	case mission.DecideGroup:
		return i18n.Sprintf("Answer the group of %s · %s", who, about)
	case mission.DecidePermission:
		return i18n.Sprintf("Allow %s? · %s", about, who)
	case mission.DecideGate:
		text := i18n.Sprintf("Answer the gate %s · %s", about, who)
		if d.Known == mission.Stale {
			text = i18n.Sprintf("%s (may be out of date)", text)
		}
		return text
	}
	return i18n.Sprintf("Allow a script, server or endpoint? · %s", who)
}

// workText tells one task to review from another: the files it changed and
// what it was asked. It is "" for other decisions, and when nothing is known.
func (m *Model) workText(d mission.Decision) string {
	mo := m.byName(d.About)
	if d.Kind != mission.DecideMerge || mo == nil {
		return ""
	}
	f, parts := FactsOf(mo), []string(nil)
	switch {
	case f.Files > 1:
		parts = append(parts, i18n.Sprintf("%s and %d more", nameText(f.File), f.Files-1))
	case f.Files == 1:
		parts = append(parts, nameText(f.File))
	case f.Unchanged:
		parts = append(parts, i18n.T("no files changed"))
	}
	if s := nameText(f.Request); s != "" {
		parts = append(parts, s)
	}
	return strings.Join(parts, " · ")
}

// expanded reports whether a sidebar group shows its rows: at first only the
// groups about live work do.
func (m *Model) expanded(group string) bool {
	if on, ok := m.shell.expanded[group]; ok {
		return on
	}
	return group == "orchestrators" || group == "active"
}

// sideRows is the sidebar: the views, then the team by group.
func (m *Model) sideRows(st mission.State) []shellRow {
	rows := []shellRow{{key: keyView + viewMission, text: i18n.T("Mission")}, {key: keyView + viewFleet, text: i18n.T("Fleet")}, {key: keyView + viewChat, text: i18n.T("Communications")}, {}}
	fill := m.waitFill()
	group := func(id, title string, n, waiting int) bool {
		if n == 0 {
			return false
		}
		mark := "▸"
		if m.expanded(id) {
			mark = "▾"
		}
		row := shellRow{key: keyGroup + id, text: fmt.Sprintf("%s %s [%d]", mark, title, n)}
		if waiting > 0 && !m.expanded(id) { // what waits is never folded away
			row.text += toned(toneDecision, fmt.Sprintf(" !%d", waiting))
			row.fill = fill
		}
		rows = append(rows, row)
		return m.expanded(id)
	}
	agents := func(id, title string, list []mission.Agent) {
		waiting := 0
		for _, a := range list {
			waiting += a.Waiting
		}
		if !group(id, title, len(list), waiting) {
			return
		}
		for _, a := range list {
			t := statusTone(a.Status)
			row := shellRow{key: keyAgent + a.ID, text: "  " + toned(t, t.mark()) + " " + nameText(a.ID)}
			if a.Waiting == 0 {
				rows = append(rows, row)
				continue
			}
			row.text += toned(toneDecision, fmt.Sprintf(" !%d", a.Waiting))
			row.fill = fill
			rows = append(rows, row, shellRow{text: toned(toneDecision, "      "+waitText(a)), fill: fill})
		}
	}
	agents("orchestrators", i18n.T("Orchestrators"), st.Orchestrators)
	agents("active", i18n.T("Active tasks"), st.Active)
	agents("templates", i18n.T("Moons"), st.Templates)
	agents("watchers", i18n.T("Watchers"), st.Watchers)
	agents("finished", i18n.T("Finished tasks"), st.Finished)
	if group("providers", i18n.T("Providers"), len(st.Providers), 0) {
		for _, p := range st.Providers {
			rows = append(rows, shellRow{key: keyProvider + p.Name, text: "    " + nameText(p.Name)})
		}
	}
	return rows
}

// layerLines is a layer's text.
func (m *Model) layerLines(l layer) []string {
	switch l.kind {
	case layerHelp:
		return helpLines()
	case layerActivity, layerOutput, layerReport, layerGit, layerPatch, layerEvidence, layerEvidenceText, layerPanel, layerInspector: // all but the last draw themselves
	}
	w, _ := inspectorSize(m.width)
	var out []string
	for _, line := range m.inspectorLines(l.key) { // wrapped: details are never cut
		for part := range strings.SplitSeq(ansi.Wrap(strings.TrimPrefix(line, " "), max(w-4, 1), ""), "\n") {
			out = append(out, " "+part)
		}
	}
	return out
}

// shellHelp is every key of the shell, as the help shows it.
var shellHelp = []struct{ keys, does string }{
	{"Tab", "move between the sidebar and the main pane"},
	{"↑ ↓ PgUp PgDn", "move, or scroll what is open"},
	{"Enter", "open the selected row"},
	{"Tab ← →", "in a decision or details, move between the buttons"},
	{"Esc", "close what is on top"},
	{"m", "Mission"},
	{"f", "Fleet: every moon and its work"},
	{"s", "in Fleet, filter by any text of a row"},
	{"c", "Communications: the chats and every command"},
	{"/", "Communications, with a command started"},
	{"b", "show or hide the sidebar"},
	{"l", "Activity: turns and tool calls"},
	{"g", "Git: branch, changes and commits"},
	{"e", "Evidence: saved runs, alerts, access, tokens"},
	{"?", "this help"},
	{"Ctrl+C", "quit"},
	{"Shift+Tab", "from Communications, back to Mission or Fleet"},
}

func helpLines() []string {
	out := make([]string, 0, len(shellHelp)+2)
	for _, h := range shellHelp {
		out = append(out, " "+sized(h.keys, 14)+" "+i18n.T(h.does))
	}
	return append(out, "", toned(toneIdle, " "+i18n.T("Only a decision's own buttons answer it; no letter does.")))
}

// inspectorLines is what is known about the selected moon, task or provider.
func (m *Model) inspectorLines(key string) []string {
	st := m.missionState()
	kind, id, _ := strings.Cut(key, ":")
	field := func(name, value string) string { return " " + toned(toneIdle, name+": ") + value }
	if kind+":" == keyProvider {
		for _, p := range st.Providers {
			if p.Name == id {
				return []string{" " + nameText(p.Name), "", field(i18n.T("Moons set to it"), strconv.Itoa(p.Moons)), field(i18n.T("Ready"), i18n.T("not checked here"))}
			}
		}
	}
	if lines := m.recordLines(st, kind+":", id); lines != nil {
		return lines
	}
	a, ok := st.Agent(id)
	if !ok {
		return []string{toned(toneUnknown, i18n.T("It isn't there any more."))}
	}
	out := []string{" " + nameText(a.ID), " " + statusLine(a.Status), ""}
	switch a.Kind {
	case mission.KindTask:
		out = append(out, field(i18n.T("Task of"), nameText(a.Template)))
	case mission.KindOrchestrator, mission.KindWatcher, mission.KindTemplate:
		out = append(out, field(i18n.T("Paused"), pausedText(a.Paused)))
	}
	out = append(out, field(i18n.T("Provider"), nameText(a.Provider)))
	if a.Kind != mission.KindTask {
		model := nameText(a.Model)
		if model == "" {
			model = i18n.T("not set")
		}
		out = append(out, field(i18n.T("Model"), model), field(i18n.T("Ready"), i18n.T("not checked here")))
	}
	if a.Role != "" {
		out = append(out, field(i18n.T("Role"), nameText(a.Role)))
	}
	if a.Host != "" {
		out = append(out, field(i18n.T("Runs on"), nameText(a.Host)))
	}
	if a.Kind == mission.KindTask {
		out = append(out, field(i18n.T("Delegated by"), parentText(a)))
		switch a.Status { // before a report there is no commit to approve
		case mission.StatusReportReady, mission.StatusReported, mission.StatusApproved:
			out = append(out, field(i18n.T("Commit"), commitText(a.Facts.Commit)))
		}
	}
	if s := activityText(a.Activity); s != "" {
		out = append(out, field(i18n.T("Activity"), s))
	}
	for _, d := range st.Decisions {
		if d.Chat == a.ID {
			out = append(out, "", " "+toned(toneDecision, toneDecision.mark())+" "+decisionText(d))
		}
	}
	return out
}

func pausedText(f mission.Fact[bool]) string {
	word := i18n.T("no")
	if f.Value {
		word = i18n.T("yes")
	}
	switch f.Known {
	case mission.Unknown:
		return i18n.T("unknown")
	case mission.Stale:
		return i18n.Sprintf("%s (may be out of date)", word)
	}
	return word
}

const shellSidebarW = 28

func (m *Model) sidebarShown() bool { return !m.shell.noSidebar && m.width >= 60 }

// bodySize is the screen without the header and the footer.
func (m *Model) bodySize() (w, h int) { return m.width, max(m.height-2, 0) }

// layerHeight is how many rows a layer takes in a body of h.
func (m *Model) layerHeight(l layer, h int) int {
	switch l.kind {
	case layerHelp:
		return min(len(helpLines())+2, h)
	}
	return h
}

func (m *Model) layerPane(l layer, w, h int, focused bool) []string {
	title := i18n.T("Details")
	if l.kind == layerHelp {
		title = i18n.T("Keys")
	}
	room := m.layerRoom(l, h)
	lines, _ := window(m.layerLines(l), l.top, room)
	if foot := m.layerFoot(l); len(foot) > 0 {
		lines = slices.Clone(lines)
		for len(lines) < room {
			lines = append(lines, "")
		}
		lines = append(lines, foot...)
	}
	return pane(title, lines, w, h, focused)
}

// layerFoot is a layer's buttons, as they are drawn.
func (m *Model) layerFoot(l layer) []string {
	list := m.layerButtons(l)
	if len(list) == 0 {
		return nil
	}
	w, _ := inspectorSize(m.width)
	return buttonRows(list, buttonIndex(list, l.focus), max(w-2, 1))
}

// layerRoom is how many lines of a layer's text show in a body of h.
func (m *Model) layerRoom(l layer, h int) int {
	return max(m.layerHeight(l, h)-2-len(m.layerFoot(l)), 0)
}

// listPane draws rows with the selection in view.
func listPane(title string, rows []shellRow, key string, top *int, w, h int, focused bool) []string {
	sel := rowIndex(rows, key)
	if sel == nextRow(rows, -1, 1) {
		*top = 0 // show what is above the first row too
	}
	*top = reveal(*top, max(sel, 0), h-2)
	lines := make([]string, len(rows))
	for i, r := range rows {
		switch {
		case r.fill != nil && !(i == sel && focused): // under the focus, the selection's own colour
			text := sized(r.text, w-2)
			if r.key != "" {
				text = listRow(r.text, i == sel, false, w-2)
			}
			lines[i] = filled(text, r.fill)
		case r.key == "":
			lines[i] = r.text
		default:
			lines[i] = listRow(r.text, i == sel, focused, w-2)
		}
	}
	lines, *top = window(lines, *top, h-2)
	return pane(title, lines, w, h, focused)
}

// renderShell is the whole screen in Mission Control.
func (m *Model) renderShell() string {
	st := m.missionState()
	var out string
	if m.shell.chat {
		out = m.shellHeader(st) + "\n" + m.renderClassic()
	} else {
		w, h := m.bodySize()
		rows := append([]string{m.shellHeader(st)}, m.withToast(m.shellBody(st, w, h), w)...)
		out = strings.Join(append(rows, m.shellFooter()), "\n")
	}
	if m.shell.ascii {
		out = asciiLines.Replace(out)
	}
	return out
}

func (m *Model) shellBody(st mission.State, w, h int) []string {
	s := &m.shell
	var inspector *layer
	for i := range s.layers {
		if s.layers[i].kind == layerInspector {
			inspector = &s.layers[i]
		}
	}
	iw, side := inspectorSize(w)
	mainW, topH := w, h
	if inspector != nil && side {
		mainW -= iw
	}
	free := len(s.layers) == 0 // else the top layer has the focus
	var cols [][]string
	if m.sidebarShown() {
		cols = append(cols, listPane(i18n.T("Team"), m.sideRows(st), s.sideKey, &s.sideTop, shellSidebarW, topH, free && !s.mainFocus))
		mainW -= shellSidebarW
	}
	focus := free && (s.mainFocus || !m.sidebarShown())
	if s.fleet {
		rows, found := m.fleetRows(st)
		cols = append(cols, listPane(m.fleetTitle(len(found)), rows, s.fleetKey, &s.fleetTop, mainW, topH, focus))
	} else {
		cols = append(cols, listPane(i18n.T("Mission"), m.mainRows(st), s.mainKey, &s.mainTop, mainW, topH, focus))
	}
	if inspector != nil && side {
		cols = append(cols, m.layerPane(*inspector, iw, topH, inspector == s.top()))
	}
	body := beside(cols...)
	for i, l := range s.layers {
		top := i == len(s.layers)-1
		switch {
		case l.kind == layerPanel:
			body = m.panelPane(l.panel, w, h, top)
		case l.kind == layerActivity:
			body = m.activityPane(l.act, w, h, top)
		case l.kind == layerOutput:
			body = m.outputPane(l.out, w, h, top)
		case l.kind == layerReport:
			body = m.reportPane(l.rep, w, h, top)
		case l.kind == layerGit:
			body = m.gitPane(l.git, w, h, top)
		case l.kind == layerPatch:
			body = m.patchPane(l.patch, w, h, top)
		case l.kind == layerEvidence:
			body = m.evidencePane(l.ev, w, h, top)
		case l.kind == layerEvidenceText:
			body = m.evidenceTextPane(l.evt, w, h, top)
		case l.kind == layerInspector && !side:
			body = m.layerPane(l, w, h, top)
		case l.kind == layerHelp:
			body = over(body, m.layerPane(l, min(70, w), m.layerHeight(l, h), top), w)
		}
	}
	return body
}

// shellHeader names the app and the view, and counts what waits: once, in
// every view.
func (m *Model) shellHeader(st mission.State) string {
	view := i18n.T("Mission")
	if m.shell.fleet {
		view = i18n.T("Fleet")
	}
	if m.shell.chat {
		view = i18n.T("Communications")
	}
	left := " MOONS · "
	if m.place != "" { // first, so that a narrow screen doesn't cut it
		left += i18n.Sprintf("project %s", nameText(m.place)) + " · "
	}
	left += view
	if m.autoApprove {
		left += " · " + i18n.T("auto-approve on")
	}
	if st.Host != "" && m.place == "" {
		left += " · " + i18n.Sprintf("attached to %s", nameText(st.Host))
	}
	before := " "
	if m.shell.chat {
		before = " " + m.backText() + " · "
	}
	return headerLine(left, before, len(st.Decisions), m.waitFill(), m.width)
}

// headerLine is the top line: left, and how many decisions wait at the right.
func headerLine(left, before string, n int, fill color.Color, w int) string {
	st2 := lipgloss.NewStyle().Bold(true).Background(colorBar)
	count, color := i18n.T("no decision listed"), tokenIdle
	if n > 0 {
		count, color = i18n.Sprintf("[! %d waiting for you]", n), tokenDecision
	} else {
		fill = nil
	}
	in := st2.Foreground(color)
	if fill != nil {
		count = filled(count, fill)
	} else {
		count = in.Render(count)
	}
	right := ansi.Truncate(in.Render(before)+count+in.Render(" "), w, "…")
	left = sized(left, max(w-ansi.StringWidth(right), 0))
	return st2.Foreground(tokenIdentity).Render(left) + right
}

func (m *Model) shellFooter() string {
	hint := i18n.T("Enter open · f fleet · c chats · l activity · g git · e evidence · ? help")
	switch {
	case m.shell.fleet && m.shell.filtering:
		hint = i18n.T("type to filter · ↑/↓ move · Enter open · Esc close")
	case m.shell.fleet:
		hint = i18n.T("Tab focus · Enter open · s filter · m mission · c chats · ? help")
	}
	if m.place != "" && m.atRest() {
		hint = i18n.T("Esc workspace · Enter open · f fleet · m mission · c chats · ? help")
	}
	if l := m.shell.top(); l != nil {
		hint = i18n.T("↑/↓ scroll · Esc close")
		if l.kind == layerInspector && m.layerChat(l.key) != "" {
			hint = i18n.T("Enter chat · ↑/↓ scroll · Esc close")
		}
		if len(m.layerButtons(*l)) > 0 {
			hint = i18n.T("Tab buttons · Enter press · ↑/↓ scroll · Esc close")
		}
		if l.kind == layerActivity {
			hint = i18n.T("↑/↓ move · Enter details · End newest · Esc close")
		}
		if l.kind == layerGit {
			hint = i18n.T("↑/↓ move · Enter open · r refresh · Esc close")
		}
		if l.kind == layerEvidence {
			hint = i18n.T("↑/↓ move · Tab next part · Enter open · r refresh · Esc close")
		}
		if l.evt != nil && l.evt.run.Log {
			hint = i18n.T("Tab result or raw output · ↑/↓ scroll · Esc close")
		}
		if l.kind == layerPanel {
			hint = i18n.T("Tab buttons · Enter press · ↑/↓ scroll · Esc close")
			if m.writing() != nil {
				hint = i18n.T("type the reason · Enter to the Send button · Esc back")
			}
		}
	}
	if m.shell.notice != "" {
		hint = m.shell.notice
	}
	return styleStatus.Render(sized(" "+hint, m.width))
}

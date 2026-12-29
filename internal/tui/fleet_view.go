package tui

import (
	"maps"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// The Fleet view: every moon, and under it the work it answers for.

// treeRow is a line of the fleet. Headings are at depth 0 and have no key.
type treeRow struct {
	shellRow
	depth int
}

// fleetRows is the view's lines, and the keys of those the filter found.
func (m *Model) fleetRows(st mission.State) (rows []shellRow, found []string) {
	if st.Records == mission.Stale {
		rows = append(rows, shellRow{text: toned(toneUnknown, toneUnknown.mark()+" "+i18n.Sprintf("Goals may be out of date (%s)", m.agoText(st.ReadAt)))})
	}
	if st.Goals.Known == mission.Unknown { // the filter keeps this: what it can't find may still be there
		text := i18n.T("Goals: unknown")
		if st.Goals.Err != "" {
			text += " · " + nameText(st.Goals.Err)
		}
		rows = append(rows, shellRow{text: toned(toneUnknown, toneUnknown.mark()+" "+text)})
	}
	words := strings.Fields(strings.ToLower(m.shell.query()))
	if len(words) == 0 {
		rows = append(rows, shellRow{text: toned(toneIdle, i18n.T("Provider and model: as set, not checked."))})
	}
	tree := m.fleetTree(st)
	if len(words) > 0 {
		tree, found = filterTree(tree, words)
		if len(found) == 0 {
			rows = append(rows, shellRow{text: toned(toneIdle, i18n.T("Nothing listed here matches."))})
		}
	}
	for _, r := range tree {
		if r.depth == 0 && len(rows) > 0 {
			rows = append(rows, shellRow{})
		}
		r.text = strings.Repeat("  ", max(r.depth-1, 0)) + r.text
		rows = append(rows, r.shellRow)
	}
	if n := len(st.Finished); n > 0 && len(words) == 0 {
		rows = append(rows, shellRow{}, shellRow{text: toned(toneIdle, i18n.Sprintf("Finished tasks not shown: %d", n))})
	}
	return rows, found
}

func (m *Model) fleetTree(st mission.State) []treeRow {
	var out []treeRow
	add := func(depth int, key, text string) {
		out = append(out, treeRow{shellRow{key: key, text: text}, depth})
	}
	mark := func(a mission.Agent) { // the row just added
		if a.Waiting > 0 {
			out[len(out)-1].fill = m.waitFill()
		}
	}
	head := func(s string) { add(0, "", styleHeading.Render(s)) }
	var tasks func(depth int, list []mission.TaskNode, parent bool)
	tasks = func(depth int, list []mission.TaskNode, parent bool) {
		for _, t := range list {
			text := taskText(t.Agent)
			if from := parentText(t.Agent); parent && from == i18n.T("unknown") {
				text += " · " + i18n.T("delegated by: unknown")
			} else if parent {
				text += " · " + from
			}
			add(depth, keyAgent+t.ID, text)
			mark(t.Agent)
			tasks(depth+1, t.Fixes, true)
		}
	}
	var goals func(depth int, list []mission.GoalNode, owner string)
	goals = func(depth int, list []mission.GoalNode, owner string) {
		for _, g := range list {
			text := stateLine(g.Status) + " · " + nameText(g.Request)
			if g.Orchestrator != owner { // a sub-goal another one leads
				text += " · " + nameText(g.Orchestrator)
			}
			add(depth, keyGoal+g.ID, text+" · "+stepsText(g.GoalView))
			tasks(depth+1, g.Tasks, false)
			goals(depth+1, g.Goals, g.Orchestrator)
		}
	}

	fleet := st.Fleet()
	open := map[string]int{}
	for _, a := range st.Active {
		open[a.Template]++
	}
	moons := func(title string, list []mission.Agent) {
		if len(list) == 0 {
			return
		}
		head(title)
		for _, a := range list {
			text := statusLine(a.Status) + " · " + nameText(a.ID)
			if s := waitText(a); s != "" {
				text += " · " + s
			}
			text += " · " + setText(a)
			if n := open[a.ID]; n > 0 {
				text += " · " + i18n.Sprintf("open tasks: %d", n)
			}
			add(1, keyAgent+a.ID, text)
			mark(a)
			goals(2, fleet.Goals[a.ID], a.ID)
		}
	}
	moons(i18n.T("Orchestrators"), st.Orchestrators)
	var gone []string // nobody here leads their goals
	for _, name := range slices.Sorted(maps.Keys(fleet.Goals)) {
		if _, ok := st.Agent(name); !ok {
			gone = append(gone, name)
		}
	}
	if len(gone) > 0 {
		head(i18n.T("Goals whose orchestrator isn't here"))
		for _, name := range gone {
			goals(1, fleet.Goals[name], "")
		}
	}
	if len(fleet.Yours) > 0 {
		head(i18n.T("Your tasks"))
		tasks(1, fleet.Yours, false)
	}
	if len(fleet.Others) > 0 {
		head(i18n.T("Other tasks"))
		tasks(1, fleet.Others, true)
	}
	moons(i18n.T("Moons"), st.Templates)
	moons(i18n.T("Watchers"), st.Watchers)

	title := false
	for _, d := range st.Decisions {
		if d.Kind != mission.DecideMoon {
			continue
		}
		if !title {
			title = true
			head(i18n.T("Proposed, not created"))
		}
		out = append(out, treeRow{shellRow{key: keyDecision + d.ID, fill: m.waitFill(),
			text: toned(toneDecision, toneDecision.mark()+" "+i18n.T("waits for your answer")) + " · " + nameText(d.About) + " · " + i18n.Sprintf("proposed by %s", nameText(d.Actor))}, 1})
	}
	return out
}

// taskText is a task's status, ID, moon and activity.
func taskText(a mission.Agent) string {
	text := statusLine(a.Status) + " · " + nameText(a.ID)
	if s := waitText(a); s != "" {
		text += " · " + s
	}
	text += " · " + nameText(a.Template)
	if a.Activity.Kind != mission.ActivityQuestion { // the status says that
		if s := activityText(a.Activity); s != "" {
			text += " · " + s
		}
	}
	return text
}

// setText is the provider and model a moon's file sets.
func setText(a mission.Agent) string {
	if a.Model == "" {
		return nameText(a.Provider)
	}
	return nameText(a.Provider) + " " + nameText(a.Model)
}

// filterTree keeps the rows that have every word, with the rows above them
// that say where they belong.
func filterTree(rows []treeRow, words []string) (out []treeRow, found []string) {
	need := 0 // rows less deep than this lead to one that is kept
	for _, r := range slices.Backward(rows) {
		text := strings.ToLower(ansi.Strip(r.text))
		hit := r.key != "" && !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(text, w) })
		if hit {
			found = append(found, r.key)
		}
		if hit || r.depth < need {
			out = append(out, r)
			need = r.depth
		}
	}
	slices.Reverse(out)
	slices.Reverse(found)
	return out, found
}

// maxFilter bounds the filter's text.
const maxFilter = 60

// query is the filter's text; "" when it is closed.
func (s *shell) query() string {
	if !s.filtering {
		return ""
	}
	return s.filter
}

// typing reports whether text goes to the filter: something open on top has
// the keys itself.
func (m *Model) typing() bool {
	return m.inMission() && m.shell.fleet && m.shell.filtering && m.shell.top() == nil
}

// filterKey handles a key of the open filter; false leaves it to the shell,
// so moving, Enter and Tab work as they do without it.
func (m *Model) filterKey(k string, msg tea.KeyPressMsg) bool {
	s := &m.shell
	switch {
	case k == "esc":
		s.filtering, s.filter = false, ""
	case k == "backspace":
		if r := []rune(s.filter); len(r) > 0 {
			m.setFilter(string(r[:len(r)-1]))
		}
	case msg.Text != "":
		m.setFilter(s.filter + msg.Text)
	default:
		return false
	}
	return true
}

// setFilter changes the text and selects the first row it finds.
func (m *Model) setFilter(text string) {
	s := &m.shell
	r := []rune(strings.Join(strings.FieldsFunc(cleanText(text), func(r rune) bool { return r == '\n' || r == '\r' || r == '\t' }), " "))
	s.filter = string(r[:min(len(r), maxFilter)])
	if _, found := m.fleetRows(m.missionState()); len(found) > 0 {
		s.fleetKey, s.fleetTop = found[0], 0
	}
}

// fleetTitle is the pane's title, which is where the filter is typed.
func (m *Model) fleetTitle(found int) string {
	s := &m.shell
	if !s.filtering {
		return i18n.T("Fleet")
	}
	text := s.filter
	if w := ansi.StringWidth(text); w > 24 { // its end is what is being typed
		text = "…" + ansi.TruncateLeft(text, w-23, "")
	}
	title := i18n.Sprintf("Filter: %s", text+"▍")
	if strings.TrimSpace(s.filter) != "" {
		title += " · " + i18n.Sprintf("found: %d", found)
	}
	return title
}

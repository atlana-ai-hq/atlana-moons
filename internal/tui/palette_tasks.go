package tui

import (
	"slices"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// taskWords are the commands that take a task first, and which tasks each
// one can work on. nil means those whose merge waits for an answer.
var taskWords = map[string]func(status string) bool{
	"approve": nil,
	"reject":  nil,
	"resolve": nil,
	"cancel":  func(s string) bool { return s != "approved" && s != "cancelled" },
	"discard": func(s string) bool { return s == "cancelled" },
	"resume":  func(s string) bool { return s == "paused" || s == "failed" },
}

// taskWord splits "/approve t_12" into the command and the ID being typed;
// ok is false for anything else, such as a command's second argument.
func taskWord(v string) (cmd, id string, ok bool) {
	cmd, id, ok = strings.Cut(strings.TrimPrefix(v, "/"), " ")
	if _, takes := taskWords[cmd]; !ok || !takes || !strings.HasPrefix(v, "/") || strings.ContainsAny(id, " \n") {
		return "", "", false
	}
	return cmd, strings.TrimPrefix(id, "@"), true
}

// taskChoices are the tasks the prompt's command can take and whose ID starts
// as typed: the open chat's first, then the newest.
func (m *Model) taskChoices(v string) []string {
	cmd, typed, ok := taskWord(v)
	if _, group := m.currentGroup(); !ok || m.tasks == nil || (group && cmd == "resume") {
		return nil
	}
	var out []string
	for _, mo := range m.moons {
		t, ok := mo.(taskRun)
		if !ok || !strings.HasPrefix(mo.Name(), typed) {
			continue
		}
		fits := taskWords[cmd]
		if fits == nil && slices.ContainsFunc(m.merges, func(w waiting) bool { return w.id == mo.Name() }) || fits != nil && fits(t.TaskStatus()) {
			out = append(out, mo.Name())
		}
	}
	slices.SortStableFunc(out, func(a, b string) int {
		if cur := m.currentName(); a == cur || b == cur {
			if a == cur {
				return -1
			}
			return 1
		}
		return FactsOf(m.byName(b)).Created.Compare(FactsOf(m.byName(a)).Created)
	})
	return out
}

// taskListKey handles keys while the list shows tasks. It only ever fills the
// prompt: Enter on a chosen task writes its ID, and another Enter runs the
// command. With nothing chosen, Enter runs what was typed.
func (m *Model) taskListKey(k string, list []string) bool {
	_, typed, _ := taskWord(m.ta.Value())
	switch k {
	case "up":
		m.pal.sel = max(m.pal.sel-1, 0)
	case "down":
		m.pal.sel = min(m.pal.sel+1, len(list)-1)
	case "esc":
		m.pal.open, m.pal.dismissed = false, m.ta.Value()
	case "tab":
		m.fillTask(list[max(m.pal.sel, 0)])
	case "enter":
		if m.pal.sel < 0 || list[m.pal.sel] == typed {
			return false
		}
		m.fillTask(list[m.pal.sel])
	default:
		return false
	}
	m.refresh()
	return true
}

func (m *Model) fillTask(id string) {
	cmd, _, _ := taskWord(m.ta.Value())
	m.ta.SetValue("/" + cmd + " " + id + " ")
	m.ta.MoveToEnd()
	m.pal.open = false
}

func (m *Model) taskListLines(list []string, w int) []string {
	rows := make([]string, len(list))
	for i, id := range list {
		mo := m.byName(id)
		parts := []string{id}
		if s := nameText(FactsOf(mo).Request); s != "" {
			parts = append(parts, s) // before the rest: a narrow list cuts the end
		}
		rows[i] = strings.Join(append(parts, nameText(m.taskOf(id)), taskStatus(mo.(taskRun))), " · ")
	}
	return append(pickerRows(rows, m.pal.sel, false, nil, w), styleNote.Render(fit(i18n.T("↑/↓ choose · Tab or Enter fill in the ID · Esc close"), w)))
}

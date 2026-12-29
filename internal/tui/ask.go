package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// A permission or script question opens on its own, often while the person
// is typing. So it never takes a typed letter as its answer: it shows over
// the chat, Tab moves the keys to it, and only then do y and n answer.

// question is a permission or script request the open chat shows.
type question struct {
	id     any      // the request itself; tells one question from the next
	lines  []string // drawn over the chat until it has the keys
	modal  []string // drawn in place of the prompt once it has them
	answer func(allow bool) tea.Cmd
}

// question is the oldest request of the open chat; nil when none waits.
func (m *Model) question() *question {
	w := m.vp.Width()
	if i := m.active(); i >= 0 {
		a := m.queue[i]
		head := []string{
			styleApprove.Render(fit(i18n.Sprintf("Allow %s?", toolLabel(a.perm.Tool)), w)),
			fit(strings.Join(strings.Fields(cleanText(a.perm.Summary)), " "), w),
		}
		n := m.pendingFor(a.moon)
		return &question{
			id:     a.perm,
			lines:  append(head[:2:2], styleNote.Render(fit(i18n.Sprintf("Tab to answer · %d waiting", n), w))),
			modal:  append(head[:2:2], fit(i18n.Sprintf("[y] allow · [n] deny · Esc back · %d waiting", n), w)),
			answer: func(allow bool) tea.Cmd { m.answer(i, allow); return nil },
		}
	}
	p := m.us6.pending
	if p == nil || !m.showsScript(p) {
		return nil
	}
	lines := strings.Split(ansi.Wrap(cleanText(approvalQuestion(p.Request)), max(w-1, 1), ""), "\n")
	if h := max(m.vp.Height(), 2); len(lines) > h { // the chat has it whole
		lines = append(lines[:h-1:h-1], i18n.T("… the whole question is in the chat · Tab to answer"))
	}
	for i := range lines {
		lines[i] = styleApprove.Render(fit(lines[i], w))
	}
	return &question{
		id:     p,
		lines:  lines,
		modal:  []string{styleApprove.Render(fit(i18n.T("Your answer?"), w)), fit(i18n.T("[y] yes · [n] no · Esc back"), w)},
		answer: m.answerScript,
	}
}

// showsScript reports whether the open chat shows p: its moon's chat, or any
// chat when that moon has none.
func (m *Model) showsScript(p *ScriptApprovalMsg) bool {
	return p.Request.Moon == m.currentName() || m.byName(p.Request.Moon) == nil
}

// asked is the question that has the keys; nil when the prompt has them. A
// question loses them once it is answered, withdrawn or out of view.
func (m *Model) asked() *question {
	if m.askFocus == nil {
		return nil
	}
	if q := m.question(); q != nil && q.id == m.askFocus {
		return q
	}
	m.askFocus = nil
	return nil
}

// questionShown reports whether the question is on screen: the wizard and
// the / list draw in the same place.
func (m *Model) questionShown() bool {
	return m.wiz == nil && !m.pal.open && m.pal.asking == nil
}

// questionKey handles Tab on a waiting question and, once it has the keys, y
// or a (yes), n or d (no) and Esc (back to the prompt). Other typing is
// ignored then; switching moons, scrolling and Ctrl+C still work.
func (m *Model) questionKey(k string) (tea.Cmd, bool) {
	q := m.asked()
	if q == nil {
		if k != "tab" || !m.questionShown() {
			return nil, false
		}
		if q = m.question(); q == nil {
			return nil, false
		}
		m.askFocus = q.id
		return nil, true
	}
	switch k {
	case "y", "Y", "a", "n", "N", "d":
		m.askFocus = nil // the next question asks for Tab again
		return q.answer(k == "y" || k == "Y" || k == "a"), true
	case "esc":
		m.askFocus = nil
		return nil, true
	case "ctrl+c", "ctrl+n", "ctrl+down", "ctrl+p", "ctrl+up", "alt+left", "alt+right", "pgup", "pgdown", "ctrl+u", "ctrl+d":
		return nil, false
	}
	return nil, true
}

// promptView is the prompt, or the question that has the keys in its place.
func (m *Model) promptView() string {
	q := m.asked()
	if q == nil {
		return m.ta.View()
	}
	h := max(m.ta.Height(), 3)
	lines := append(q.modal[:len(q.modal):len(q.modal)], make([]string, h)...)
	return strings.Join(lines[:h], "\n")
}

package tui

import (
	tea "charm.land/bubbletea/v2"
)

// maxHistory is how many sent prompts ↑ can bring back.
const maxHistory = 100

// history is the prompts sent in this session, oldest first, shared by
// every moon, channel and group (like a shell). pos is the entry shown, or
// len(items) while editing a new prompt; draft keeps that new prompt.
type history struct {
	items []string
	pos   int
	draft string
}

// remember adds a sent prompt and resets browsing.
func (h *history) remember(text string) {
	if n := len(h.items); text != "" && (n == 0 || h.items[n-1] != text) {
		h.items = append(h.items, text)
		if len(h.items) > maxHistory {
			h.items = h.items[len(h.items)-maxHistory:]
		}
	}
	h.pos, h.draft = len(h.items), ""
}

// historyKey handles ↑ and ↓ in the prompt: ↑ on the first line shows the
// previous prompt, ↓ on the last line the next one, and past the newest
// the prompt being written comes back. Elsewhere they move the cursor.
func (m *Model) historyKey(k string) bool {
	h := &m.hist
	switch k {
	case "up":
		if m.ta.Line() > 0 || h.pos == 0 || len(h.items) == 0 {
			return false
		}
		if h.pos == len(h.items) {
			h.draft = m.ta.Value()
		}
		h.pos--
		m.ta.SetValue(h.items[h.pos])
		m.ta.MoveToBegin() // so ↑ again keeps going back
		return true
	case "down":
		if m.ta.Line() < m.ta.LineCount()-1 || h.pos >= len(h.items) {
			return false
		}
		h.pos++
		if h.pos == len(h.items) {
			m.ta.SetValue(h.draft)
		} else {
			m.ta.SetValue(h.items[h.pos])
		}
		m.ta.MoveToEnd()
		return true
	}
	return false
}

// switchKey handles ← and →: they switch moons, channels and groups when
// the prompt is empty (otherwise they move the cursor). Alt+← and Alt+→
// always switch.
func (m *Model) switchKey(k string) bool {
	step := 0
	switch k {
	case "alt+left":
		step = -1
	case "alt+right":
		step = 1
	case "left", "right":
		if m.ta.Value() != "" {
			return false
		}
		step = map[string]int{"left": -1, "right": 1}[k]
	default:
		return false
	}
	m.selectMoon(m.sel + step)
	return true
}

// sidebarItem maps a screen row in the sidebar to a selection index, or -1.
// It follows the layout of sidebar(): the border, the "Moons" heading, two
// lines per moon, then a blank line and a heading before the channels and
// before the groups, one line each.
func (m *Model) sidebarItem(y int) int {
	row := y - 1 // the top border
	if row < 1 {
		return -1
	}
	row-- // "Moons"
	if row < 2*len(m.moons) {
		return row / 2
	}
	row -= 2 * len(m.moons)
	base := len(m.moons)
	for _, n := range []int{len(m.channels), len(m.groupIDs)} {
		if n == 0 {
			continue
		}
		row -= 2 // blank line and heading
		if row >= 0 && row < n {
			return base + row
		}
		if row < 0 {
			return -1
		}
		row -= n
		base += n
	}
	return -1
}

// onClick selects the moon, channel or group clicked in the sidebar.
func (m *Model) onClick(msg tea.MouseClickMsg) bool {
	if msg.Button != tea.MouseLeft || msg.X >= sidebarWidth+2 {
		return false
	}
	i := m.sidebarItem(msg.Y)
	if i < 0 || i >= len(m.moons)+len(m.channels)+len(m.groupIDs) {
		return false
	}
	m.selectMoon(i)
	return true
}

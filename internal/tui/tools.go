package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// approval is a permission request waiting for the user. Requests queue per
// moon; the modal shows the oldest request of the selected moon, and other
// moons show a badge in the sidebar. There is no timeout.
type approval struct {
	moon string
	perm *provider.Permission
}

// ApprovalRequestMsg is the tech spec's TUI message for a permission request.
// The app sends moon.EventPermission inside MoonEventMsg; this alias of the
// same data is accepted too.
type ApprovalRequestMsg struct {
	Moon       string
	Permission *provider.Permission
}

const (
	maxToolInput  = 120 // characters of a tool call's arguments in the chat
	maxToolLines  = 8   // lines of a tool result in the chat
	maxToolResult = 600 // characters of a tool result in the chat
)

var (
	styleTool      = lipgloss.NewStyle().Foreground(colorThird)
	styleToolOut   = lipgloss.NewStyle().Foreground(colorMuted)
	styleApprove   = lipgloss.NewStyle().Bold(true).Foreground(colorWarn)
	styleBadge     = lipgloss.NewStyle().Bold(true).Foreground(colorWarn)
	styleToolError = lipgloss.NewStyle().Foreground(colorBad)
)

// toolLabel shows "mcp__server__tool" as "server/tool".
func toolLabel(name string) string {
	name = cleanText(name)
	if rest, ok := strings.CutPrefix(name, "mcp__"); ok {
		if srv, tool, ok := strings.Cut(rest, "__"); ok {
			return srv + "/" + tool
		}
		return rest
	}
	return name
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// summary is a one-line preview of a tool's arguments.
func summary(input string) string {
	s := strings.Join(strings.Fields(cleanText(input)), " ")
	if s == "{}" || s == "null" {
		return ""
	}
	return clip(s, maxToolInput)
}

// preview is the first lines of a tool result.
func preview(out string) string {
	out = strings.TrimRight(cleanText(out), "\n")
	lines := strings.Split(out, "\n")
	more := 0
	if len(lines) > maxToolLines {
		more = len(lines) - maxToolLines
		lines = lines[:maxToolLines]
	}
	s := clip(strings.Join(lines, "\n"), maxToolResult)
	if more > 0 {
		s += "\n" + i18n.Sprintf("… %d more lines", more)
	}
	return s
}

func renderTool(e entry, w int) string {
	t := e.tool
	if t == nil {
		return ""
	}
	wrap := lipgloss.NewStyle().Width(w)
	if e.role == roleToolCall {
		line := "⚙ " + toolLabel(t.Name)
		if s := summary(t.Input); s != "" {
			line += " " + s
		}
		return styleTool.Render(wrap.Render(line))
	}
	head := "↳ " + i18n.Sprintf("%s result", toolLabel(t.Name))
	body := preview(t.Output)
	if t.IsError {
		return styleToolError.Render(wrap.Render(head + " " + i18n.T("(error)") + "\n" + body))
	}
	if body == "" {
		body = i18n.T("(no output)")
	}
	return styleToolOut.Render(wrap.Render(head + "\n" + body))
}

// onToolEvent handles tool calls, results and permission requests of a moon.
func (m *Model) onToolEvent(c *chat, e moon.Event) {
	switch e.Kind {
	case moon.EventToolCall, moon.EventToolResult:
		if e.Tool == nil {
			return
		}
		// Keep the order: text streamed before the call is shown above it.
		if s := c.streaming.String(); strings.TrimSpace(s) != "" {
			c.entries = append(c.entries, entry{role: roleMoon, text: s})
		}
		c.flushed += c.streaming.Len()
		c.streaming.Reset()
		r := roleToolCall
		if e.Kind == moon.EventToolResult {
			r = roleToolResult
		}
		c.entries = append(c.entries, entry{role: r, tool: e.Tool})
	case moon.EventPermission:
		if e.Perm != nil {
			m.queue = append(m.queue, approval{moon: e.Moon, perm: e.Perm})
		}
	}
}

// active is the request the modal shows: the oldest one of the selected moon.
func (m *Model) active() int {
	name := m.currentName()
	for i, a := range m.queue {
		if a.moon == name {
			return i
		}
	}
	return -1
}

func (m *Model) pendingFor(name string) int {
	n := 0
	for _, a := range m.queue {
		if a.moon == name {
			n++
		}
	}
	return n
}

// badge marks a moon that waits for approvals.
func (m *Model) badge(name string) string {
	if n := m.pendingFor(name); n > 0 {
		return " " + styleBadge.Render(fmt.Sprintf("!%d", n))
	}
	return ""
}

func (m *Model) answer(i int, allow bool) {
	a := m.queue[i]
	m.queue = append(m.queue[:i], m.queue[i+1:]...)
	if a.perm.Reply != nil {
		a.perm.Reply(allow)
	}
	verdict := i18n.Sprintf("denied %s", toolLabel(a.perm.Tool))
	if allow {
		verdict = i18n.Sprintf("allowed %s", toolLabel(a.perm.Tool))
	}
	m.note(a.moon, roleNote, verdict)
}

// approvalKey answers the modal: y or a allows, n or d denies. While the
// modal is open, other typing is ignored so it can't reach the prompt;
// switching moons, scrolling, Esc and Ctrl+C still work.
func (m *Model) approvalKey(msg tea.KeyPressMsg) bool {
	i := m.active()
	if i < 0 {
		return false
	}
	switch msg.String() {
	case "y", "a":
		m.answer(i, true)
		return true
	case "n", "d":
		m.answer(i, false)
		return true
	case "ctrl+c", "esc", "ctrl+n", "ctrl+down", "ctrl+p", "ctrl+up", "pgup", "pgdown", "ctrl+u", "ctrl+d":
		return false
	}
	return true
}

// dropApprovals forgets a moon's requests once its turn is over.
func (m *Model) dropApprovals(name string) {
	q := m.queue[:0]
	for _, a := range m.queue {
		if a.moon != name {
			q = append(q, a)
		}
	}
	m.queue = q
}

// denyAll answers every open request with deny (on quit).
func (m *Model) denyAll() {
	for _, a := range m.queue {
		if a.perm.Reply != nil {
			a.perm.Reply(false)
		}
	}
	m.queue = nil
}

// promptView is the prompt, or the approval modal in its place.
func (m *Model) promptView() string {
	i := m.active()
	if i < 0 {
		return m.ta.View()
	}
	a := m.queue[i]
	w := m.vp.Width()
	lines := []string{
		styleApprove.Render(clip(i18n.Sprintf("Allow %s?", toolLabel(a.perm.Tool)), w)),
		clip(strings.Join(strings.Fields(cleanText(a.perm.Summary)), " "), w),
		clip(i18n.Sprintf("[y] allow · [n] deny · %d waiting", m.pendingFor(a.moon)), w),
	}
	for len(lines) < m.ta.Height() {
		lines = append(lines, "")
	}
	return strings.Join(lines[:max(m.ta.Height(), 3)], "\n")
}

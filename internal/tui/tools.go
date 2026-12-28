package tui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// approval is a permission request waiting for the user. Requests queue per
// moon; the oldest request of the selected moon shows over its chat (see
// ask.go), and other moons show a badge in the sidebar. There is no timeout.
type approval struct {
	moon string
	perm *provider.Permission
	seq  int // its place among everything that waits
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
		if e.Perm != nil && !ended(e.Perm) {
			m.askSeq++
			m.queue = append(m.queue, approval{moon: e.Moon, perm: e.Perm, seq: m.askSeq})
		}
	}
}

// active is the request the chat shows: the oldest one of the selected moon.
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
	if p := m.us6.pending; p != nil && p.Request.Moon == name {
		n++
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
	// The moon says nothing about it: without this, its quiet time would count
	// from the question, and the tool that runs now would have no name.
	m.follow(moon.Answered(a.moon, "", a.perm.Tool, allow, m.now()))
	verdict := i18n.Sprintf("denied %s", toolLabel(a.perm.Tool))
	if allow {
		verdict = i18n.Sprintf("allowed %s", toolLabel(a.perm.Tool))
	}
	m.note(a.moon, roleNote, verdict)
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

// ended reports whether nobody waits for the answer any more: the call is
// over, or another attached terminal answered.
func ended(p *provider.Permission) bool {
	select {
	case <-p.Done: // nil never ends
		return true
	default:
		return false
	}
}

// dropEnded forgets the requests that ended, so none of them can be answered
// with no effect.
func (m *Model) dropEnded() {
	m.queue = slices.DeleteFunc(m.queue, func(a approval) bool { return ended(a.perm) })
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

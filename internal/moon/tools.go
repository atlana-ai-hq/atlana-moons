package moon

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/tools"
)

// toolSet is the moon's MCP servers and allowed tools for a turn. Only the
// servers in moon.yaml that the operator approved (see scripts.MCPGate) are
// passed, so the provider never starts others; a server left out is named
// in note, which goes into the system prompt so the moon knows. Compaction
// calls get no tools.
func (m *Moon) toolSet(ctx context.Context) (servers []provider.MCPServer, allowed []string, note string) {
	spec := m.spec
	// The memory block adds the scoped Basalto server; it goes through the
	// same approval gate as the servers listed in tools.mcp.
	if mem, ok := spec.MemoryServer(); ok {
		spec.Tools.MCP = append(slices.Clone(spec.Tools.MCP), mem)
	}
	if len(spec.Tools.MCP) == 0 {
		return nil, nil, ""
	}
	var declined []scripts.MCPDeclined
	if m.mcp == nil {
		for _, s := range spec.Tools.MCP {
			declined = append(declined, scripts.MCPDeclined{Server: s.Server, Note: "no approval gate"})
		}
		spec.Tools.MCP = nil
	} else {
		spec.Tools.MCP, declined = m.mcp.Filter(ctx, spec.Tools.MCP)
	}
	var b strings.Builder
	seen := map[string]bool{}
	for _, d := range declined {
		if seen[d.Server] {
			continue
		}
		seen[d.Server] = true
		m.emit(Event{Kind: EventScript, Text: i18n.Sprintf("MCP server %s not started: %s", d.Server, d.Note)})
		if b.Len() == 0 {
			b.WriteString("\n\n## Unavailable tools\n")
		}
		fmt.Fprintf(&b, "- MCP server %q was not started this turn (%s); its tools are unavailable.\n", d.Server, d.Note)
	}
	s := tools.Build(spec)
	return s.Servers, s.Allowed, b.String()
}

// onToolEvent reports tool calls, tool results, provider warnings (such as an
// MCP server that didn't start) and permission requests.
//
// A permission request moves the moon to WaitingApproval until every open
// request is answered. There is no timeout: the moon waits for the user.
// Reply is safe to call more than once and from any goroutine; only the first
// answer counts. It doesn't emit events, so the TUI can call it from Update.
func (m *Moon) onToolEvent(e provider.Event) {
	switch e.Kind {
	case provider.EventToolCall:
		m.emit(Event{Kind: EventToolCall, Tool: e.Tool})
	case provider.EventToolResult:
		m.emit(Event{Kind: EventToolResult, Tool: e.Tool})
	case provider.EventWarning:
		m.emit(Event{Kind: EventWarning, Text: e.Text})
	case provider.EventPermissionRequest:
		if e.Perm == nil {
			return
		}
		orig := e.Perm
		var once sync.Once
		perm := &provider.Permission{Tool: orig.Tool, Summary: orig.Summary, Done: orig.Done}
		perm.Reply = func(allow bool) {
			once.Do(func() {
				m.mu.Lock()
				if m.pending > 0 {
					m.pending--
				}
				if m.pending == 0 && m.state == WaitingApproval {
					m.state = Running
				}
				m.mu.Unlock()
				if orig.Reply != nil {
					orig.Reply(allow)
				}
			})
		}
		m.mu.Lock()
		m.pending++
		m.state = WaitingApproval
		m.mu.Unlock()
		m.emit(Event{Kind: EventState, State: WaitingApproval})
		m.emit(Event{Kind: EventPermission, Perm: perm})
	}
}

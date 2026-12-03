package moon

import (
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/tools"
)

// toolSet is the moon's MCP servers and allowed tools for a turn. Only the
// servers in moon.yaml are passed, so the provider never offers others.
// Compaction calls get no tools.
func (m *Moon) toolSet() ([]provider.MCPServer, []string) {
	s := tools.Build(m.spec)
	return s.Servers, s.Allowed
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

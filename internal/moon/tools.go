package moon

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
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

// RecallBudget is the token budget of recalled memory in a chat-only turn.
const RecallBudget = 800

// runRecall runs `basalto recall` with the memory server's command, scope
// and env; a seam for tests.
var runRecall = func(ctx context.Context, srv provider.MCPServer, message string) (string, error) {
	return runBasalto(ctx, srv, "recall", message, "--max-tokens", fmt.Sprint(RecallBudget))
}

// runBrief runs `basalto brief` in the memory server's scope (US-9); a seam
// for tests.
var runBrief = func(ctx context.Context, srv provider.MCPServer) (string, error) {
	return runBasalto(ctx, srv, "brief", "")
}

// runBasalto runs a basalto subcommand with the memory server's command,
// scope flags and env, in place of "mcp".
func runBasalto(ctx context.Context, srv provider.MCPServer, sub, stdin string, extra ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	args := slices.Clone(srv.Args)
	if len(args) > 0 && args[0] == "mcp" {
		args[0] = sub
	}
	args = append(args, extra...)
	cmd := exec.CommandContext(ctx, srv.Command, args...)
	cmd.Stdin = strings.NewReader(stdin)
	cmd.Env = os.Environ()
	for k, v := range srv.Env {
		cmd.Env = append(cmd.Env, k+"="+v)
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	return strings.TrimSpace(out.String()), err
}

// recallMemory gives a chat-only model its memory: the approved Basalto
// server is taken out of the request (the model couldn't call it) and
// `basalto recall` runs instead, with the user's message; its labeled
// snippets go into the system prompt. A failure never stops the turn.
func (m *Moon) recallMemory(ctx context.Context, servers []provider.MCPServer, allowed []string, input string) ([]provider.MCPServer, []string, string) {
	i := slices.IndexFunc(servers, func(s provider.MCPServer) bool { return s.Name == moonspec.MemoryServerName })
	if i < 0 {
		return servers, allowed, "" // memory off, or not approved
	}
	srv := servers[i]
	servers = slices.Delete(slices.Clone(servers), i, i+1)
	prefix := tools.ServerName(moonspec.MemoryServerName)
	allowed = slices.DeleteFunc(slices.Clone(allowed), func(a string) bool { return a == prefix || strings.HasPrefix(a, prefix+"__") })
	out, err := runRecall(ctx, srv, input)
	if err != nil {
		m.emit(Event{Kind: EventScript, Text: i18n.Sprintf("memory recall failed: %v", err)})
		return servers, allowed, ""
	}
	if out == "" {
		return servers, allowed, ""
	}
	m.emit(Event{Kind: EventScript, Text: i18n.Sprintf("memory: recalled snippets for this turn")})
	return servers, allowed, "\n\n## Recalled memory\nThis model can't call the memory tools, so Moons searched your memory for this message.\n\n" + out
}

// sessionBrief is working memory (basalto US-9): for a moon with shared
// memory, `basalto brief` runs once per session and its output stays in the
// system prompt for every turn of that session. It needs the approved memory
// server (same gate and scope); a failure adds nothing and is retried on the
// next turn. Other memory modes get no brief yet.
func (m *Moon) sessionBrief(ctx context.Context, servers []provider.MCPServer) string {
	if m.spec.Memory == nil || m.spec.Memory.Mode != "shared" {
		return ""
	}
	i := slices.IndexFunc(servers, func(s provider.MCPServer) bool { return s.Name == moonspec.MemoryServerName })
	if i < 0 {
		return ""
	}
	m.mu.Lock()
	session, done, brief := m.session, m.briefSession == m.session && m.briefSession != "", m.brief
	m.mu.Unlock()
	if !done {
		out, err := runBrief(ctx, servers[i])
		if err != nil {
			m.emit(Event{Kind: EventScript, Text: i18n.Sprintf("memory brief failed: %v", err)})
			return ""
		}
		brief = out
		m.mu.Lock()
		m.brief, m.briefSession = out, session
		m.mu.Unlock()
	}
	if brief == "" {
		return ""
	}
	return "\n\n## Brief of recent work\n" + brief
}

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
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/role"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/tools"
)

// toolSet is the moon's MCP servers and allowed tools for a turn. Only the
// servers in moon.yaml that the operator approved (see scripts.MCPGate) are
// passed, so the provider never starts others; a server left out is named
// in note, which goes into the system prompt so the moon knows. Compaction
// calls get no tools.
func (m *Moon) toolSet(ctx context.Context) (servers []provider.MCPServer, allowed []string, note string) {
	spec := m.spec
	var b strings.Builder
	spec.Tools.MCP = m.roleServers(&b)
	// The memory block adds the scoped Basalto server; it goes through the
	// same approval gate as the servers listed in tools.mcp.
	if mem, ok := spec.MemoryServer(); ok {
		spec.Tools.MCP = append(slices.Clone(spec.Tools.MCP), mem)
	}
	if len(spec.Tools.MCP) == 0 {
		return nil, nil, b.String()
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
	spec.Tools.MCP = m.roleAllow(spec.Tools.MCP)
	seen := map[string]bool{}
	for _, d := range declined {
		if seen[d.Server] {
			continue
		}
		seen[d.Server] = true
		m.emit(Event{Kind: EventScript, Text: i18n.Sprintf("MCP server %s not started: %s", d.Server, d.Note)})
		if b.Len() == 0 {
			b.WriteString(unavailable)
		}
		fmt.Fprintf(&b, "- MCP server %q was not started this turn (%s); its tools are unavailable.\n", d.Server, d.Note)
	}
	s := tools.Build(spec)
	return s.Servers, s.Allowed, b.String()
}

// unavailable starts the system prompt's list of missing tools.
const unavailable = "\n\n## Unavailable tools\n"

// roleServers returns the moon's listed servers that its role lets it use,
// before anyone is asked to approve or start them, and notes the others.
// The memory block's server isn't among them.
func (m *Moon) roleServers(b *strings.Builder) []moonspec.MCPServer {
	if !m.role.Enforced {
		return m.spec.Tools.MCP
	}
	limits := provider.LimitsTools(m.drv)
	usable, first := map[string]bool{}, map[string]error{}
	for _, s := range m.spec.Tools.MCP {
		_, err := m.role.Tools(s)
		if s.Server == moonspec.MemoryServerName && m.memoryOn() {
			// Validation refuses this name; never let it pass as the memory.
			_, err = m.role.Tools(moonspec.MCPServer{Server: s.Server})
		}
		if err == nil && !limits {
			err = &role.DeniedError{Message: i18n.Sprintf("a %s moon can't use MCP server %s: its provider can't limit which tools the model calls", m.role.Role, s.Server)}
		}
		if err == nil {
			usable[s.Server] = true
		} else if first[s.Server] == nil {
			first[s.Server] = err
		}
	}
	// A server listed twice is approved as a whole, so it is kept whole here;
	// roleAllow narrows each entry afterwards.
	var out []moonspec.MCPServer
	for _, s := range m.spec.Tools.MCP {
		if usable[s.Server] {
			out = append(out, s)
			continue
		}
		if err := first[s.Server]; err != nil {
			first[s.Server] = nil // once per server
			m.denied(err)
			if b.Len() == 0 {
				b.WriteString(unavailable)
			}
			fmt.Fprintf(b, "- MCP server %q was not started this turn (%v); its tools are unavailable.\n", s.Server, err)
		}
	}
	return out
}

// roleAllow narrows the approved servers to the tools the role allows. It runs
// after the approval, which is about the servers as the file defines them.
func (m *Moon) roleAllow(servers []moonspec.MCPServer) []moonspec.MCPServer {
	if !m.role.Enforced {
		return servers
	}
	var out []moonspec.MCPServer
	for _, s := range servers {
		if s.Server != moonspec.MemoryServerName || !m.memoryOn() {
			allow, err := m.role.Tools(s)
			if err != nil {
				continue // another entry of the same server is usable
			}
			s.Allow = allow
		}
		out = append(out, s)
	}
	return out
}

func (m *Moon) memoryOn() bool {
	_, on := m.spec.MemoryServer()
	return on
}

// checkTool is the role check of a tool the provider asks permission for, by
// its full name ("mcp__<server>__<tool>").
func (m *Moon) checkTool(name string) error {
	if !m.role.Enforced || m.memoryOn() && strings.HasPrefix(name, tools.ToolName(moonspec.MemoryServerName, "")) {
		return nil
	}
	// The name maps to a server and tool of the file; a custom role (US-34)
	// lists them by both. An unknown name is checked against no server.
	var first error
	for _, s := range m.spec.Tools.MCP {
		if t, ok := strings.CutPrefix(name, tools.ToolName(s.Server, "")); ok {
			err := m.role.CheckTool(s, t)
			if err == nil {
				return nil
			}
			if first == nil {
				first = err
			}
		}
	}
	if first != nil {
		return first
	}
	return m.role.CheckTool(moonspec.MCPServer{}, name)
}

// denied shows and logs an action the moon's role refused.
func (m *Moon) denied(err error) {
	m.record(store.RoleSystem, err.Error(), nil)
	m.emit(Event{Kind: EventWarning, Text: err.Error()})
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
		m.watch(watch.Call, i18n.Sprintf("a call to %s", e.Tool.Name), e.Tool.Input)
		m.emit(Event{Kind: EventToolCall, Tool: e.Tool})
	case provider.EventToolResult:
		m.watch(watch.Result, i18n.Sprintf("the result of %s", e.Tool.Name), e.Tool.Output)
		m.emit(Event{Kind: EventToolResult, Tool: e.Tool})
	case provider.EventWarning:
		m.emit(Event{Kind: EventWarning, Text: e.Text})
	case provider.EventPermissionRequest:
		if e.Perm == nil {
			return
		}
		orig := e.Perm
		if err := m.checkTool(orig.Tool); err != nil { // the user isn't asked
			if orig.Reply != nil {
				orig.Reply(false)
			}
			m.denied(err)
			return
		}
		found := m.watchPermission(orig)
		if m.autoAllow != nil && !found && m.role.Worktree != "" && m.paused() == nil {
			summary := orig.Tool
			if orig.Summary != "" {
				summary += ": " + orig.Summary
			}
			if m.autoAllow(summary) {
				if orig.Reply != nil {
					orig.Reply(true)
				}
				m.emit(Event{Kind: EventWarning, Text: i18n.Sprintf("auto-approved: %s %s", "file_change", summary)})
				return
			}
		}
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

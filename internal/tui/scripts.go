package tui

import (
	"context"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// ScriptApprovals bridges moons asking to run a new or changed script and
// the user answering in the TUI. Its Approve method is a scripts.Approver.
type ScriptApprovals struct {
	reqs chan ScriptApprovalMsg
}

// ScriptApprovalMsg asks the user to approve a script; Reply gets the answer.
type ScriptApprovalMsg struct {
	Request scripts.Request
	Reply   chan bool
	// Done closes when nobody waits for the answer any more: the turn was
	// cancelled, or another terminal answered. nil: it always waits.
	Done <-chan struct{}
}

// scriptGoneMsg withdraws a request whose Done closed.
type scriptGoneMsg struct{ p *ScriptApprovalMsg }

func (p *ScriptApprovalMsg) gone() tea.Cmd {
	if p.Done == nil {
		return nil
	}
	return func() tea.Msg {
		<-p.Done
		return scriptGoneMsg{p}
	}
}

// NewScriptApprovals returns an empty bridge.
func NewScriptApprovals() *ScriptApprovals {
	return &ScriptApprovals{reqs: make(chan ScriptApprovalMsg)}
}

// Approve blocks until the user answers or ctx is done.
func (a *ScriptApprovals) Approve(ctx context.Context, req scripts.Request) (bool, error) {
	msg := ScriptApprovalMsg{Request: req, Reply: make(chan bool, 1), Done: ctx.Done()}
	select {
	case a.reqs <- msg:
	case <-ctx.Done():
		return false, ctx.Err()
	}
	select {
	case ok := <-msg.Reply:
		return ok, nil
	case <-ctx.Done():
		return false, ctx.Err()
	}
}

// Requests is the stream of approval requests, for a server that relays
// them to its clients instead of a TUI (US-16).
func (a *ScriptApprovals) Requests() <-chan ScriptApprovalMsg { return a.reqs }

// WithScriptApprovals shows script approval requests and answers them.
func WithScriptApprovals(a *ScriptApprovals) Option { return func(m *Model) { m.us6.approvals = a } }

// us6State is the TUI state added by US-6 (scripts and budget).
type us6State struct {
	approvals *ScriptApprovals
	pending   *ScriptApprovalMsg
	seq       int // pending's place among everything that waits
}

func (m *Model) listenApprovals() tea.Cmd {
	a := m.us6.approvals
	if a == nil {
		return nil
	}
	return func() tea.Msg { return <-a.reqs }
}

// updateUS6 handles US-6 messages; ok is false when msg isn't one.
func (m *Model) updateUS6(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case ScriptApprovalMsg:
		m.askSeq++
		m.us6.pending, m.us6.seq = &msg, m.askSeq
		m.logEvent(logQuestion, msg.Request.Moon)
		m.note(msg.Request.Moon, roleNote, approvalQuestion(msg.Request))
		return msg.gone(), true
	case scriptGoneMsg:
		if m.us6.pending != msg.p {
			return nil, true // answered already
		}
		m.us6.pending = nil
		return m.listenApprovals(), true
	}
	return nil, false
}

// answerScript answers the waiting script request.
func (m *Model) answerScript(ok bool) tea.Cmd {
	p := m.us6.pending
	p.Reply <- ok
	m.us6.pending = nil
	m.note(p.Request.Moon, roleNote, approvalAnswer(p.Request, ok))
	return m.listenApprovals()
}

// approvalQuestion asks about a script, an MCP server or a local endpoint.
func approvalQuestion(r scripts.Request) string {
	switch {
	case r.MCP != nil:
		cmd := mcpCommandLine(r.MCP)
		if r.Changed {
			return i18n.Sprintf("MCP server %s changed since you approved it. Start it (`%s`)? Tab to answer, then y = yes, n = no", r.MCP.Server, cmd)
		}
		return i18n.Sprintf("Start MCP server %s (`%s`)? Tab to answer, then y = yes, n = no", r.MCP.Server, cmd)
	case r.Endpoint != "":
		return i18n.Sprintf("Send this moon's conversation and LOCAL_API_KEY to %s? Tab to answer, then y = yes, n = no", r.Endpoint)
	}
	s := r.Script
	if r.Changed {
		return i18n.Sprintf("Script %s changed since you approved it. Run it (`%s`)? The approval covers the moon folder only, not files outside it. Tab to answer, then y = yes, n = no", s.Name, s.Run)
	}
	return i18n.Sprintf("Run script %s (`%s`)? The approval covers the moon folder only, not files outside it. Tab to answer, then y = yes, n = no", s.Name, s.Run)
}

func approvalAnswer(r scripts.Request, ok bool) string {
	switch {
	case r.MCP != nil && ok:
		return i18n.Sprintf("MCP server %s approved", r.MCP.Server)
	case r.MCP != nil:
		return i18n.Sprintf("MCP server %s declined", r.MCP.Server)
	case r.Endpoint != "" && ok:
		return i18n.Sprintf("endpoint %s approved", r.Endpoint)
	case r.Endpoint != "":
		return i18n.Sprintf("endpoint %s declined", r.Endpoint)
	case ok:
		return i18n.Sprintf("script %s approved", r.Script.Name)
	}
	return i18n.Sprintf("script %s declined", r.Script.Name)
}

// mcpCommandLine shows the command and each arg quoted (so spaces and
// look-alike characters can't hide where one ends), then the env vars:
// values of those that pick or change the program (PATH, NODE_OPTIONS,
// LD_*, DYLD_*, PYTHON*) quoted, names only for the rest.
func mcpCommandLine(r *scripts.MCPRequest) string {
	parts := make([]string, 0, len(r.EnvKeys)+len(r.Args)+1)
	for _, k := range r.EnvKeys {
		if v, ok := r.EnvShown[k]; ok {
			parts = append(parts, k+"="+strconv.Quote(v))
		} else {
			parts = append(parts, k+"=…")
		}
	}
	parts = append(parts, strconv.Quote(r.Command))
	for _, a := range r.Args {
		parts = append(parts, strconv.Quote(a))
	}
	return strings.Join(parts, " ")
}

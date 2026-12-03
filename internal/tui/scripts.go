package tui

import (
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// ScriptApprovals bridges moons asking to run a new or changed script and
// the user answering y/n in the TUI. Its Approve method is a scripts.Approver.
type ScriptApprovals struct {
	reqs chan ScriptApprovalMsg
}

// ScriptApprovalMsg asks the user to approve a script; Reply gets the answer.
type ScriptApprovalMsg struct {
	Request scripts.Request
	Reply   chan bool
}

// NewScriptApprovals returns an empty bridge.
func NewScriptApprovals() *ScriptApprovals {
	return &ScriptApprovals{reqs: make(chan ScriptApprovalMsg)}
}

// Approve blocks until the user answers or ctx is done.
func (a *ScriptApprovals) Approve(ctx context.Context, req scripts.Request) (bool, error) {
	msg := ScriptApprovalMsg{Request: req, Reply: make(chan bool, 1)}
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
}

func (m *Model) listenApprovals() tea.Cmd {
	a := m.us6.approvals
	if a == nil {
		return nil
	}
	return func() tea.Msg { return <-a.reqs }
}

// updateUS6 handles US-6 messages and keys; ok is false when msg isn't one.
func (m *Model) updateUS6(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case ScriptApprovalMsg:
		m.us6.pending = &msg
		s := msg.Request.Script
		q := i18n.Sprintf("Run script %s (`%s`)? y = yes, n = no", s.Name, s.Run)
		if msg.Request.Changed {
			q = i18n.Sprintf("Script %s changed since you approved it. Run it (`%s`)? y = yes, n = no", s.Name, s.Run)
		}
		m.note(msg.Request.Moon, roleNote, q)
		return nil, true
	case tea.KeyPressMsg:
		p := m.us6.pending
		if p == nil {
			return nil, false
		}
		switch msg.String() {
		case "y", "Y", "n", "N", "esc":
			ok := msg.String() == "y" || msg.String() == "Y"
			p.Reply <- ok
			m.us6.pending = nil
			ans := i18n.Sprintf("script %s declined", p.Request.Script.Name)
			if ok {
				ans = i18n.Sprintf("script %s approved", p.Request.Script.Name)
			}
			m.note(p.Request.Moon, roleNote, ans)
			return m.listenApprovals(), true
		}
	}
	return nil, false
}

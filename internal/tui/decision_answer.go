package tui

import (
	"context"
	"slices"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// Answers of the decision panel (docs/adr/0011-decision-panel.md). Each goes
// through the same call as the chat's command, and to the request on screen
// only: by its ID and, for a task, by the commit and the destination shown.

// answeredMsg is what became of an answer sent in the background.
type answeredMsg struct {
	gen  int
	chat string
	gate string // the gate it answered
	text string
	err  error
}

// maxReason bounds a typed reason.
const maxReason = 4000

func newReason() textinput.Model {
	in := textinput.New()
	in.Prompt, in.CharLimit = "", maxReason
	in.Focus()
	return in
}

// answerButtons are the panel's answers to its request.
func (m *Model) answerButtons(p *panel) []button {
	yes, no := button{id: buttonYes, label: i18n.T("Approve")}, button{id: buttonNo, label: i18n.T("Reject")}
	switch p.d.Kind {
	case mission.DecideMerge:
		switch {
		case p.loading && !p.have:
			yes.label, yes.off = i18n.T("Approve (checking)"), true
		case !m.canMerge(p):
			yes.label, yes.off = i18n.T("Approve (blocked)"), true
		}
	case mission.DecideDelegation:
		return []button{yes, {id: buttonRest, label: i18n.T("Approve this and the rest")}, no}
	case mission.DecideMoon:
		if m.newMoon != nil {
			yes.label = i18n.T("Approve in the wizard")
		}
	case mission.DecidePermission:
		yes.label, no.label = i18n.T("Allow once"), i18n.T("Deny")
	case mission.DecideScript:
		yes.label, no.label = i18n.T("Allow until it changes"), i18n.T("Deny")
	}
	return []button{yes, no}
}

// canMerge reports whether the review on screen can be approved: it is of
// what the task offers now, and nothing it found is in the way.
func (m *Model) canMerge(p *panel) bool {
	return p.have && p.review.CanApprove() && p.review.Commit == m.seenCommit(p.d.ID)
}

// needsReason reports whether a rejection of p takes text, which it then
// must have.
func needsReason(p *panel) bool {
	switch p.d.Kind {
	case mission.DecidePermission, mission.DecideScript, mission.DecideGroup:
		return false
	}
	return true
}

// writing is the panel whose reason is being typed; nil when no text goes
// there.
func (m *Model) writing() *panel {
	l := m.shell.top()
	if !m.inMission() || l == nil || l.panel == nil || l.panel.focus != fieldReason || !asks(m.panelButtons(l.panel)) {
		return nil
	}
	return l.panel
}

// reasonKey handles a key of the reason's field; false leaves it to the
// panel. Enter goes to the button and sends nothing.
func (m *Model) reasonKey(p *panel, k string, msg tea.KeyPressMsg) bool {
	switch k {
	case "enter":
		p.focus = buttonSend
	case "esc", "tab", "shift+tab", "up", "down", "pgup", "pgdown", "ctrl+c":
		return false
	default:
		p.reason, _ = p.reason.Update(msg)
	}
	return true
}

// reasonLine draws the field in w cells.
func reasonLine(p *panel, w int) string {
	label := " " + i18n.T("What to change, or why:") + " "
	if p.focus == fieldReason {
		label = "›" + label[1:]
	}
	in := p.reason
	in.SetWidth(max(w-len([]rune(label))-2, 1))
	if p.focus != fieldReason {
		in.Blur()
	}
	return label + in.View()
}

// stopAsking goes back to the request; the text stays for the next time.
func stopAsking(p *panel) { p.asking, p.focus = false, "" }

// pressAnswer is an answer's button.
func (m *Model) pressAnswer(p *panel, id string) {
	p.fail = ""
	reason := strings.TrimSpace(p.reason.Value())
	switch {
	case id == buttonNo && needsReason(p):
		p.asking, p.focus = true, fieldReason
		return
	case id == buttonSend && reason == "":
		p.fail, p.focus = i18n.T("say what to change, or why"), fieldReason
		return
	}
	yes := id == buttonYes || id == buttonRest
	switch p.d.Kind {
	case mission.DecideMerge:
		m.answerMerge(p, yes, reason)
	case mission.DecidePermission:
		if i := slices.IndexFunc(m.queue, func(q approval) bool { return questionID(q.seq) == p.d.ID }); i >= 0 {
			m.closePanel(p)
			m.answer(i, yes)
			m.notice(yes)
		}
	case mission.DecideScript:
		if m.us6.pending != nil && questionID(m.us6.seq) == p.d.ID {
			m.closePanel(p)
			m.after = append(m.after, m.answerScript(yes))
			m.notice(yes)
		}
	case mission.DecideGroup:
		m.answerGroup(p, yes)
	case mission.DecideGate:
		g, ok := m.tasks.(GateAnswerer)
		if !ok {
			p.fail = i18n.T("workflows aren't available in this session")
			return
		}
		d := p.d
		m.sendAnswer(p, func(ctx context.Context) (string, error) {
			return g.AnswerGate(ctx, d.ID, d.Run, d.About, yes, reason)
		})
	default:
		m.answerAsk(p, id, reason)
	}
}

func (m *Model) answerMerge(p *panel, yes bool, reason string) {
	id, v, d := p.d.ID, p.review, m.tasks
	if !yes {
		commit := p.seen
		if p.have {
			commit = v.Commit
		}
		m.sendAnswer(p, func(ctx context.Context) (string, error) {
			return i18n.Sprintf("task %s is back at work with what you said", id), d.Reject(ctx, id, commit, reason)
		})
		return
	}
	r, ok := d.(Reviewer)
	if !ok || !m.canMerge(p) {
		return
	}
	m.sendAnswer(p, func(ctx context.Context) (string, error) {
		res, err := r.ApproveInto(ctx, id, v.Commit, v.Into, "")
		return mergedText(id, res), err
	})
}

func (m *Model) answerGroup(p *panel, yes bool) {
	i := slices.IndexFunc(m.props.queue, func(q pendingProposal) bool { return q.p.ID == p.d.ID })
	if i < 0 {
		return
	}
	pp := m.props.queue[i]
	if !yes {
		m.closePanel(p)
		m.decide(pp, bus.ProposalRejected)
		m.notice(false)
		return
	}
	if _, err := m.openProposal(pp); err != nil {
		p.fail, p.focus = err.Error(), ""
		return
	}
	m.closePanel(p)
	m.notice(true)
}

// notice says at the bottom that an answer was given at once.
func (m *Model) notice(yes bool) {
	m.shell.notice = toneDone.mark() + " " + i18n.T("Rejected")
	if yes {
		m.shell.notice = toneDone.mark() + " " + i18n.T("Approved")
	}
}

// answerAsk answers the orchestrator: a plan, a step or a proposed moon.
func (m *Model) answerAsk(p *panel, id, reason string) {
	i := slices.IndexFunc(m.plans, func(w waitingPlan) bool { return w.ask.ID == p.d.ID })
	if i < 0 {
		return
	}
	a, g := m.plans[i].ask, m.goals
	if m.planEdit == a.ID {
		m.planEdit = ""
	}
	if a.Kind == AskMoon && id == buttonYes && m.newMoon != nil {
		m.closePanel(p)
		m.openChat(a.Moon)
		if err := m.openMoonWizard(a, false); err != nil {
			m.note(a.Moon, roleError, err.Error())
		}
		return
	}
	ans := map[string]string{buttonYes: PlanYes, buttonRest: PlanRest, buttonSend: PlanNo}[id]
	m.sendAnswer(p, func(ctx context.Context) (string, error) {
		return answeredText(a, ans, reason), g.Answer(ctx, a.ID, ans, reason, nil)
	})
}

// sendAnswer runs an answer in the background. Until it is back the panel
// takes no other one.
func (m *Model) sendAnswer(p *panel, do func(context.Context) (string, error)) {
	m.shell.gen++
	p.gen, p.sending, p.sent, p.loading, p.focus, p.top = m.shell.gen, true, true, false, "", 0
	ctx, gen, chat, gate := m.ctx, p.gen, p.d.Chat, ""
	if p.d.Kind == mission.DecideGate {
		gate = p.d.ID
	}
	m.after = append(m.after, func() tea.Msg {
		text, err := do(ctx)
		return answeredMsg{gen: gen, chat: chat, gate: gate, text: text, err: err}
	})
}

// onAnswered closes the panel, or keeps it with what went wrong. A person who
// left it meanwhile gets the news at the bottom and in the chat.
func (m *Model) onAnswered(msg answeredMsg) {
	if m.byName(msg.chat) == nil {
		msg.chat = m.currentName()
	}
	var p *panel
	for _, l := range m.shell.layers {
		if l.panel != nil && l.panel.gen == msg.gen {
			p = l.panel
		}
	}
	defer m.refresh()
	if msg.err == nil {
		m.gateAnswered(msg.gate)
		m.note(msg.chat, roleNote, msg.text)
		m.shell.notice = toneDone.mark() + " " + nameText(msg.text)
		if p != nil {
			m.closePanel(p)
		}
		return
	}
	text := msg.err.Error()
	m.note(msg.chat, roleError, text)
	if p == nil {
		m.shell.notice = toneCritical.mark() + " " + nameText(text)
		return
	}
	p.sending, p.fail = false, text
	if p.d.Kind == mission.DecideMerge && !strings.HasPrefix(text, "merge_conflict") { // a conflict was sent to the task
		stopAsking(p) // look at the new review first; the text stays
		m.checkReview(p)
	}
	if p.asking {
		p.focus = fieldReason
	}
}

// closePanel closes p, whatever is open over it.
func (m *Model) closePanel(p *panel) {
	m.shell.layers = slices.DeleteFunc(m.shell.layers, func(l layer) bool { return l.panel == p })
}

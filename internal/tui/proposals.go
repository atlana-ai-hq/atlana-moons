package tui

import (
	"strconv"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// US-14: moons propose groups; the user approves, edits or rejects each one
// with /approve, /edit or /reject. Nothing opens without the user.

// pendingProposal is a proposal waiting for the user, and its channel.
type pendingProposal struct {
	ch  string
	p   bus.Proposal
	seq int // its place among every waiting approval (US-40)
}

type proposals struct {
	queue   []pendingProposal // oldest first
	editing *pendingProposal  // put in the prompt by /edit, approved when its group opens
	prefill string            // the /open-group line /edit leaves in the prompt
}

func init() {
	commandInfos["approve"] = commandInfo{"approve a plan, merge a finished task, or open the group a moon proposed", []ArgSpec{{"task", ArgText, true}, {"note", ArgText, true}}}
	commandInfos["edit"] = commandInfo{"change a proposed plan or group before approving it", nil}
	commandInfos["reject"] = commandInfo{"send a plan or a finished task back with what to change, or turn down a proposed group", []ArgSpec{{"task", ArgText, true}, {"text", ArgText, true}}}
	registerCommand("approve", "/approve [task] [text]", func(m *Model, args []string) error {
		if id, rest, err := m.namedMerge(args); err != nil {
			return err
		} else if id != "" {
			m.approveTask(id, strings.Join(rest, " "))
			return nil
		}
		if a, ok := m.planTarget(); ok {
			m.approvePlan(a, strings.Join(args, " "))
			return nil
		}
		if id, ok := m.mergeTarget(); ok {
			m.approveTask(id, strings.Join(args, " "))
			return nil
		}
		pp, err := m.nextProposal(args)
		if err != nil {
			return err
		}
		id, err := m.openProposal(pp)
		if err != nil {
			return err
		}
		m.selectGroup(id)
		return nil
	})
	registerCommand("reject", "/reject [task] [text]", func(m *Model, args []string) error {
		if id, rest, err := m.namedMerge(args); err != nil {
			return err
		} else if id != "" {
			return m.rejectTask(id, strings.Join(rest, " "))
		}
		if a, ok := m.planTarget(); ok {
			return m.rejectPlan(a, strings.Join(args, " "))
		}
		if id, ok := m.mergeTarget(); ok {
			return m.rejectTask(id, strings.Join(args, " "))
		}
		pp, err := m.nextProposal(args)
		if err != nil {
			return err
		}
		m.decide(pp, bus.ProposalRejected)
		return nil
	})
	registerCommand("edit", "/edit", func(m *Model, args []string) error {
		if a, ok := m.planTarget(); ok {
			return m.editPlan(a)
		}
		if _, ok := m.mergeTarget(); ok {
			return i18n.New("/edit changes a group proposal; to change a task's work, /reject it with what to change")
		}
		pp, err := m.nextProposal(args)
		if err != nil {
			return err
		}
		m.dropProposal(pp.p.ID)
		m.props.editing = &pp
		at := make([]string, len(pp.p.Members))
		for i, n := range pp.p.Members {
			at[i] = "@" + n
		}
		m.props.prefill = "/open-group " + strings.Join(at, " ") + " " + pp.ch + " " + strconv.Quote(pp.p.Topic)
		return nil
	})
}

// openProposal approves a proposal: its group opens.
func (m *Model) openProposal(pp pendingProposal) (string, error) {
	if m.grp == nil {
		return "", i18n.New("groups aren't available")
	}
	info, err := m.grp.Open(m.ctx, group.Spec{Topic: pp.p.Topic, Members: pp.p.Members, Channel: pp.ch, Limits: m.groupLimits})
	if err != nil {
		return "", err
	}
	m.decide(pp, bus.ProposalApproved)
	m.addGroup(info.ID)
	return info.ID, nil
}

// nextProposal is the oldest proposal waiting for an answer.
func (m *Model) nextProposal(args []string) (pendingProposal, error) {
	if len(m.props.queue) == 0 {
		return pendingProposal{}, i18n.New("nothing to approve")
	}
	if len(args) > 0 {
		return pendingProposal{}, i18n.New("a group proposal takes no text: /approve, /edit or /reject")
	}
	return m.props.queue[0], nil
}

// decide records the answer, takes the proposal off the queue and shows the
// next one.
func (m *Model) decide(pp pendingProposal, status bus.ProposalStatus) {
	m.dropProposal(pp.p.ID)
	p := pp.p
	p.Status = status
	if err := m.bus.Post(pp.ch, bus.ChannelMsg{From: bus.User, Kind: bus.KindGroupProposal, Text: bus.ProposalText(&p), Proposal: &p}); err != nil {
		m.channelNote(pp.ch, roleError, err.Error())
	}
	m.askNextProposal()
}

func (m *Model) dropProposal(id string) {
	for i, q := range m.props.queue {
		if q.p.ID == id {
			m.props.queue = append(m.props.queue[:i:i], m.props.queue[i+1:]...)
			return
		}
	}
}

// onProposal tracks a proposal record from a channel (history or live).
// live is false while loading history, so old ones don't ask again one by one.
func (m *Model) onProposal(ch string, msg bus.ChannelMsg, live bool) {
	p := msg.Proposal
	if p == nil {
		return
	}
	if p.Status != bus.ProposalPending {
		m.dropProposal(p.ID)
		if p.Status == bus.ProposalDropped && live {
			m.channelNote(ch, roleNote, i18n.Sprintf("%s's group proposal %q was dropped: %s", p.From, p.Topic, p.Note))
		}
		return
	}
	for _, q := range m.props.queue {
		if q.p.ID == p.ID {
			return
		}
	}
	m.askSeq++
	m.props.queue = append(m.props.queue, pendingProposal{ch: ch, p: *p, seq: m.askSeq})
	if live && len(m.props.queue) == 1 {
		m.askNextProposal()
	}
}

// askNextProposal shows the oldest waiting proposal as a notice.
func (m *Model) askNextProposal() {
	if len(m.props.queue) == 0 {
		return
	}
	pp := m.props.queue[0]
	at := make([]string, len(pp.p.Members))
	for i, n := range pp.p.Members {
		at[i] = "@" + n
	}
	q := i18n.Sprintf("%s proposes a group on %q with %s. /approve opens it, /edit lets you change it, /reject turns it down.", pp.p.From, pp.p.Topic, strings.Join(at, " "))
	if pp.p.Note != "" {
		q += " (" + pp.p.Note + ")"
	}
	if n := len(m.props.queue) - 1; n > 0 {
		q += " " + i18n.Sprintf("%d more waiting.", n)
	}
	m.channelNote(pp.ch, roleNote, q)
}

// groupOpened approves the proposal /edit put in the prompt, once that
// group opens.
func (m *Model) groupOpened() {
	if pp := m.props.editing; pp != nil {
		m.props.editing = nil
		p := pp.p
		p.Status = bus.ProposalApproved
		if err := m.bus.Post(pp.ch, bus.ChannelMsg{From: bus.User, Kind: bus.KindGroupProposal, Text: bus.ProposalText(&p), Proposal: &p}); err != nil {
			m.channelNote(pp.ch, roleError, err.Error())
		}
		m.askNextProposal()
	}
}

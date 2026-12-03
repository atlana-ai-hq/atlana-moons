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
	ch string
	p  bus.Proposal
}

type proposals struct {
	queue   []pendingProposal // oldest first
	editing *pendingProposal  // put in the prompt by /edit, approved when its group opens
	prefill string            // the /open-group line /edit leaves in the prompt
}

func init() {
	commandInfos["approve"] = commandInfo{"open the group a moon proposed", nil}
	commandInfos["edit"] = commandInfo{"change a proposed group before opening it", nil}
	commandInfos["reject"] = commandInfo{"turn down a proposed group", nil}
	registerCommand("approve", "/approve", func(m *Model, args []string) error {
		pp, err := m.nextProposal(args)
		if err != nil {
			return err
		}
		if m.grp == nil {
			return i18n.New("groups aren't available")
		}
		info, err := m.grp.Open(m.ctx, group.Spec{Topic: pp.p.Topic, Members: pp.p.Members, Channel: pp.ch, Limits: m.groupLimits})
		if err != nil {
			return err
		}
		m.decide(pp, bus.ProposalApproved)
		m.addGroup(info.ID)
		m.selectGroup(info.ID)
		return nil
	})
	registerCommand("reject", "/reject", func(m *Model, args []string) error {
		pp, err := m.nextProposal(args)
		if err != nil {
			return err
		}
		m.decide(pp, bus.ProposalRejected)
		return nil
	})
	registerCommand("edit", "/edit", func(m *Model, args []string) error {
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

// nextProposal is the oldest proposal waiting for an answer.
func (m *Model) nextProposal(args []string) (pendingProposal, error) {
	if len(args) > 0 {
		return pendingProposal{}, usageErr(commands["approve"])
	}
	if len(m.props.queue) == 0 {
		return pendingProposal{}, i18n.New("no group proposal is waiting")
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
	m.props.queue = append(m.props.queue, pendingProposal{ch: ch, p: *p})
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

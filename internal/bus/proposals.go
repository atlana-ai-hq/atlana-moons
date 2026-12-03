package bus

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
)

// DefaultMaxProposals is each moon's group proposals per hour when
// moons.yaml doesn't set groups.max_proposals_per_hour.
const DefaultMaxProposals = 2

// Proposal is a group proposal as stored in a channel record.
type Proposal = store.Proposal

// ProposalStatus is where a proposal stands.
type ProposalStatus = store.ProposalStatus

// Proposal statuses.
const (
	ProposalPending  = store.ProposalPending
	ProposalApproved = store.ProposalApproved
	ProposalRejected = store.ProposalRejected
	ProposalDropped  = store.ProposalDropped
)

// ErrProposalDropped means a proposal was over the rate limit or had too few
// members; it was recorded as dropped.
var ErrProposalDropped = i18n.Sentinel("group proposal dropped")

var proposeLine = regexp.MustCompile(`(?m)^\s*PROPOSE_GROUP\s*:\s*(.+?)\s*\|\s*(.+?)\s*$`)

// ProposalMarker is a group a reply proposes.
type ProposalMarker struct {
	Topic   string
	Members []string
}

// ProposalMarkers returns the `PROPOSE_GROUP: topic | a, b` lines of a reply.
func ProposalMarkers(reply string) []ProposalMarker {
	var out []ProposalMarker
	for _, m := range proposeLine.FindAllStringSubmatch(reply, -1) {
		topic := clipTopic(m[1])
		var members []string
		for _, f := range strings.FieldsFunc(m[2], func(r rune) bool { return r == ',' || r == ' ' }) {
			if f = strings.TrimPrefix(f, "@"); f != "" {
				members = append(members, f)
			}
		}
		if topic != "" {
			out = append(out, ProposalMarker{Topic: topic, Members: members})
		}
	}
	return out
}

func clipTopic(s string) string {
	s = strings.Join(strings.Fields(termtext.Clean(s)), " ")
	s = strings.TrimSpace(strings.Trim(s, `"`))
	if r := []rune(s); len(r) > 120 {
		s = string(r[:120])
	}
	return s
}

// Propose records a group proposal from a moon in one of its channels. The
// proposer is always a member; names that aren't moons, or aren't in the
// channel, are dropped and noted. The proposal is recorded as dropped when
// the moon is over its hourly limit or fewer than two members are left; the
// returned error (ErrProposalDropped) tells the user.
func (b *Bus) Propose(from, topic string, members []string) error {
	chans := b.memberOf(from)
	if len(chans) == 0 {
		return &detailErr{i18n.Sprintf("%s proposed a group but isn't in any channel; the proposal was dropped", from), ErrProposalDropped}
	}
	// The first channel that has every named moon, else the proposer's first.
	ch := chans[0].Name
	b.mu.Lock()
	for _, c := range chans {
		all := true
		for _, n := range members {
			if n != from && b.moons[n] && !b.chans[c.Name].members[n] {
				all = false
			}
		}
		if all {
			ch = c.Name
			break
		}
	}
	keep := []string{from}
	var dropped []string
	for _, n := range members {
		switch {
		case n == from || contains(keep, n):
		case b.moons[n] && b.chans[ch].members[n]:
			keep = append(keep, n)
		default:
			dropped = append(dropped, n)
		}
	}
	now := b.now()
	var recent []time.Time
	for _, t := range b.proposed[from] {
		if now.Sub(t) < time.Hour {
			recent = append(recent, t)
		}
	}
	over := len(recent) >= b.maxProposals
	if !over && len(keep) >= 2 {
		recent = append(recent, now)
	}
	b.proposed[from] = recent
	b.nextID++
	id := "p" + strconv.FormatInt(now.UnixMilli(), 36) + strconv.Itoa(b.nextID)
	limit := b.maxProposals
	b.mu.Unlock()

	p := &Proposal{ID: id, From: from, Topic: topic, Members: keep, Status: ProposalPending}
	var notes []string
	if len(dropped) > 0 {
		notes = append(notes, i18n.Sprintf("not in %s, left out: %s", ch, strings.Join(dropped, ", ")))
	}
	var err error
	switch {
	case over:
		p.Status = ProposalDropped
		notes = append(notes, i18n.Sprintf("over the limit of %d proposals per hour", limit))
		err = &detailErr{i18n.Sprintf("%s's group proposal %q was dropped: over the limit of %d per hour", from, topic, limit), ErrProposalDropped}
	case len(keep) < 2:
		p.Status = ProposalDropped
		notes = append(notes, i18n.T("no other member left"))
		err = &detailErr{i18n.Sprintf("%s's group proposal %q was dropped: no other member is in %s", from, topic, ch), ErrProposalDropped}
	}
	p.Note = strings.Join(notes, "; ")
	if perr := b.Post(ch, ChannelMsg{From: from, Kind: KindGroupProposal, Text: ProposalText(p), Proposal: p}); perr != nil {
		return perr
	}
	return err
}

// restoreProposals counts each moon's proposals from the last hour in the
// channel logs, so restarting doesn't reset the hourly limit. Only a moon's
// own pending records count (dropped ones never did; answers are the user's).
func (b *Bus) restoreProposals() {
	if b.st == nil {
		return
	}
	now := b.now()
	for _, ch := range b.order {
		log, err := b.st.ChannelLog(ch)
		if err != nil {
			continue // History reports it when the channel is read
		}
		for _, r := range log {
			p := r.Proposal
			if r.Kind != KindGroupProposal || p == nil || p.Status != ProposalPending || r.From != p.From {
				continue
			}
			if age := now.Sub(r.TS); age >= 0 && age < time.Hour {
				b.proposed[p.From] = append(b.proposed[p.From], r.TS)
			}
		}
	}
}

// ProposalText is the one-line text stored with a proposal record.
func ProposalText(p *Proposal) string {
	at := make([]string, len(p.Members))
	for i, m := range p.Members {
		at[i] = "@" + m
	}
	s := i18n.Sprintf("group %q with %s (%s)", p.Topic, strings.Join(at, " "), i18n.T(string(p.Status)))
	if p.Note != "" {
		s += " — " + p.Note
	}
	return s
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

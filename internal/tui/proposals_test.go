package tui

import (
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func proposalModel(t *testing.T, dir string) (*Model, *bus.Bus, *group.Manager) {
	t.Helper()
	ts := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	b, err := bus.New(bus.Config{
		Store:    store.New(dir),
		Channels: []moonspec.Channel{{Name: "#frontend"}},
		Moons:    []moonspec.Moon{{Name: "moon-a", Channels: []string{"#frontend"}}, {Name: "moon-b", Channels: []string{"#frontend"}}},
		Now:      func() time.Time { ts = ts.Add(time.Second); return ts },
	})
	if err != nil {
		t.Fatal(err)
	}
	m, g := groupModel(t, &member{name: "moon-a", block: true}, &member{name: "moon-b", block: true})
	WithChannels(b)(m)
	m.loadChannels()
	m.askNextProposal()
	m.selectChannel("#frontend")
	t.Cleanup(func() {
		for _, i := range g.List() {
			_ = g.Close(i.ID, group.ReasonUser)
		}
	})
	return m, b, g
}

// deliver hands the model every live post waiting on its subscriptions.
func deliver(m *Model) {
	for name, sub := range m.subs {
		for {
			select {
			case p := <-sub:
				m.Update(ChannelPostMsg{Channel: name, Msg: p})
				continue
			default:
			}
			break
		}
	}
	m.Update(frameMsg{})
}

func statuses(t *testing.T, b *bus.Bus) []string {
	t.Helper()
	h, _ := b.History("#frontend")
	var out []string
	for _, p := range h {
		if p.Proposal != nil {
			out = append(out, p.Proposal.Topic+"="+string(p.Proposal.Status))
		}
	}
	return out
}

func TestProposalNoticeFrame(t *testing.T) {
	m, b, g := proposalModel(t, t.TempDir())
	if err := b.AfterTurn("moon-a", "PROPOSE_GROUP: logo rollout | moon-b, moon-x"); err != nil {
		t.Fatal(err)
	}
	deliver(m)
	golden.RequireEqual(t, frame(m))
	if len(g.List()) != 0 {
		t.Fatal("a group opened without approval")
	}
}

func TestApproveOpensTheGroup(t *testing.T) {
	m, b, g := proposalModel(t, t.TempDir())
	_ = b.Propose("moon-a", "logo rollout", []string{"moon-b"})
	deliver(m)
	command(m, "/approve")
	deliver(m)
	list := g.List()
	if len(list) != 1 || list[0].Topic != "logo rollout" || strings.Join(list[0].Members, ",") != "moon-a,moon-b" {
		t.Fatalf("%+v", list)
	}
	if got := strings.Join(statuses(t, b), " "); got != "logo rollout=pending logo rollout=approved" {
		t.Errorf("records: %s", got)
	}
	if len(m.props.queue) != 0 {
		t.Error("still waiting")
	}
}

func TestRejectOpensNothing(t *testing.T) {
	m, b, g := proposalModel(t, t.TempDir())
	_ = b.Propose("moon-a", "first", []string{"moon-b"})
	_ = b.Propose("moon-b", "second", []string{"moon-a"})
	deliver(m)
	if len(m.props.queue) != 2 {
		t.Errorf("queue %+v", m.props.queue)
	}
	command(m, "/reject")
	deliver(m)
	if len(g.List()) != 0 {
		t.Fatal("a rejected proposal opened")
	}
	if len(m.props.queue) != 1 || m.props.queue[0].p.Topic != "second" || !strings.Contains(frame(m), `group on "second"`) {
		t.Errorf("next proposal not asked:\n%s", frame(m))
	}
	command(m, "/reject")
	command(m, "/approve")
	if !strings.Contains(frame(m), "no group proposal is waiting") {
		t.Errorf("empty queue:\n%s", frame(m))
	}
}

func TestEditPrefillsOpenGroup(t *testing.T) {
	m, b, g := proposalModel(t, t.TempDir())
	_ = b.Propose("moon-a", "logo rollout", []string{"moon-b"})
	deliver(m)
	command(m, "/edit")
	want := `/open-group @moon-a @moon-b #frontend "logo rollout"`
	if got := m.ta.Value(); got != want {
		t.Fatalf("prompt %q, want %q", got, want)
	}
	if len(g.List()) != 0 {
		t.Fatal("/edit opened the group")
	}
	m.ta.SetValue(`/open-group @moon-a @moon-b #frontend "logo v2 rollout"`)
	m.Update(press("enter"))
	deliver(m)
	if list := g.List(); len(list) != 1 || list[0].Topic != "logo v2 rollout" {
		t.Fatalf("%+v", list)
	}
	if got := strings.Join(statuses(t, b), " "); got != "logo rollout=pending logo rollout=approved" {
		t.Errorf("records: %s", got)
	}
}

func TestProposalsWaitAcrossRuns(t *testing.T) {
	dir := t.TempDir()
	_, b, _ := proposalModel(t, dir)
	_ = b.Propose("moon-a", "kept", []string{"moon-b"})
	_ = b.Propose("moon-a", "answered", []string{"moon-b"})
	m, b2, _ := proposalModel(t, dir) // reopens the same channel log
	_ = b2
	if len(m.props.queue) != 2 || !strings.Contains(frame(m), `group on "kept"`) {
		t.Errorf("pending proposals not restored: %+v\n%s", m.props.queue, frame(m))
	}
}

func TestDroppedProposalIsShown(t *testing.T) {
	m, b, _ := proposalModel(t, t.TempDir())
	for _, topic := range []string{"one", "two", "three"} {
		_ = b.Propose("moon-a", topic, []string{"moon-b"})
	}
	deliver(m)
	if !strings.Contains(frame(m), `"three" was dropped`) || len(m.props.queue) != 2 {
		t.Errorf("%d waiting\n%s", len(m.props.queue), frame(m))
	}
}

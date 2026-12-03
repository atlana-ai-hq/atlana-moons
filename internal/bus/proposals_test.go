package bus

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func proposalBus(t *testing.T, limit int, now *time.Time) *Bus {
	t.Helper()
	b, err := New(Config{
		Store:    store.New(t.TempDir()),
		Channels: []moonspec.Channel{{Name: "#frontend"}, {Name: "#ops"}},
		Moons: []moonspec.Moon{
			{Name: "moon-ui", Channels: []string{"#frontend", "#ops"}},
			{Name: "moon-api", Channels: []string{"#ops"}},
			{Name: "moon-css", Channels: []string{"#frontend"}},
			{Name: "moon-solo"},
		},
		MaxProposalsPerHour: limit,
		Now:                 func() time.Time { return *now },
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func proposalsIn(t *testing.T, b *Bus, ch string) []Proposal {
	t.Helper()
	h, err := b.History(ch)
	if err != nil {
		t.Fatal(err)
	}
	var out []Proposal
	for _, m := range h {
		if m.Kind == KindGroupProposal && m.Proposal != nil {
			out = append(out, *m.Proposal)
		}
	}
	return out
}

func TestProposalMarkers(t *testing.T) {
	got := ProposalMarkers("Let's talk.\nPROPOSE_GROUP: logo rollout | @moon-api, moon-css\n  PROPOSE_GROUP:\"x\"|a b\nPROPOSE_GROUP: no members\n")
	if len(got) != 2 || got[0].Topic != "logo rollout" || strings.Join(got[0].Members, ",") != "moon-api,moon-css" ||
		got[1].Topic != "x" || strings.Join(got[1].Members, ",") != "a,b" {
		t.Errorf("%+v", got)
	}
	if long := ProposalMarkers("PROPOSE_GROUP: " + strings.Repeat("t", 300) + " | a"); len(long[0].Topic) != 120 {
		t.Errorf("topic not clipped: %d", len(long[0].Topic))
	}
}

func TestProposeFromAReply(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	b := proposalBus(t, 0, &now)
	if err := b.AfterTurn("moon-ui", "Done.\nPROPOSE_GROUP: API errors | moon-api, moon-ghost\n"); err != nil {
		t.Fatal(err)
	}
	ps := proposalsIn(t, b, "#ops") // the channel that has moon-api
	if len(ps) != 1 {
		t.Fatalf("%+v", ps)
	}
	p := ps[0]
	if p.From != "moon-ui" || p.Topic != "API errors" || strings.Join(p.Members, ",") != "moon-ui,moon-api" || p.Status != ProposalPending || p.ID == "" {
		t.Errorf("%+v", p)
	}
	if !strings.Contains(p.Note, "moon-ghost") {
		t.Errorf("unknown member not noted: %q", p.Note)
	}
	if len(proposalsIn(t, b, "#frontend")) != 0 {
		t.Error("posted to the wrong channel")
	}
}

func TestProposalNeedsAnotherMember(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	b := proposalBus(t, 0, &now)
	err := b.Propose("moon-css", "alone", []string{"moon-api"}) // not in #frontend
	if !errors.Is(err, ErrProposalDropped) {
		t.Fatalf("%v", err)
	}
	if ps := proposalsIn(t, b, "#frontend"); len(ps) != 1 || ps[0].Status != ProposalDropped {
		t.Errorf("%+v", ps)
	}
	if err := b.Propose("moon-solo", "x", []string{"moon-ui"}); !errors.Is(err, ErrProposalDropped) {
		t.Errorf("a moon in no channel: %v", err)
	}
}

func TestProposalRateLimit(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	b := proposalBus(t, 0, &now) // default 2 per hour
	for i := 0; i < 2; i++ {
		if err := b.Propose("moon-ui", "t", []string{"moon-css"}); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Minute)
	}
	err := b.Propose("moon-ui", "third", []string{"moon-css"})
	if !errors.Is(err, ErrProposalDropped) || !strings.Contains(err.Error(), "limit of 2") {
		t.Fatalf("%v", err)
	}
	ps := proposalsIn(t, b, "#frontend")
	if ps[2].Status != ProposalDropped {
		t.Errorf("%+v", ps[2])
	}
	if err := b.Propose("moon-css", "other moon", []string{"moon-ui"}); err != nil {
		t.Errorf("the limit is per moon: %v", err)
	}
	now = now.Add(time.Hour)
	if err := b.Propose("moon-ui", "later", []string{"moon-css"}); err != nil {
		t.Errorf("an hour later: %v", err)
	}

	one := proposalBus(t, 1, &now)
	_ = one.Propose("moon-ui", "a", []string{"moon-css"})
	if err := one.Propose("moon-ui", "b", []string{"moon-css"}); !errors.Is(err, ErrProposalDropped) {
		t.Errorf("groups.max_proposals_per_hour: 1 ignored: %v", err)
	}
}

func TestMoonsAreToldHowToPropose(t *testing.T) {
	now := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	b := proposalBus(t, 0, &now)
	tc, err := b.Context(context.Background(), "moon-ui")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(tc.System, "PROPOSE_GROUP: <topic> | <moon>, <moon>") {
		t.Errorf("system prompt:\n%s", tc.System)
	}
}

func TestProposalLimitSurvivesARestart(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	cfg := func() Config {
		return Config{
			Store:    store.New(dir),
			Channels: []moonspec.Channel{{Name: "#frontend"}},
			Moons:    []moonspec.Moon{{Name: "moon-ui", Channels: []string{"#frontend"}}, {Name: "moon-css", Channels: []string{"#frontend"}}},
			Now:      func() time.Time { return now },
		}
	}
	b, _ := New(cfg())
	_ = b.Propose("moon-ui", "one", []string{"moon-css"})
	_ = b.Propose("moon-ui", "alone", nil) // dropped: doesn't count
	now = now.Add(time.Minute)
	_ = b.Propose("moon-ui", "two", []string{"moon-css"})

	again, _ := New(cfg()) // restart
	if err := again.Propose("moon-ui", "three", []string{"moon-css"}); !errors.Is(err, ErrProposalDropped) {
		t.Fatalf("the limit reset on restart: %v", err)
	}
	if err := again.Propose("moon-css", "other", []string{"moon-ui"}); err != nil {
		t.Errorf("another moon: %v", err)
	}
	now = now.Add(time.Hour)
	later, _ := New(cfg())
	if err := later.Propose("moon-ui", "four", []string{"moon-css"}); err != nil {
		t.Errorf("an hour later: %v", err)
	}
}

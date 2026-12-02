//go:build live

// Live check of a group between a real Claude moon and a real Grok moon,
// with the users' own CLI logins. It spends a little subscription usage, so
// it only runs with:
//
//	go test -tags live -run TestLiveGroup -v ./internal/cli
package cli

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func TestLiveGroup(t *testing.T) {
	a := &App{Env: Env{LookPath: exec.LookPath, Run: SystemRunner}}
	pick := map[string]provider.Driver{}
	for _, d := range a.drivers() {
		if driverMode(d) == provider.ModeSubscription {
			pick[d.Provider()] = d
		}
	}
	specs := []moonspec.Moon{
		{Name: "moon-ui", Provider: "claude", Model: "haiku", Auth: "subscription", Channels: []string{"#frontend"},
			Goals: moonspec.Goals{Purpose: "Owns the UI quality of a small web app.", Tasks: []string{"Review UI choices"}}},
		{Name: "moon-dev", Provider: "grok", Auth: "subscription", Channels: []string{"#frontend"},
			Goals: moonspec.Goals{Purpose: "Builds the frontend of a small web app.", Tasks: []string{"Keep changes simple"}}},
	}
	members := map[string]group.Member{}
	for _, s := range specs {
		d := pick[s.Provider]
		if d == nil {
			t.Skipf("no %s driver", s.Provider)
		}
		if st, err := d.Check(context.Background()); err != nil || !st.Connected() {
			t.Skipf("%s is not connected: %+v %v", s.Provider, st, err)
		}
		members[s.Name] = group.DriverMember{Spec: s, Driver: d, System: moon.SystemPrompt(s)}
	}

	dir := t.TempDir()
	b, err := bus.New(bus.Config{Store: store.New(dir), Channels: []moonspec.Channel{{Name: "#frontend"}}, Moons: specs})
	if err != nil {
		t.Fatal(err)
	}
	m := &group.Manager{Dir: dir, Members: func(n string) (group.Member, bool) { x, ok := members[n]; return x, ok }}
	m.Summarize = group.DriverSummarizer(func(info group.Info) (group.DriverMember, bool) {
		x, ok := members[info.Members[0]].(group.DriverMember)
		return x, ok
	}, "")
	m.Post = func(ch, id, text string) error {
		return b.Post(ch, bus.ChannelMsg{From: bus.Group, Kind: bus.KindGroupDecision, GroupID: id, Text: text})
	}

	start := time.Now()
	info, err := m.Open(context.Background(), group.Spec{
		Topic:   "Should the settings page of our small web app use tabs or one long scrolling page on mobile? Agree on one.",
		Members: []string{"moon-ui", "moon-dev"}, Channel: "#frontend",
		Limits: group.Limits{MaxTurns: 4, MaxTokens: 200000},
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(6 * time.Minute)
	for {
		got, _ := m.Get(info.ID)
		if got.Status == group.Open && got.AtLimit {
			if err := m.Close(info.ID, group.ReasonUser); err != nil {
				t.Fatal(err)
			}
		}
		if got.Status != group.Open && (got.Summary != "" || got.SummaryError != "") {
			info = got
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("group didn't finish: %+v", got)
		}
		time.Sleep(500 * time.Millisecond)
	}
	for _, tr := range m.Transcript(info.ID) {
		t.Logf("turn %d %s (in %d out %d) err=%q\n%s", tr.Turn, tr.From, tr.Usage.In, tr.Usage.Out, tr.Error, tr.Text)
	}
	t.Logf("status %s reason %s turns %d in %v; usage %+v", info.Status, info.CloseReason, info.Turns, time.Since(start).Round(time.Second), info.Usage)
	t.Logf("summary:\n%s", info.Summary)

	for _, tr := range m.Transcript(info.ID) {
		if tr.Error != "" || strings.TrimSpace(tr.Text) == "" {
			t.Errorf("turn %d by %s failed or was empty: %q", tr.Turn, tr.From, tr.Error)
		}
	}
	if info.SummaryPending {
		t.Fatalf("summary failed: %s", info.SummaryError)
	}
	log, _ := b.History("#frontend")
	if len(log) != 1 || log[0].Kind != bus.KindGroupDecision || log[0].GroupID != info.ID {
		t.Errorf("channel log: %+v", log)
	}
}

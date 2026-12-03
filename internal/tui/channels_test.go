package tui

import (
	"bytes"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func testBus(t *testing.T) *bus.Bus {
	t.Helper()
	ts := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	b, err := bus.New(bus.Config{
		Store:    store.New(t.TempDir()),
		Channels: []moonspec.Channel{{Name: "#frontend", Purpose: "UI work"}, {Name: "#ops"}},
		Moons: []moonspec.Moon{
			{Name: "moon-a-ui", Channels: []string{"#frontend"}},
			{Name: "moon-b-dev"},
		},
		Now: func() time.Time { return ts },
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func channelModel(t *testing.T, b *bus.Bus) *Model {
	t.Helper()
	m := New([]Moon{newFake("moon-a-ui"), newFake("moon-b-dev")}, PlainText(), WithChannels(b))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 20})
	return m
}

func command(m *Model, line string) {
	typeText(m, line)
	m.Update(press("enter"))
}

func TestParseCommand(t *testing.T) {
	tests := []struct {
		in      string
		want    Command
		wantErr bool
	}{
		{in: "/channel #frontend", want: Command{"channel", []string{"#frontend"}}},
		{in: "  /invite   @moon-a  #ops ", want: Command{"invite", []string{"@moon-a", "#ops"}}},
		{in: `/group "refactor the UI" @a @b --max-turns 4`, want: Command{"group", []string{"refactor the UI", "@a", "@b", "--max-turns", "4"}}},
		{in: `/x "say \"hi\""`, want: Command{"x", []string{`say "hi"`}}},
		{in: `/x ""`, want: Command{"x", []string{""}}},
		{in: "/close", want: Command{"close", nil}},
		{in: "/", wantErr: true},
		{in: `/group "open`, wantErr: true},
		{in: "hello", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseCommand(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("err %v", err)
			}
			if tt.wantErr {
				return
			}
			if got.Name != tt.want.Name || strings.Join(got.Args, "|") != strings.Join(tt.want.Args, "|") || len(got.Args) != len(tt.want.Args) {
				t.Errorf("got %#v, want %#v", got, tt.want)
			}
		})
	}
}

func TestChannelFrame(t *testing.T) {
	b := testBus(t)
	_ = b.Post("#frontend", bus.ChannelMsg{From: "moon-a-ui", Kind: bus.KindGoal, Text: "ship the dark theme"})
	m := channelModel(t, b)
	_ = b.Post("#frontend", bus.ChannelMsg{From: "moon-a-ui", Kind: bus.KindSummary, Text: "header overlap fixed"})
	command(m, "/channel #frontend")
	if m.ta.Value() != "" {
		t.Error("a valid command clears the prompt")
	}
	// The live post arrives through the model's own subscription.
	m.Update(ChannelPostMsg{Channel: "#frontend", Msg: <-m.subs["#frontend"]})
	golden.RequireEqual(t, frame(m))
}

func TestChannelInviteFrame(t *testing.T) {
	b := testBus(t)
	m := channelModel(t, b)
	m.SelectChannel("#frontend")
	command(m, "/invite @moon-b-dev #frontend")
	if !b.IsMember("moon-b-dev", "#frontend") {
		t.Fatal("/invite must add the moon to the channel")
	}
	typeText(m, "please review")
	m.Update(press("enter"))
	m.Update(ChannelPostMsg{Channel: "#frontend", Msg: <-m.subs["#frontend"]})
	golden.RequireEqual(t, frame(m))
}

func TestInvalidCommandFrame(t *testing.T) {
	m := channelModel(t, testBus(t))
	a := m.moons[0].(*fakeMoon)
	for _, line := range []string{"/channel frontend", "/invite @ghost #frontend", "/nope"} {
		m.ta.Reset()
		command(m, line)
	}
	if len(a.sent) != 0 {
		t.Errorf("commands must not reach the moon: %v", a.sent)
	}
	if m.ta.Value() != "/nope" {
		t.Errorf("an invalid command stays in the prompt to fix it: %q", m.ta.Value())
	}
	golden.RequireEqual(t, frame(m))
}

func TestChannelErrors(t *testing.T) {
	m := channelModel(t, testBus(t))
	for _, tt := range []struct{ line, want string }{
		{"/channel #nope", "channel #nope isn't declared in moons.yaml"},
		{"/invite moon-b-dev #frontend", "usage: /invite @moon #channel"},
		{"/invite @moon-b-dev #nope", "channel #nope isn't declared in moons.yaml"},
		{"/channel", "/channel · channel"}, // asked for (US-12)
	} {
		m.ta.Reset()
		command(m, tt.line)
		if !strings.Contains(frame(m), tt.want) {
			t.Errorf("%s: want %q in\n%s", tt.line, tt.want, frame(m))
		}
	}
}

func TestSwitchIncludesChannels(t *testing.T) {
	m := channelModel(t, testBus(t))
	m.Update(press("ctrl+n"))
	m.Update(press("ctrl+n"))
	if c, ok := m.currentChannel(); !ok || c.Name != "#frontend" {
		t.Fatalf("ctrl+n past the moons opens the first channel, got %v %v", c, ok)
	}
	m.Update(press("ctrl+n"))
	m.Update(press("ctrl+n"))
	if m.currentName() != "moon-a-ui" {
		t.Errorf("wraps around to the first moon, got %q", m.currentName())
	}
}

// TestChannelEndToEnd drives the real program: /invite from the prompt adds
// the moon, and the channel tab shows it among the members.
func TestChannelEndToEnd(t *testing.T) {
	b := testBus(t)
	tm := teatest.NewTestModel(t, New([]Moon{newFake("moon-a-ui"), newFake("moon-b-dev")}, PlainText(), WithChannels(b)),
		teatest.WithInitialTermSize(80, 20))
	teatest.WaitFor(t, tm.Output(), func(o []byte) bool { return bytes.Contains(o, []byte("#frontend")) },
		teatest.WithDuration(3*time.Second))
	tm.Type("/channel #frontend")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	tm.Type("/invite @moon-b-dev #frontend")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	teatest.WaitFor(t, tm.Output(), func(o []byte) bool { return bytes.Contains(o, []byte("moon-b-dev joined #frontend")) },
		teatest.WithDuration(3*time.Second))
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	tm.WaitFinished(t, teatest.WithFinalTimeout(3*time.Second))
}

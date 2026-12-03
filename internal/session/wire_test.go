package session

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

func roundTrip[T any](t *testing.T, v T) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("%T: %v", v, err)
	}
	var back T
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatalf("%T: %v", v, err)
	}
	if !reflect.DeepEqual(v, back) {
		t.Errorf("%T changed through JSON:\n%+v\n%+v", v, v, back)
	}
}

// Every message a client and server exchange round-trips through JSON.
func TestWireRoundTrip(t *testing.T) {
	ts := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	u := provider.Usage{In: 10, Out: 2, Cached: 1, CostUSD: 0.5, Estimated: true}
	spec := moonspec.Moon{APIVersion: "moons/v1", Name: "moon-a", Provider: "claude", Model: "m"}
	info := group.Info{V: 1, ID: "g1", Topic: "t", Members: []string{"moon-a", "moon-b"}, Status: group.Open, OpenedAt: ts, Usage: u, Turns: 2}
	turn := &group.Turn{V: 1, TS: ts, Turn: 1, From: "moon-a", Text: "hi", Usage: u}
	perm := MoonEvent{Moon: "moon-a", Kind: moon.EventPermission, PermID: "p1", PermTool: "Bash", PermSummary: "ls"}
	roundTrip(t, MoonInfo{Spec: spec, State: moon.Idle, Usage: u})
	roundTrip(t, MoonEvent{Moon: "moon-a", Kind: moon.EventState, State: moon.Running, Text: "x", Turns: 3, Usage: &u, Err: "boom", Tool: &provider.ToolInfo{ID: "1", Name: "Read", Input: "{}", Output: "ok", IsError: true}})
	roundTrip(t, perm)
	roundTrip(t, ChannelInfo{Channel: moonspec.Channel{Name: "#dev"}, Members: []string{"moon-a"}})
	roundTrip(t, ChannelPost{Channel: "#dev", Msg: bus.ChannelMsg{V: 1, TS: ts, From: "moon-a", Kind: bus.KindGroupProposal, Text: "p", Proposal: &store.Proposal{ID: "x", Status: store.ProposalPending}}})
	roundTrip(t, FromGroupEvent(group.Event{Group: "g1", Kind: group.EventTurnStart, From: "moon-a", Turn: turn, Info: info}))
	roundTrip(t, Approval{ID: "a1", Kind: ApprovalScript, Script: &scripts.Request{Moon: "moon-a", Script: moonspec.Script{Name: "lint", Run: "lint.sh"}, Hash: "h", Changed: true}})
	roundTrip(t, Approval{ID: "p1", Kind: ApprovalPermission, Perm: &perm})
	roundTrip(t, Answer{RequestID: "a1", Allow: true})
	roundTrip(t, Decided{RequestID: "a1", Allow: true})
	roundTrip(t, Snapshot{Moons: []MoonInfo{{Spec: spec, State: moon.Idle}}, Channels: []ChannelInfo{{Channel: moonspec.Channel{Name: "#dev"}, Members: []string{"moon-a"}}}, Groups: []group.Info{info}, Limits: group.Limits{MaxTurns: 8}, Approvals: []Approval{{ID: "a1", Kind: ApprovalScript}}})
	roundTrip(t, SendReq{Moon: "moon-a", Text: "hi"})
	roundTrip(t, MoonReq{Moon: "moon-a"})
	roundTrip(t, ChannelReq{Channel: "#dev"})
	roundTrip(t, InviteReq{Moon: "moon-a", Channel: "#dev"})
	roundTrip(t, GroupOpenReq{Spec: group.Spec{Topic: "t", Members: []string{"a", "b"}, Channel: "#dev", Limits: group.Limits{MaxTurns: 4}}})
	roundTrip(t, GroupReq{ID: "g1"})
	roundTrip(t, GroupCloseReq{ID: "g1", Reason: group.CloseReason("user")})
	roundTrip(t, GroupExtendReq{ID: "g1", Turns: 2, Tokens: 100})
	roundTrip(t, UsageReq{By: usage.By("moon")})
}

func TestEventConversions(t *testing.T) {
	var answered []bool
	e := moon.Event{Moon: "moon-a", Kind: moon.EventPermission, Err: errors.New("x"), Perm: &provider.Permission{Tool: "Bash", Summary: "ls"}}
	back := FromMoonEvent(e, "p1").Event(func(ok bool) { answered = append(answered, ok) })
	if back.Err.Error() != "x" || back.Perm.Tool != "Bash" || back.Perm.Summary != "ls" {
		t.Fatalf("%+v", back)
	}
	back.Perm.Reply(true)
	if len(answered) != 1 || !answered[0] {
		t.Error("reply not wired")
	}
	if FromMoonEvent(moon.Event{Moon: "m"}, "").Event(nil).Perm != nil {
		t.Error("permission invented")
	}
	ge := group.Event{Group: "g", Kind: group.EventTurnStart, From: "a"}
	if FromGroupEvent(ge).Event().From != "a" {
		t.Error("group event")
	}
}

func TestOptionsAndLocal(t *testing.T) {
	stopped := false
	l := &Local{ScriptAsk: tui.NewScriptApprovals(), Stop: func() { stopped = true }}
	if n := len(Options(context.Background(), l)); n != 3 {
		t.Errorf("a session without channels or groups gives 3 options, got %d", n)
	}
	if l.Attached() != "" || l.Close() != nil || !stopped {
		t.Error("local session")
	}
}

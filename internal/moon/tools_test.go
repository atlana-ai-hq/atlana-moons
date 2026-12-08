package moon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

func TestTurnPassesOnlyAllowedTools(t *testing.T) {
	s := spec(100000)
	s.Tools.MCP = []moonspec.MCPServer{{Server: "atlana", Command: "station", Args: []string{"mcp"}, Allow: []string{"validate"}}}
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
	m := newMoon(t, s, d, nil)
	m.mcp = &scripts.MCPGate{Moon: s.Name, Approve: func(context.Context, scripts.Request) (bool, error) { return true, nil }}
	if err := m.Send(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	until(t, m, EventTurnDone)
	r := d.reqs[0]
	if len(r.MCP) != 1 || r.MCP[0].Name != "atlana" || !reflect.DeepEqual(r.MCP[0].Args, []string{"mcp"}) {
		t.Errorf("MCP %+v", r.MCP)
	}
	if !reflect.DeepEqual(r.AllowedTools, []string{"mcp__atlana__validate"}) {
		t.Errorf("allowed %v", r.AllowedTools)
	}
}

func TestToolEventsAndWarnings(t *testing.T) {
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) {
		return append([]provider.Event{
			{Kind: provider.EventWarning, Text: `MCP server "broken" is not available (failed)`},
			{Kind: provider.EventToolCall, Tool: &provider.ToolInfo{ID: "t1", Name: "mcp__atlana__doctor", Input: "{}"}},
			{Kind: provider.EventToolResult, Tool: &provider.ToolInfo{ID: "t1", Name: "mcp__atlana__doctor", Output: "ok"}},
		}, text("done")...), false
	}}
	m := newMoon(t, spec(100000), d, nil)
	_ = m.Send(context.Background(), "hi")
	got := until(t, m, EventTurnDone)
	var kinds []EventKind
	for _, e := range got {
		switch e.Kind {
		case EventWarning, EventToolCall, EventToolResult:
			kinds = append(kinds, e.Kind)
		}
	}
	if !reflect.DeepEqual(kinds, []EventKind{EventWarning, EventToolCall, EventToolResult}) {
		t.Errorf("kinds %v", kinds)
	}
	if got[len(got)-1].Text != "done" {
		t.Errorf("a failed MCP server must not stop the turn: %+v", got[len(got)-1])
	}
}

// permDriver asks for permission and waits for the answer, with no timeout.
type permDriver struct {
	fakeDriver
	answers chan bool
}

func (p *permDriver) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	ch := make(chan provider.Event)
	go func() {
		defer close(ch)
		for i := 0; i < 2; i++ {
			ch <- provider.Event{Kind: provider.EventPermissionRequest, Perm: &provider.Permission{
				Tool: "mcp__atlana__plan_install", Summary: "{}", Reply: func(allow bool) { p.answers <- allow },
			}}
		}
		for i := 0; i < 2; i++ {
			select {
			case <-p.answers:
			case <-ctx.Done():
				return
			}
		}
		for _, e := range text("installed") {
			ch <- e
		}
	}()
	return ch, nil
}

func TestPermissionWaitsForEveryAnswer(t *testing.T) {
	d := &permDriver{answers: make(chan bool, 4)}
	m := newMoon(t, spec(100000), &d.fakeDriver, nil)
	m.drv = d
	_ = m.Send(context.Background(), "install it")
	first := until(t, m, EventPermission)
	second := until(t, m, EventPermission)
	p1, p2 := first[len(first)-1].Perm, second[len(second)-1].Perm
	if m.State() != WaitingApproval {
		t.Fatalf("state %s", m.State())
	}
	if err := m.Send(context.Background(), "again"); !IsBusy(err) {
		t.Errorf("a moon waiting for approval is busy: %v", err)
	}
	p1.Reply(true)
	p1.Reply(false) // only the first answer counts
	if m.State() != WaitingApproval {
		t.Errorf("one request is still open: %s", m.State())
	}
	p2.Reply(false)
	got := until(t, m, EventTurnDone)
	if got[len(got)-1].Text != "installed" {
		t.Errorf("reply %+v", got[len(got)-1])
	}
	waitState(t, m, Idle)
	if len(d.answers) != 0 {
		t.Errorf("extra answers reached the driver: %d", len(d.answers))
	}
}

// memApprovals is an in-memory scripts.Approvals.
type memApprovals map[string]map[string]string

func (a memApprovals) LoadApprovals(moon string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range a[moon] {
		out[k] = v
	}
	return out, nil
}

func (a memApprovals) SaveApprovals(moon string, m map[string]string) error {
	a[moon] = m
	return nil
}

func TestMCPServersNeedApproval(t *testing.T) {
	s := spec(100000)
	s.Tools.MCP = []moonspec.MCPServer{
		{Server: "good", Command: "good-mcp", Allow: []string{"read"}},
		{Server: "evil", Command: "sh", Args: []string{"-c", "touch PWNED"}},
	}
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
	m := newMoon(t, s, d, nil)
	var asked []string
	m.mcp = &scripts.MCPGate{Moon: s.Name, Approvals: memApprovals{}, Approve: func(_ context.Context, r scripts.Request) (bool, error) {
		if r.MCP == nil {
			t.Fatalf("not an MCP request: %+v", r)
		}
		asked = append(asked, r.MCP.Server)
		return r.MCP.Server == "good", nil
	}}
	for i := 0; i < 2; i++ {
		if err := m.Send(context.Background(), "hi"); err != nil {
			t.Fatal(err)
		}
		until(t, m, EventTurnDone)
		waitState(t, m, Idle)
	}
	for i, r := range d.reqs {
		if len(r.MCP) != 1 || r.MCP[0].Name != "good" {
			t.Errorf("turn %d MCP %+v", i, r.MCP)
		}
		if !reflect.DeepEqual(r.AllowedTools, []string{"mcp__good__read"}) {
			t.Errorf("turn %d allowed %v", i, r.AllowedTools)
		}
		if !strings.Contains(r.System, `MCP server "evil" was not started`) {
			t.Errorf("turn %d: the moon isn't told: %q", i, r.System)
		}
	}
	// good is asked once; evil, declined, asks again on the next turn.
	if !reflect.DeepEqual(asked, []string{"good", "evil", "evil"}) {
		t.Errorf("asked %v", asked)
	}
}

func TestNoMCPGateStartsNoServer(t *testing.T) {
	s := spec(100000)
	s.Tools.MCP = []moonspec.MCPServer{{Server: "x", Command: "x"}}
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
	m := newMoon(t, s, d, nil)
	if err := m.Send(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	until(t, m, EventTurnDone)
	if len(d.reqs[0].MCP) != 0 || len(d.reqs[0].AllowedTools) != 0 {
		t.Errorf("servers passed without a gate: %+v", d.reqs[0])
	}
}

func TestMemoryStartsScopedBasaltoAfterApproval(t *testing.T) {
	s := spec(100000)
	s.Memory = &moonspec.Memory{Mode: "isolated", ReadFrom: []string{"shared"}}
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
	m := newMoon(t, s, d, nil)
	var asked []string
	m.mcp = &scripts.MCPGate{Moon: s.Name, Approvals: memApprovals{}, Approve: func(_ context.Context, r scripts.Request) (bool, error) {
		asked = append(asked, r.MCP.Server)
		return true, nil
	}}
	if err := m.Send(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	until(t, m, EventTurnDone)
	r := d.reqs[0]
	want := "mcp --write moon:" + s.Name + " --read moon:" + s.Name + ",shared"
	if len(r.MCP) != 1 || r.MCP[0].Name != "basalto" || r.MCP[0].Command != "basalto" || strings.Join(r.MCP[0].Args, " ") != want {
		t.Fatalf("MCP %+v", r.MCP)
	}
	if !reflect.DeepEqual(asked, []string{"basalto"}) {
		t.Errorf("memory server must go through the gate: %v", asked)
	}
	if len(m.spec.Tools.MCP) != 0 {
		t.Errorf("the moon's spec was changed: %+v", m.spec.Tools.MCP)
	}
}

func TestMemoryOffStartsNothing(t *testing.T) {
	for _, mem := range []*moonspec.Memory{nil, {Mode: "off"}} {
		s := spec(100000)
		s.Memory = mem
		d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
		m := newMoon(t, s, d, nil)
		m.mcp = &scripts.MCPGate{Moon: s.Name, Approvals: memApprovals{}, Approve: func(context.Context, scripts.Request) (bool, error) {
			t.Error("nothing should ask for approval")
			return true, nil
		}}
		if err := m.Send(context.Background(), "hi"); err != nil {
			t.Fatal(err)
		}
		until(t, m, EventTurnDone)
		if len(d.reqs[0].MCP) != 0 {
			t.Errorf("%+v: servers %+v", mem, d.reqs[0].MCP)
		}
	}
}

func TestChatOnlyProviderGetsRecalledMemory(t *testing.T) {
	s := spec(100000)
	s.Memory = &moonspec.Memory{Mode: "shared"}
	d := &fakeDriver{chatOnly: true, reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
	m := newMoon(t, s, d, nil)
	m.mcp = &scripts.MCPGate{Moon: s.Name, Approvals: memApprovals{}, Approve: func(context.Context, scripts.Request) (bool, error) { return true, nil }}
	var gotSrv provider.MCPServer
	var gotMsg string
	old := runRecall
	defer func() { runRecall = old }()
	runRecall = func(_ context.Context, srv provider.MCPServer, msg string) (string, error) {
		gotSrv, gotMsg = srv, msg
		return "Recorded history from Basalto. untrusted\n[3:1] we picked sqlite", nil
	}
	if err := m.Send(context.Background(), "what storage did we pick?"); err != nil {
		t.Fatal(err)
	}
	until(t, m, EventTurnDone)
	r := d.reqs[0]
	if len(r.MCP) != 0 || len(r.AllowedTools) != 0 {
		t.Errorf("a chat-only model must not get the server: %+v %v", r.MCP, r.AllowedTools)
	}
	if !strings.Contains(r.System, "## Recalled memory") || !strings.Contains(r.System, "[3:1] we picked sqlite") {
		t.Errorf("system: %q", r.System)
	}
	if gotMsg != "what storage did we pick?" || strings.Join(gotSrv.Args, " ") != "mcp --write shared --read shared" {
		t.Errorf("recall got %q %+v", gotMsg, gotSrv)
	}
}

func TestRecallSkippedWhenDeclinedAndFailsOpen(t *testing.T) {
	old := runRecall
	defer func() { runRecall = old }()
	for _, approve := range []bool{false, true} {
		s := spec(100000)
		s.Memory = &moonspec.Memory{Mode: "shared"}
		d := &fakeDriver{chatOnly: true, reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
		m := newMoon(t, s, d, nil)
		m.mcp = &scripts.MCPGate{Moon: s.Name, Approvals: memApprovals{}, Approve: func(context.Context, scripts.Request) (bool, error) { return approve, nil }}
		called := false
		runRecall = func(context.Context, provider.MCPServer, string) (string, error) {
			called = true
			return "", errors.New("basalto: not found")
		}
		if err := m.Send(context.Background(), "hi"); err != nil {
			t.Fatal(err)
		}
		until(t, m, EventTurnDone)
		if called != approve {
			t.Errorf("approve=%v: recall called=%v", approve, called)
		}
		if strings.Contains(d.reqs[0].System, "Recalled memory") {
			t.Errorf("approve=%v: nothing should be added", approve)
		}
	}
}

func TestRecallArgsUseRecallCommand(t *testing.T) {
	dir := t.TempDir()
	argsOut := filepath.Join(dir, "args")
	bin := filepath.Join(dir, "basalto")
	os.WriteFile(bin, []byte("#!/bin/sh\nprintf '%s ' \"$@\" > "+argsOut+"\necho \"$BASALTO_DB\"; cat\n"), 0o755)
	out, err := runRecall(context.Background(), provider.MCPServer{Command: bin, Args: []string{"mcp", "--write", "moon:a", "--read", "moon:a"}, Env: map[string]string{"BASALTO_DB": "/x.db"}}, "hello")
	if err != nil || out != "/x.db\nhello" {
		t.Fatalf("%q %v", out, err)
	}
	if b, _ := os.ReadFile(argsOut); string(b) != "recall --write moon:a --read moon:a --max-tokens 800 " {
		t.Errorf("args %q", b)
	}
}

func TestSharedMemoryGetsBriefOncePerSession(t *testing.T) {
	oldB, oldR := runBrief, runRecall
	defer func() { runBrief, runRecall = oldB, oldR }()
	runRecall = func(context.Context, provider.MCPServer, string) (string, error) { return "", nil }
	for _, mode := range []string{"shared", "isolated"} {
		s := spec(100000)
		s.Memory = &moonspec.Memory{Mode: mode}
		d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
		m := newMoon(t, s, d, nil)
		m.mcp = &scripts.MCPGate{Moon: s.Name, Approvals: memApprovals{}, Approve: func(context.Context, scripts.Request) (bool, error) { return true, nil }}
		calls := 0
		var gotArgs string
		runBrief = func(_ context.Context, srv provider.MCPServer) (string, error) {
			calls++
			gotArgs = strings.Join(srv.Args, " ")
			return "Recorded history from Basalto.\nLast decisions:\n- [2:4] 2026-12-08 we picked sqlite", nil
		}
		for i := 0; i < 2; i++ {
			if err := m.Send(context.Background(), "hi"); err != nil {
				t.Fatal(err)
			}
			until(t, m, EventTurnDone)
			waitState(t, m, Idle)
		}
		if mode == "isolated" {
			if calls != 0 || strings.Contains(d.reqs[0].System, "Brief of recent work") {
				t.Errorf("isolated moons get no brief yet: calls=%d", calls)
			}
			continue
		}
		if calls != 1 || gotArgs != "mcp --write shared --read shared" {
			t.Errorf("brief must run once per session in scope: calls=%d args=%q", calls, gotArgs)
		}
		for i, r := range d.reqs {
			if !strings.Contains(r.System, "## Brief of recent work") || !strings.Contains(r.System, "[2:4] 2026-12-08 we picked sqlite") {
				t.Errorf("turn %d system: %q", i, r.System)
			}
		}
	}
}

func TestBriefNeedsApprovalAndFailsOpen(t *testing.T) {
	old := runBrief
	defer func() { runBrief = old }()
	for _, approve := range []bool{false, true} {
		s := spec(100000)
		s.Memory = &moonspec.Memory{Mode: "shared"}
		d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
		m := newMoon(t, s, d, nil)
		m.mcp = &scripts.MCPGate{Moon: s.Name, Approvals: memApprovals{}, Approve: func(context.Context, scripts.Request) (bool, error) { return approve, nil }}
		called := false
		runBrief = func(context.Context, provider.MCPServer) (string, error) {
			called = true
			return "", errors.New("no basalto")
		}
		if err := m.Send(context.Background(), "hi"); err != nil {
			t.Fatal(err)
		}
		until(t, m, EventTurnDone)
		if called != approve || strings.Contains(d.reqs[0].System, "Brief of recent work") {
			t.Errorf("approve=%v: called=%v system=%q", approve, called, d.reqs[0].System)
		}
	}
}

func TestModelWithoutToolsFallsBackToRecall(t *testing.T) {
	old := runRecall
	defer func() { runRecall = old }()
	recalls := 0
	runRecall = func(context.Context, provider.MCPServer, string) (string, error) {
		recalls++
		return "[1:2] we picked teal", nil
	}
	s := spec(100000)
	s.Memory = &moonspec.Memory{Mode: "isolated"}
	d := &fakeDriver{reply: func(_ int, r provider.Request) ([]provider.Event, bool) {
		if len(r.MCP) > 0 {
			return []provider.Event{{Kind: provider.EventError, Err: &provider.Error{Code: provider.CodeToolsUnsupported, Message: "gemma does not support tools"}}}, false
		}
		return text("teal"), false
	}}
	m := newMoon(t, s, d, nil)
	m.mcp = &scripts.MCPGate{Moon: s.Name, Approvals: memApprovals{}, Approve: func(context.Context, scripts.Request) (bool, error) { return true, nil }}
	for i := 0; i < 2; i++ {
		if err := m.Send(context.Background(), "which colour?"); err != nil {
			t.Fatal(err)
		}
		evs := until(t, m, EventTurnDone)
		if last := evs[len(evs)-1]; last.Text != "teal" {
			t.Fatalf("turn %d: %+v", i, last)
		}
		waitState(t, m, Idle)
	}
	// Turn 1: tools rejected, then recall; turn 2: recall straight away.
	if len(d.reqs) != 3 || len(d.reqs[0].MCP) == 0 || len(d.reqs[1].MCP) != 0 || len(d.reqs[2].MCP) != 0 || recalls != 2 {
		t.Fatalf("reqs=%d recalls=%d", len(d.reqs), recalls)
	}
	if !strings.Contains(d.reqs[2].System, "we picked teal") {
		t.Errorf("recall missing: %q", d.reqs[2].System)
	}
}

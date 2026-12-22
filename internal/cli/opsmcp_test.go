package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/opsmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// mcpRecorder is a recorder whose model gets MCP servers.
type mcpRecorder struct{ recorder }

func (*mcpRecorder) PassesMCP() bool   { return true }
func (*mcpRecorder) LimitsTools() bool { return true }

func opsServerOf(req provider.Request) (provider.MCPServer, bool) {
	i := slices.IndexFunc(req.MCP, func(s provider.MCPServer) bool { return s.Name == opsmcp.Server })
	if i < 0 {
		return provider.MCPServer{}, false
	}
	return req.MCP[i], true
}

// Deterministic-first US-5 through the app: with moons.yaml ops.mcp, a
// chat's turn and a task's turn get moons ops-mcp, its read-only tools
// pre-allowed, and a call over its socket runs through the dispatcher.
// Without the setting, no turn gets it.
func TestOpsToolsThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	put(t, filepath.Join(ta.env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\nops: {mcp: true}\n"})
	d := &mcpRecorder{}
	_, del, closeApp := openRecorded(t, ta, d)
	m, _, err := del.Delegate(context.Background(), "dev", "look at the diff", "dev")
	if err != nil {
		t.Fatal(err)
	}
	drainMoon(m)
	ta.report(del, m.Name())
	req := d.last(t, "look at the diff")
	srv, ok := opsServerOf(req)
	if !ok {
		t.Fatalf("the task's turn has no ops tools: %+v", req.MCP)
	}
	if !slices.Contains(req.AllowedTools, "mcp__moons_ops__git-summary") || slices.Contains(req.AllowedTools, "mcp__moons_ops__script-run") ||
		!strings.Contains(req.System, "## moons operations") {
		t.Errorf("allowed %v", req.AllowedTools)
	}
	if len(srv.Args) < 3 || srv.Args[len(srv.Args)-3] != "ops-mcp" || srv.Args[len(srv.Args)-2] != "--socket" {
		t.Fatalf("server %+v", srv)
	}
	socket := srv.Args[len(srv.Args)-1]

	res := orchmcp.Forward(socket, orchmcp.Request{Tool: "git-summary", Input: json.RawMessage(`{}`)})
	var r ops.Result
	if err := json.Unmarshal([]byte(res.Text), &r); err != nil || r.Operation != "git.summary" || r.RunID == "" {
		t.Fatalf("%v %+v", err, res)
	}
	// The task's moon is told its task, and the tools take it.
	id := m.Name()
	if !strings.Contains(req.System, `"task": "`+id+`"`) {
		t.Errorf("the brief doesn't name the task %s", id)
	}
	res = orchmcp.Forward(socket, orchmcp.Request{Tool: "git-diff", Input: json.RawMessage(`{"task":"` + id + `"}`)})
	if err := json.Unmarshal([]byte(res.Text), &r); err != nil || r.Status != ops.Success {
		t.Errorf("git-diff on the task: %v %s", err, res.Text)
	}
	if res := orchmcp.Forward(socket, orchmcp.Request{Tool: "script-run", Input: json.RawMessage(`{"moon":"dev","script":"edit"}`)}); !res.IsError || !strings.Contains(res.Text, "unknown_tool") {
		t.Errorf("script-run: %+v", res)
	}
	closeApp()
	if res := orchmcp.Forward(socket, orchmcp.Request{Tool: "git-summary", Input: json.RawMessage(`{}`)}); !res.IsError {
		t.Error("the socket still answers after the app stopped")
	}

	// Off by default.
	tb := newTaskApp(t)
	db := &mcpRecorder{}
	_, delB, closeApp2 := openRecorded(t, tb, db)
	defer closeApp2()
	m2, _, err := delB.Delegate(context.Background(), "dev", "look again", "dev")
	if err != nil {
		t.Fatal(err)
	}
	drainMoon(m2)
	tb.report(delB, m2.Name())
	if _, ok := opsServerOf(db.last(t, "look again")); ok {
		t.Error("ops tools without the setting")
	}
}

// joinTools keeps both sets of tools.
func TestJoinTools(t *testing.T) {
	a := func(string) moon.Tools { return moon.Tools{Allowed: []string{"a"}, System: "A"} }
	b := func(string) moon.Tools { return moon.Tools{Allowed: []string{"b"}, System: "B"} }
	if got := joinTools(a, b)(""); !slices.Equal(got.Allowed, []string{"a", "b"}) || got.System != "AB" {
		t.Errorf("%+v", got)
	}
	if joinTools(nil, nil) != nil || joinTools(a, nil)("").System != "A" || joinTools(nil, b)("").System != "B" {
		t.Error("nil handling")
	}
}

// A chat's turn gets the ops tools too.
func TestOpsToolsInChats(t *testing.T) {
	ta := newTaskApp(t)
	put(t, filepath.Join(ta.env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\nops: {mcp: true}\n"})
	var out bytes.Buffer
	d := &mcpRecorder{}
	a := &App{Stdout: &out, Stderr: &out, Env: ta.env, Drivers: []provider.Driver{d}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	go func() {
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	if e := turn(t, s.Moons()[0], "what changed?"); e.Kind != moon.EventTurnDone {
		t.Fatalf("%+v", e)
	}
	req := d.last(t, "what changed?")
	if _, ok := opsServerOf(req); !ok {
		t.Error("the chat's turn has no ops tools")
	}
	if strings.Contains(req.System, "You work on task") {
		t.Error("a chat is told it works on a task")
	}
}

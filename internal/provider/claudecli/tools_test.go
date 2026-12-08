package claudecli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func toolsReq() provider.Request {
	r := req
	r.MCP = []provider.MCPServer{
		{Name: "atlana", Command: "station", Args: []string{"mcp"}},
		{Name: "broken", Command: "/nonexistent/broken-mcp", Env: map[string]string{"A": "1"}},
	}
	r.AllowedTools = []string{"mcp__atlana__doctor", "mcp__broken"}
	return r
}

func flag(args []string, name string) (string, bool) {
	i := slices.Index(args, name)
	if i < 0 || i+1 >= len(args) {
		return "", false
	}
	return args[i+1], true
}

// TestStreamTools replays a real `claude -p` call (recorded with `atlana mcp`
// and a server that fails to start) and checks the per-call MCP config.
func TestStreamTools(t *testing.T) {
	tmp := t.TempDir()
	d := helperDriver(t, "testdata/tools.jsonl", nil)
	d.TempDir = tmp
	inner := d.Command
	var args []string
	var cfg mcpFile
	var mode os.FileMode
	d.Command = func(name string, a ...string) *exec.Cmd {
		args = a
		p, _ := flag(a, "--mcp-config")
		if fi, err := os.Stat(p); err == nil {
			mode = fi.Mode().Perm()
		}
		b, err := os.ReadFile(p)
		if err != nil {
			t.Errorf("the MCP config must exist while claude runs: %v", err)
		}
		if err := json.Unmarshal(b, &cfg); err != nil {
			t.Errorf("MCP config: %v", err)
		}
		return inner(name, a...)
	}
	ch, err := d.Stream(context.Background(), toolsReq())
	if err != nil {
		t.Fatal(err)
	}
	ev := collect(ch)

	if runtime.GOOS != "windows" && mode != 0o600 {
		t.Errorf("MCP config mode %v, want 0600", mode)
	}
	if len(cfg.Servers) != 2 || cfg.Servers["atlana"].Command != "station" || cfg.Servers["broken"].Env["A"] != "1" {
		t.Errorf("MCP config %+v", cfg)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("the MCP config must be removed after the call: %v", left)
	}
	if got, _ := flag(args, "--allowedTools"); got != "mcp__atlana__doctor,mcp__broken" {
		t.Errorf("--allowedTools %q", got)
	}
	if got, ok := flag(args, "--tools"); !ok || got != "" {
		t.Errorf(`built-in tools must stay off: --tools %q`, got)
	}
	if !slices.Contains(args, "--strict-mcp-config") {
		t.Errorf("args lack --strict-mcp-config: %v", args)
	}
	for _, a := range args {
		if strings.Contains(a, "dangerously") || strings.Contains(a, "bypassPermissions") {
			t.Errorf("forbidden flag %q", a)
		}
	}

	var kinds []provider.EventKind
	var call, result *provider.ToolInfo
	var warnings []string
	var text string
	for _, e := range ev {
		kinds = append(kinds, e.Kind)
		switch e.Kind {
		case provider.EventToolCall:
			call = e.Tool
		case provider.EventToolResult:
			result = e.Tool
		case provider.EventWarning:
			warnings = append(warnings, e.Text)
		case provider.EventTextDelta:
			text += e.Text
		case provider.EventError:
			t.Errorf("unexpected error %v", e.Err)
		case provider.EventPermissionRequest:
			t.Error("claude -p never asks for permission")
		}
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], `"broken"`) || !strings.Contains(warnings[0], "failed") {
		t.Errorf("want one warning about the broken server, got %q", warnings)
	}
	if call == nil || call.ID != "toolu_1" || call.Name != "mcp__atlana__doctor" || call.Input != "{}" {
		t.Errorf("tool call %+v", call)
	}
	if result == nil || result.ID != "toolu_1" || result.Name != "mcp__atlana__doctor" || !strings.Contains(result.Output, "Claude Code  claude  yes") || result.IsError {
		t.Errorf("tool result %+v", result)
	}
	if text != "Claude Code is detected." {
		t.Errorf("text %q", text)
	}
	if i, j := slices.Index(kinds, provider.EventToolCall), slices.Index(kinds, provider.EventToolResult); i < 0 || j < i {
		t.Errorf("order %v", kinds)
	}
	if kinds[len(kinds)-1] != provider.EventDone {
		t.Errorf("last event %v", kinds[len(kinds)-1])
	}
}

func TestStreamNoToolsKeepsEmptyConfig(t *testing.T) {
	var args []string
	ch, err := helperDriver(t, "testdata/normal.jsonl", &args).Stream(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	collect(ch)
	if got, _ := flag(args, "--mcp-config"); got != emptyMCP {
		t.Errorf("--mcp-config %q", got)
	}
	if slices.Contains(args, "--allowedTools") {
		t.Errorf("no allowed tools expected: %v", args)
	}
}

func TestParseToolResultShapes(t *testing.T) {
	in := strings.Join([]string{
		`{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"mcp__a__x","input":{"path": "a.txt"}}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"t1","type":"tool_result","content":"plain text","is_error":true}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"session_id":"s","permission_denials":[{"tool_name":"mcp__a__deploy","tool_use_id":"t2","tool_input":{}}]}`,
	}, "\n")
	var ev []provider.Event
	parse(strings.NewReader(in), func(e provider.Event) { ev = append(ev, e) }, false)
	if len(ev) != 4 {
		t.Fatalf("events %+v", ev)
	}
	if ev[0].Tool.Input != `{"path":"a.txt"}` {
		t.Errorf("input %q", ev[0].Tool.Input)
	}
	if ev[1].Tool.Output != "plain text" || !ev[1].Tool.IsError || ev[1].Tool.Name != "mcp__a__x" {
		t.Errorf("result %+v", ev[1].Tool)
	}
	if ev[2].Kind != provider.EventWarning || !strings.Contains(ev[2].Text, "mcp__a__deploy") {
		t.Errorf("denial %+v", ev[2])
	}
	if ev[3].Kind != provider.EventDone {
		t.Errorf("last %+v", ev[3])
	}
}

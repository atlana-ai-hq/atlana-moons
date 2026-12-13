package orchmcp

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"strings"
	"testing"
	"time"
)

func rpcLines(t *testing.T, out string) []map[string]any {
	t.Helper()
	var res []map[string]any
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		var m map[string]any
		if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
			t.Fatalf("%q: %v", sc.Text(), err)
		}
		res = append(res, m)
	}
	return res
}

func TestServe(t *testing.T) {
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"propose_plan","arguments":{"steps":[]}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"list_templates"}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"rm_rf"}}`,
		`{"jsonrpc":"2.0","id":6,"method":"bogus"}`,
	}, "\n")
	var calls []Request
	var out strings.Builder
	err := Serve(strings.NewReader(in), &out, func(r Request) Result {
		calls = append(calls, r)
		if r.Tool == ToolProposePlan {
			return Errorf("invalid_plan", "a plan has 1 to 30 steps, not 0")
		}
		return JSON([]string{"moon-dev"})
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := rpcLines(t, out.String())
	if len(lines) != 6 {
		t.Fatalf("%d replies:\n%s", len(lines), out.String())
	}
	if v := lines[0]["result"].(map[string]any)["protocolVersion"]; v != "2025-03-26" {
		t.Errorf("version %v", v)
	}
	tools := lines[1]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 6 || tools[0].(map[string]any)["name"] != ToolListTemplates || tools[1].(map[string]any)["name"] != ToolProposePlan ||
		tools[2].(map[string]any)["name"] != ToolDelegate || tools[3].(map[string]any)["name"] != ToolProposeMoon ||
		tools[4].(map[string]any)["name"] != ToolAddWatcher || tools[5].(map[string]any)["name"] != ToolTaskStatus {
		t.Errorf("tools %v", tools)
	}
	text := func(i int) (string, bool) {
		r := lines[i]["result"].(map[string]any)
		return r["content"].([]any)[0].(map[string]any)["text"].(string), r["isError"].(bool)
	}
	if s, isErr := text(2); !isErr || !strings.Contains(s, `"error":"invalid_plan"`) {
		t.Errorf("propose: %s %v", s, isErr)
	}
	if s, isErr := text(3); isErr || s != `["moon-dev"]` {
		t.Errorf("list: %s %v", s, isErr)
	}
	if s, isErr := text(4); !isErr || !strings.Contains(s, "unknown_tool") {
		t.Errorf("unknown: %s %v", s, isErr)
	}
	if lines[5]["error"] == nil {
		t.Errorf("bogus method: %v", lines[5])
	}
	if len(calls) != 2 || string(calls[1].Input) != "{}" {
		t.Errorf("calls %+v", calls)
	}
}

func TestListenAndForward(t *testing.T) {
	got := make(chan Request, 1)
	l, err := Listen("", func(_ context.Context, r Request) Result {
		got <- r
		return JSON(map[string]string{"ok": "yes"})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	fi, err := os.Stat(strings.TrimSuffix(l.Socket(), "/s"))
	if err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("folder: %v %v", fi.Mode(), err)
	}
	res := Forward(l.Socket(), Request{Tool: ToolListTemplates, Input: json.RawMessage(`{}`)})
	if res.IsError || res.Text != `{"ok":"yes"}` {
		t.Errorf("result %+v", res)
	}
	if r := <-got; r.Tool != ToolListTemplates {
		t.Errorf("request %+v", r)
	}
	if res := Forward(l.Socket()+"x", Request{Tool: ToolListTemplates}); !res.IsError {
		t.Errorf("no socket: %+v", res)
	}
}

// A call whose caller hangs up (the turn was cancelled) ends its handler;
// so does closing the listener.
func TestCallEnds(t *testing.T) {
	started := make(chan struct{}, 2)
	ended := make(chan error, 2)
	l, err := Listen("", func(ctx context.Context, r Request) Result {
		started <- struct{}{}
		<-ctx.Done()
		ended <- ctx.Err()
		return Errorf("cancelled", "gone")
	})
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("unix", l.Socket())
	if err != nil {
		t.Fatal(err)
	}
	_ = json.NewEncoder(c).Encode(Request{Tool: ToolProposePlan, Input: json.RawMessage(`{}`)})
	<-started
	c.Close()
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Fatal("the handler didn't see the caller go")
	}

	done := make(chan Result, 1)
	go func() { done <- Forward(l.Socket(), Request{Tool: ToolProposePlan, Input: json.RawMessage(`{}`)}) }()
	<-started
	l.Close()
	select {
	case res := <-done:
		if !res.IsError {
			t.Errorf("result %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close didn't end the call")
	}
	if _, err := os.Stat(l.Socket()); !os.IsNotExist(err) {
		t.Errorf("socket left: %v", err)
	}
}

func TestServers(t *testing.T) {
	s := Servers([]string{"/bin/moons", "orchestrator-mcp"}, "/tmp/x/s")
	if len(s) != 1 || s[0].Name != Server || s[0].Command != "/bin/moons" || strings.Join(s[0].Args, " ") != "orchestrator-mcp --socket /tmp/x/s" {
		t.Errorf("%+v", s)
	}
	if Servers(nil, "x") != nil {
		t.Error("no command, no server")
	}
	if a := Allowed(); len(a) != 6 || a[1] != "mcp__moons_orchestrator__propose_plan" || a[4] != "mcp__moons_orchestrator__add_watcher" || a[5] != "mcp__moons_orchestrator__task_status" {
		t.Errorf("allowed %v", a)
	}
}

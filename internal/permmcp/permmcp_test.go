package permmcp

import (
	"bytes"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func serve(t *testing.T, in string, ask func(Request) Answer) []map[string]any {
	t.Helper()
	var out bytes.Buffer
	if err := Serve(strings.NewReader(in), &out, ask); err != nil {
		t.Fatal(err)
	}
	var res []map[string]any
	for _, l := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		var m map[string]any
		if err := json.Unmarshal([]byte(l), &m); err != nil {
			t.Fatalf("%v: %s", err, l)
		}
		res = append(res, m)
	}
	return res
}

func decision(t *testing.T, r map[string]any) map[string]any {
	t.Helper()
	text := r["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	var d map[string]any
	if err := json.Unmarshal([]byte(text), &d); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestServe(t *testing.T) {
	var asked []Request
	ask := func(r Request) Answer {
		asked = append(asked, r)
		return Answer{Allow: r.Tool == "mcp__atlana__status"}
	}
	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"approve","arguments":{"tool_name":"mcp__atlana__status","input":{"path":"."}}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"approve","arguments":{"tool_name":"mcp__atlana__install","input":{}}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"nope"}`,
	}, "\n")
	res := serve(t, in, ask)
	if len(res) != 5 {
		t.Fatalf("want 5 replies (no reply to the notification), got %d", len(res))
	}
	if v := res[0]["result"].(map[string]any)["protocolVersion"]; v != "2025-06-18" {
		t.Errorf("protocol %v", v)
	}
	if n := res[1]["result"].(map[string]any)["tools"].([]any)[0].(map[string]any)["name"]; n != Tool {
		t.Errorf("tool %v", n)
	}
	if d := decision(t, res[2]); d["behavior"] != "allow" || d["updatedInput"].(map[string]any)["path"] != "." {
		t.Errorf("allow: %v", d)
	}
	if d := decision(t, res[3]); d["behavior"] != "deny" || d["message"] != Denied {
		t.Errorf("deny: %v", d)
	}
	if res[4]["error"] == nil {
		t.Errorf("unknown method must error")
	}
	if len(asked) != 2 || string(asked[0].Input) != `{"path":"."}` {
		t.Errorf("asked %+v", asked)
	}
}

func TestAsk(t *testing.T) {
	dir, err := os.MkdirTemp("", "pm") // short path: unix sockets have a length limit
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		c, _ := ln.Accept()
		var r Request
		_ = json.NewDecoder(c).Decode(&r)
		_ = json.NewEncoder(c).Encode(Answer{Allow: r.Tool == "x"})
		c.Close()
	}()
	if a := Ask(sock, Request{Tool: "x", Input: json.RawMessage(`{}`)}); !a.Allow {
		t.Errorf("want allow, got %+v", a)
	}
	ln.Close()
	if a := Ask(sock, Request{Tool: "x"}); a.Allow || a.Message == "" {
		t.Errorf("no listener must deny with a reason: %+v", a)
	}
}

// A denial with its own reason keeps it: only a person's plain "no" gets
// Denied, which says the call didn't run and what the model may still do.
func TestDenyMessage(t *testing.T) {
	req := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"approve","arguments":{"tool_name":"Bash","input":{"command":"python3 x.py"}}}}`
	for _, c := range []struct{ msg, want string }{
		{"", Denied},
		{"moons couldn't ask the user: gone", "moons couldn't ask the user: gone"},
	} {
		res := serve(t, req, func(Request) Answer { return Answer{Message: c.msg} })
		if d := decision(t, res[0]); d["behavior"] != "deny" || d["message"] != c.want {
			t.Errorf("%q: %v", c.msg, d)
		}
	}
	for _, s := range []string{"did not run", "don't make it again", "tools you're allowed", "say what you need"} {
		if !strings.Contains(Denied, s) {
			t.Errorf("Denied doesn't say %q", s)
		}
	}
}

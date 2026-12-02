package claudecli

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/permmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func TestApprovals(t *testing.T) {
	events := make(chan provider.Event, 4)
	a, err := startApprovals("", func(e provider.Event) { events <- e })
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(a.dir); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("socket folder: %v %v", fi.Mode(), err)
	}
	got := make(chan permmcp.Answer, 2)
	go func() {
		got <- permmcp.Ask(a.socket, permmcp.Request{Tool: "mcp__atlana__install", Input: json.RawMessage(`{"pack": "x"}`)})
	}()
	e := <-events
	if e.Kind != provider.EventPermissionRequest || e.Perm.Tool != "mcp__atlana__install" || e.Perm.Summary != `{"pack":"x"}` {
		t.Fatalf("event %+v %+v", e, e.Perm)
	}
	e.Perm.Reply(true)
	e.Perm.Reply(false) // only the first answer counts
	if ans := <-got; !ans.Allow {
		t.Fatalf("want allow: %+v", ans)
	}

	// A question still open when the reply ends is denied.
	go func() { got <- permmcp.Ask(a.socket, permmcp.Request{Tool: "t", Input: json.RawMessage(`{}`)}) }()
	<-events
	a.close()
	select {
	case ans := <-got:
		if ans.Allow || ans.Message == "" {
			t.Errorf("open question on close: %+v", ans)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("close left the question hanging")
	}
	if _, err := os.Stat(a.dir); !os.IsNotExist(err) {
		t.Errorf("socket folder left behind")
	}
}

func TestStreamArgsPermissionTool(t *testing.T) {
	args := streamArgs(provider.Request{AllowedTools: []string{"mcp__a__b"}}, "cfg", permTool)
	found := false
	for i, a := range args {
		if a == "--permission-prompt-tool" && args[i+1] == "mcp__moons_permissions__approve" {
			found = true
		}
		if a == "--dangerously-skip-permissions" {
			t.Fatal("never skip permissions")
		}
	}
	if !found {
		t.Errorf("args %v", args)
	}
	for _, a := range streamArgs(provider.Request{}, "cfg", "") {
		if a == "--permission-prompt-tool" {
			t.Error("no tool, no flag")
		}
	}
}

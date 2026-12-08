//go:build live

package claudecli

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// TestLiveApproval runs the real claude with the atlana MCP server, allowing
// only validate, and asks for status: the call must come to us as a
// permission request, and after we allow it, its result must come back.
func TestLiveApproval(t *testing.T) {
	atlana, err := exec.LookPath("station")
	if err != nil {
		t.Skip("atlana not installed")
	}
	bin := filepath.Join(t.TempDir(), "moons")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/moons").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	d := &Driver{LookPath: exec.LookPath, PermCommand: []string{bin, "permission-mcp"}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	ch, err := d.Stream(ctx, provider.Request{
		System:       "You are a test agent. Do exactly what the user asks.",
		Messages:     []provider.Message{{Role: "user", Text: "Call the mcp__atlana__status tool once, then reply with the word done."}},
		MCP:          []provider.MCPServer{{Name: "atlana", Command: atlana, Args: []string{"mcp"}}},
		AllowedTools: []string{"mcp__atlana__validate"},
	})
	if err != nil {
		t.Fatal(err)
	}
	asked, result := false, false
	for e := range ch {
		switch e.Kind {
		case provider.EventPermissionRequest:
			t.Logf("asked: %s %s", e.Perm.Tool, e.Perm.Summary)
			asked = e.Perm.Tool == "mcp__atlana__status"
			e.Perm.Reply(true)
		case provider.EventToolResult:
			t.Logf("result of %s (error %v)", e.Tool.Name, e.Tool.IsError)
			result = result || !e.Tool.IsError
		case provider.EventWarning, provider.EventError:
			t.Logf("%v: %s %v", e.Kind, e.Text, e.Err)
		}
	}
	if !asked || !result {
		t.Fatalf("asked=%v result=%v", asked, result)
	}
}

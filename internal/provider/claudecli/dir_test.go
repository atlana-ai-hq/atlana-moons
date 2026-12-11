//go:build unix

package claudecli

import (
	"context"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// claude starts MCP servers in its own folder, so it runs in Request.Dir.
func TestStreamRunsInDir(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var cmd *exec.Cmd
	d := &Driver{LookPath: func(string) (string, error) { return "claude", nil }, Command: func(string, ...string) *exec.Cmd {
		cmd = exec.Command("sh", "-c", "pwd >&2; exit 1")
		return cmd
	}}
	ch, err := d.Stream(context.Background(), provider.Request{Dir: dir, Messages: []provider.Message{{Role: "user", Text: "hi"}}})
	if err != nil {
		t.Fatal(err)
	}
	for range ch {
	}
	if cmd.Dir != dir {
		t.Errorf("claude ran in %q, want %q", cmd.Dir, dir)
	}
}

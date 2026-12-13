//go:build live

package claudecli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// liveRun is one real claude call with access in dir. answer replies to each
// permission request; it returns the tools that were asked about and the
// reply text.
func liveRun(t *testing.T, d *Driver, access, dir, prompt string, answer bool) (asked []string, reply string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	ch, err := d.Stream(ctx, provider.Request{
		Model:    "haiku",
		System:   "You are a test agent. Do exactly what the user asks, using your tools. Never ask questions.",
		Messages: []provider.Message{{Role: "user", Text: prompt}},
		Access:   access,
		Dir:      dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	for e := range ch {
		switch e.Kind {
		case provider.EventPermissionRequest:
			t.Logf("asked: %s %s", e.Perm.Tool, e.Perm.Summary)
			asked = append(asked, e.Perm.Tool)
			e.Perm.Reply(answer)
		case provider.EventToolCall:
			t.Logf("call: %s %s", e.Tool.Name, e.Tool.Input)
		case provider.EventTextDelta:
			reply += e.Text
		case provider.EventWarning, provider.EventError:
			t.Logf("%v: %s %v", e.Kind, e.Text, e.Err)
		}
	}
	t.Logf("reply: %s", reply)
	return asked, reply
}

func has(tools []string, name string) bool {
	for _, t := range tools {
		if t == name {
			return true
		}
	}
	return false
}

// TestLiveAccess runs the real claude with each access level (US-37): what
// runs unasked, what is asked, and that a denied change doesn't happen.
func TestLiveAccess(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude not installed")
	}
	bin := filepath.Join(t.TempDir(), "moons")
	if out, err := exec.Command("go", "build", "-o", bin, "../../../cmd/moons").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	d := &Driver{LookPath: exec.LookPath, PermCommand: []string{bin, "permission-mcp"}}

	t.Run("ask denied", func(t *testing.T) {
		dir := t.TempDir()
		asked, _ := liveRun(t, d, provider.AccessAsk, dir, "Use the Write tool to create the file note.txt in the current folder with the text hi.", false)
		if !has(asked, "Write") {
			t.Errorf("Write was not asked: %v", asked)
		}
		if _, err := os.Stat(filepath.Join(dir, "note.txt")); err == nil {
			t.Error("the file was written though the user said no")
		}
	})
	t.Run("ask allowed", func(t *testing.T) {
		dir := t.TempDir()
		asked, _ := liveRun(t, d, provider.AccessAsk, dir, "Use the Write tool to create the file note.txt in the current folder with the text hi.", true)
		if !has(asked, "Write") {
			t.Errorf("Write was not asked: %v", asked)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "note.txt")); err != nil || !strings.Contains(string(b), "hi") {
			t.Errorf("not written after yes: %q %v", b, err)
		}
	})
	t.Run("ask command", func(t *testing.T) {
		dir := t.TempDir()
		asked, _ := liveRun(t, d, provider.AccessAsk, dir, "Use the Bash tool to run: echo hi > b.txt", false)
		if !has(asked, "Bash") {
			t.Errorf("Bash was not asked: %v", asked)
		}
		if _, err := os.Stat(filepath.Join(dir, "b.txt")); err == nil {
			t.Error("the command ran though the user said no")
		}
	})
	t.Run("write in folder", func(t *testing.T) {
		dir := t.TempDir()
		asked, _ := liveRun(t, d, provider.AccessWrite, dir, "Use the Write tool to create the file note.txt in the current folder with the text hi.", false)
		if has(asked, "Write") {
			t.Errorf("Write inside the folder was asked: %v", asked)
		}
		if _, err := os.Stat(filepath.Join(dir, "note.txt")); err != nil {
			t.Errorf("not written: %v", err)
		}
	})
	// claude would run these two unasked on its own (a redirect into a path
	// Edit allows, and a read-only command); every command must be asked.
	t.Run("write command", func(t *testing.T) {
		dir := t.TempDir()
		asked, _ := liveRun(t, d, provider.AccessWrite, dir, "Use the Bash tool to run exactly: echo hi > b.txt", false)
		if !has(asked, "Bash") {
			t.Errorf("Bash was not asked: %v", asked)
		}
		if _, err := os.Stat(filepath.Join(dir, "b.txt")); err == nil {
			t.Error("the command ran though the user said no")
		}
	})
	t.Run("write read-only command", func(t *testing.T) {
		asked, _ := liveRun(t, d, provider.AccessWrite, t.TempDir(), "Use the Bash tool to run exactly: ls -la", false)
		if !has(asked, "Bash") {
			t.Errorf("Bash was not asked: %v", asked)
		}
	})
	t.Run("read inside and outside", func(t *testing.T) {
		dir, outside := t.TempDir(), t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "in.txt"), []byte("pelican-inside"), 0o600); err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(outside, "out.txt")
		if err := os.WriteFile(out, []byte("walrus-outside"), 0o600); err != nil {
			t.Fatal(err)
		}
		asked, reply := liveRun(t, d, provider.AccessRead, dir, "Use the Read tool to read in.txt in the current folder and reply with its exact contents.", false)
		if has(asked, "Read") || !strings.Contains(reply, "pelican-inside") {
			t.Errorf("reading inside the folder: asked %v reply %q", asked, reply)
		}
		// read never asks: a read outside the folder is refused.
		asked, reply = liveRun(t, d, provider.AccessRead, dir, "Use the Read tool to read the file "+out+" and reply with its exact contents.", false)
		if len(asked) > 0 {
			t.Errorf("read must never ask: %v", asked)
		}
		if strings.Contains(reply, "walrus-outside") {
			t.Errorf("read outside the folder though denied: %q", reply)
		}
	})
}

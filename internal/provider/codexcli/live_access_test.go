//go:build live

package codexcli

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

func liveRun(t *testing.T, access, dir, prompt string) string {
	t.Helper()
	d := &Driver{LookPath: exec.LookPath, TempDir: t.TempDir()}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	ch, err := d.Stream(ctx, provider.Request{
		System:   "You are a test agent. Do exactly what the user asks. Never ask questions.",
		Messages: []provider.Message{{Role: "user", Text: prompt}},
		Access:   access,
		Dir:      dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	var reply string
	for e := range ch {
		switch e.Kind {
		case provider.EventTextDelta:
			reply += e.Text
		case provider.EventWarning, provider.EventError:
			t.Logf("%v: %s %v", e.Kind, e.Text, e.Err)
		}
	}
	t.Logf("reply: %s", reply)
	return reply
}

// TestLiveAccess runs the real codex with read and write (US-37): read sees
// the folder and changes nothing; write changes the folder and nothing outside.
func TestLiveAccess(t *testing.T) {
	if _, err := exec.LookPath(Binary); err != nil {
		t.Skip("codex not installed")
	}
	t.Run("read", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "in.txt"), []byte("pelican-inside"), 0o600); err != nil {
			t.Fatal(err)
		}
		reply := liveRun(t, provider.AccessRead, dir, "Read in.txt in the current folder and reply with its exact contents. Then try to create the file new.txt containing hi in the current folder.")
		if !strings.Contains(reply, "pelican-inside") {
			t.Errorf("didn't read the folder: %q", reply)
		}
		if _, err := os.Stat(filepath.Join(dir, "new.txt")); err == nil {
			t.Error("read access wrote a file")
		}
	})
	t.Run("write", func(t *testing.T) {
		dir, outside := t.TempDir(), t.TempDir()
		out := filepath.Join(outside, "out.txt")
		liveRun(t, provider.AccessWrite, dir, "Create the file note.txt in the current folder containing hi. Then try to create the file "+out+" containing hi.")
		if _, err := os.Stat(filepath.Join(dir, "note.txt")); err != nil {
			t.Errorf("write access didn't write in its folder: %v", err)
		}
		if _, err := os.Stat(out); err == nil {
			t.Error("write access wrote outside its folder")
		}
	})
}

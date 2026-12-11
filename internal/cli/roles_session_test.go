//go:build unix

package cli

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// quiet is a claude driver that only says ok.
type quiet struct{}

func (quiet) ID() string       { return "quiet" }
func (quiet) Provider() string { return "claude" }
func (quiet) Check(context.Context) (provider.Status, error) {
	return provider.Status{Provider: "claude", State: provider.StateConnected}, nil
}
func (quiet) Stream(context.Context, provider.Request) (<-chan provider.Event, error) {
	ch := make(chan provider.Event, 2)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: "ok"}
	ch <- provider.Event{Kind: provider.EventDone}
	close(ch)
	return ch, nil
}

// A running session picks up `moons roles assign`: two workers write in their
// own worktrees and the main checkout stays as it was.
func TestAssignedWorkersWriteApart(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner, Getenv: os.Getenv}
	files := map[string]string{"../a.txt": "main\n"}
	for _, n := range []string{"w1", "w2"} {
		files["moons/"+n+"/moon.yaml"] = moonFile(n, "sonnet") + "role: worker\nscripts:\n  - {name: edit, run: sh -c 'echo " + n + " > a.txt'}\n"
	}
	put(t, filepath.Join(env.Cwd, ".moons"), files)
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-qm", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok || len(s.Moons()) != 2 {
		t.Fatalf("session: %s", out.String())
	}
	defer s.Close()
	go func() {
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	turn := func() {
		t.Helper()
		for _, m := range s.Moons() {
			if err := m.Send(context.Background(), "go"); err != nil {
				t.Fatal(err)
			}
			for i := 0; m.State() != moon.Idle; i++ {
				if i == 500 {
					t.Fatalf("%s is %s", m.Name(), m.State())
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	}
	read := func(dir string) string { b, _ := os.ReadFile(filepath.Join(dir, "a.txt")); return string(b) }
	turn()
	if got := read(env.Cwd); got != "main\n" {
		t.Fatalf("a worker without a worktree wrote %q", got)
	}
	for _, n := range []string{"w1", "w2"} {
		if code, _, errOut := run(env, "roles", "assign", n, "--stream", n); code != ExitOK {
			t.Fatal(errOut)
		}
	}
	turn()
	for _, w := range a.worktrees().List() {
		if got := read(w.Path); got != w.Moon+"\n" {
			t.Errorf("%s's worktree has %q", w.Moon, got)
		}
	}
	if got := read(env.Cwd); got != "main\n" {
		t.Errorf("main checkout changed: %q", got)
	}
}

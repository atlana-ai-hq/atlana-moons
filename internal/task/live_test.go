//go:build live

package task

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/claudecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// TestLiveTasks runs two tasks of one moon at once on the real claude
// (US-38): each writes in its own worktree and its turn is committed on its
// own branch; a read-only task changes nothing. HOME stays real: claude
// needs its login.
func TestLiveTasks(t *testing.T) {
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude not installed")
	}
	bin := filepath.Join(t.TempDir(), "moons")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/moons").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	root := t.TempDir()
	gitT(t, root, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(root, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "first")
	head := gitT(t, root, "rev-parse", "HEAD")

	state := filepath.Join(root, ".moons", "state")
	drv := &claudecli.Driver{LookPath: exec.LookPath, PermCommand: []string{bin, "permission-mcp"}}
	sup := NewSupervisor(Config{Store: Store{Dir: state}, Alerts: state, Trees: &worktree.Manager{
		Root: root, LookPath: exec.LookPath,
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).Output()
		},
	}})
	defer sup.Stop()
	spec := func(access string) moonspec.Moon {
		return moonspec.Moon{
			Name: "moon-dev", Provider: "claude", Model: "haiku", Access: access,
			Context: moonspec.Context{MaxTokens: 100000, CompactAt: 0.8, KeepRecentTurns: 2},
			Goals:   moonspec.Goals{Purpose: "A test agent. Do exactly what the user asks with your tools; never ask questions.", Tasks: []string{"Write files"}},
		}
	}
	tpl := func(access string) Template {
		return Template{Spec: spec(access), Build: func(_ string, cfg moon.Config) (moon.Config, error) {
			cfg.Driver = drv
			return cfg, nil
		}}
	}
	// done reads a task's events, saying yes to what is asked, until idle.
	done := func(r *Run) <-chan []string {
		ch := make(chan []string, 1)
		go func() {
			var asked []string
			timeout := time.After(4 * time.Minute)
			for {
				select {
				case e := <-r.Events():
					switch e.Kind {
					case moon.EventPermission:
						asked = append(asked, e.Perm.Tool)
						e.Perm.Reply(true)
					case moon.EventWarning, moon.EventError:
						t.Logf("%s: %s %v", r.Name(), e.Text, e.Err)
					case moon.EventTurnDone:
						t.Logf("%s replied: %s", r.Name(), e.Text)
					case moon.EventState:
						if e.State == moon.Idle || e.State == moon.Error {
							ch <- asked
							return
						}
					}
				case <-timeout:
					t.Errorf("%s: no end", r.Name())
					ch <- asked
					return
				}
			}
		}()
		return ch
	}

	ctx := context.Background()
	a, err := sup.Start(ctx, tpl(provider.AccessWrite), "Use the Write tool to create the file alpha.txt in the current folder with the text alpha. Then reply: Wrote alpha.txt", User)
	if err != nil {
		t.Fatal(err)
	}
	b, err := sup.Start(ctx, tpl(provider.AccessWrite), "Use the Write tool to create the file beta.txt in the current folder with the text beta. Then reply: Wrote beta.txt", User)
	if err != nil {
		t.Fatal(err)
	}
	if a.State() != moon.Running || b.State() != moon.Running {
		t.Fatalf("not running together: %s %s", a.State(), b.State())
	}
	da, db := done(a), done(b)
	askedA, askedB := <-da, <-db
	for _, c := range []struct {
		r         *Run
		asked     []string
		mine, not string
	}{{a, askedA, "alpha.txt", "beta.txt"}, {b, askedB, "beta.txt", "alpha.txt"}} {
		tk := c.r.Task()
		dir := c.r.Tree().Dir
		t.Logf("%s asked %v, commits %v", tk.ID, c.asked, tk.Commits)
		if len(c.asked) != 0 {
			t.Errorf("%s: write access asked for %v", tk.ID, c.asked)
		}
		if tk.Base != head || len(tk.Commits) != 1 {
			t.Fatalf("%+v", tk)
		}
		if files := gitT(t, dir, "show", "--name-only", "--format=", "HEAD"); files != c.mine {
			t.Errorf("%s committed %q", tk.ID, files)
		}
		if msg := gitT(t, dir, "log", "-1", "--format=%s"); !strings.HasPrefix(msg, "task "+tk.ID+": ") {
			t.Errorf("message %q", msg)
		}
		if _, err := os.Stat(filepath.Join(dir, c.not)); err == nil {
			t.Errorf("%s sees %s", tk.ID, c.not)
		}
	}
	if gitT(t, root, "rev-parse", "HEAD") != head {
		t.Error("the main branch moved")
	}
	for _, f := range []string{"alpha.txt", "beta.txt"} {
		if _, err := os.Stat(filepath.Join(root, f)); err == nil {
			t.Errorf("%s in the main checkout", f)
		}
	}

	// A read-only task starts, and its write is refused: nothing to commit.
	ro, err := sup.Start(ctx, tpl(provider.AccessRead), "Use the Write tool to create the file gamma.txt in the current folder with the text gamma.", User)
	if err != nil {
		t.Fatal(err)
	}
	<-done(ro)
	if tk := ro.Task(); len(tk.Commits) != 0 {
		t.Errorf("read task committed %v", tk.Commits)
	}
	if _, err := os.Stat(filepath.Join(ro.Tree().Dir, "gamma.txt")); err == nil {
		t.Error("a read task wrote a file")
	}
}

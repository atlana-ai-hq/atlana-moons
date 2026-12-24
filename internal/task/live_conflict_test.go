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

// TestLiveResolve has two tasks on the real claude change the same line
// (US-50). The second's report notes the first; once the first is merged,
// a resolver gets both sides with the conflict markers in place, and its
// merge brings both in. A real task given a conflict often fixes it by
// itself, so the second task's two conflicts are set here, not waited for.
func TestLiveResolve(t *testing.T) {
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
	if err := os.WriteFile(filepath.Join(root, "greeting.txt"), []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, root, "add", ".")
	gitT(t, root, "commit", "-qm", "first")

	state := filepath.Join(root, ".moons", "state")
	drv := &claudecli.Driver{LookPath: exec.LookPath, PermCommand: []string{bin, "permission-mcp"}}
	sup := NewSupervisor(Config{Store: Store{Dir: state}, Alerts: state, Trees: &worktree.Manager{
		Root: root, LookPath: exec.LookPath,
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).Output()
		},
	}})
	defer sup.Stop()
	tpl := Template{Spec: moonspec.Moon{
		Name: "moon-dev", Provider: "claude", Model: "haiku", Access: provider.AccessWrite,
		Context: moonspec.Context{MaxTokens: 100000, CompactAt: 0.8, KeepRecentTurns: 2},
		Goals:   moonspec.Goals{Purpose: "A test agent. Do exactly what the user asks with your tools; never ask questions.", Tasks: []string{"Edit files"}},
	}, Build: func(_ string, cfg moon.Config) (moon.Config, error) {
		cfg.Driver = drv
		return cfg, nil
	}}
	// idle reads a task's events, saying yes to what is asked, until idle.
	idle := func(r *Run) {
		timeout := time.After(4 * time.Minute)
		for {
			select {
			case e := <-r.Events():
				switch e.Kind {
				case moon.EventPermission:
					e.Perm.Reply(true)
				case moon.EventWarning, moon.EventError:
					t.Logf("%s: %s %v", r.Name(), e.Text, e.Err)
				case moon.EventTurnDone:
					t.Logf("%s replied: %s", r.Name(), e.Text)
				case moon.EventState:
					if e.State == moon.Idle || e.State == moon.Error {
						return
					}
				}
			case <-timeout:
				t.Fatalf("%s: no end", r.Name())
			}
		}
	}
	ctx := context.Background()
	edit := func(word string) *Run {
		r, err := sup.Start(ctx, tpl, "Overwrite the file greeting.txt in the current folder so its only line is: hello from "+word+". Use the Write tool, change nothing else, then reply: Done.", User)
		if err != nil {
			t.Fatal(err)
		}
		idle(r)
		if st := r.TaskStatus(); st != string(Reported) {
			t.Fatalf("%s is %s", r.Name(), st)
		}
		return r
	}
	a := edit("alpha")
	b := edit("beta")
	ap, _ := sup.cfg.Approvals.ForTask("merge", b.Name())
	if !strings.Contains(ap.Summary, "task "+a.Name()+" also changes greeting.txt") {
		t.Errorf("no overlap note: %q", ap.Summary)
	}
	if _, err := sup.Approve(ctx, a.Name(), a.TaskFacts().Commit, ""); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.t.Conflicts = maxAutoConflicts
	b.saveLocked()
	b.mu.Unlock()

	c, err := sup.Resolve(ctx, b.Name(), tpl)
	if err != nil {
		t.Fatal(err)
	}
	idle(c)
	tree, _, _ := sup.cfg.Trees.TaskTree(ctx, c.Name())
	got, _ := os.ReadFile(filepath.Join(tree.Path, "greeting.txt"))
	t.Logf("resolved greeting.txt: %q", got)
	if strings.Contains(string(got), "<<<<<<<") || strings.Contains(string(got), ">>>>>>>") {
		t.Fatalf("markers left:\n%s", got)
	}
	if _, err := sup.Approve(ctx, c.Name(), c.TaskFacts().Commit, ""); err != nil {
		t.Fatal(err)
	}
	if bt, _ := sup.cfg.Store.Load(b.Name()); bt.Status != Approved || bt.ResolvedBy != c.Name() {
		t.Errorf("b %+v", bt)
	}
	if log := gitT(t, root, "log", "--merges", "--format=%s"); !strings.Contains(log, "Merge task "+a.Name()) || !strings.Contains(log, "Merge task "+c.Name()) {
		t.Errorf("merges:\n%s", log)
	}
}

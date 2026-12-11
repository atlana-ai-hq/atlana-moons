//go:build unix

package moon

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// A worker writes only with a worktree, and only there; the assignment is
// looked up on each turn. Other roles never get one.
func TestWorkerWorksInItsWorktree(t *testing.T) {
	moonDir, root, tree := t.TempDir(), t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(moonDir, "w.sh"), []byte("#!/bin/sh\ntouch written\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	exists := func(dir string) bool { _, err := os.Stat(filepath.Join(dir, "written")); return err == nil }
	for _, r := range []moonspec.Role{moonspec.RoleWorker, moonspec.RoleWatcher, moonspec.RoleOrchestrator, ""} {
		_ = os.Remove(filepath.Join(tree, "written"))
		_ = os.Remove(filepath.Join(root, "written"))
		s := spec(100000)
		s.Role = r
		s.Scripts = []moonspec.Script{{Name: "write", Run: "w.sh"}}
		s.Tools.MCP = []moonspec.MCPServer{{Server: "files", Command: "files-mcp", Allow: []string{"get"}}}
		yes := func(context.Context, scripts.Request) (bool, error) { return true, nil }
		dir, fail := "", error(nil)
		d := okDriver(true)
		m, err := New(Config{Spec: s, Driver: d, Store: store.New(t.TempDir()),
			Scripts: &scripts.Gate{Moon: s.Name, Scripts: s.Scripts, Approve: yes, Runner: scripts.Runner{Root: root, MoonDir: moonDir}},
			MCP:     &scripts.MCPGate{Moon: s.Name, Approve: yes},
			Worktree: func(context.Context) (Worktree, error) {
				return Worktree{Dir: dir, Branch: "moons/stream-s", Brief: "PLAN-TEXT"}, fail
			}})
		if err != nil {
			t.Fatal(err)
		}
		turn := func() {
			t.Helper()
			if err := m.Send(context.Background(), "go"); err != nil {
				t.Fatal(err)
			}
			waitState(t, m, Idle)
		}
		worker := r == moonspec.RoleWorker
		turn()
		if exists(root) != (r == "") || exists(tree) {
			t.Errorf("%q without a worktree: root %v, worktree %v", r, exists(root), exists(tree))
		}
		_ = os.Remove(filepath.Join(root, "written"))
		dir = tree
		turn()
		if exists(tree) != worker || exists(root) != (r == "") {
			t.Errorf("%q with a worktree: root %v, worktree %v", r, exists(root), exists(tree))
		}
		last := d.reqs[len(d.reqs)-1]
		if (last.Dir == tree) != worker || (len(last.MCP) == 1) != (worker || r == "") || strings.Contains(last.System, "moons/stream-s") != worker || strings.Contains(last.System, "PLAN-TEXT") != worker {
			t.Errorf("%q request: dir %q, servers %v", r, last.Dir, last.MCP)
		}
		// The worktree is gone: back to read_only, in the project.
		_ = os.Remove(filepath.Join(root, "written"))
		_ = os.Remove(filepath.Join(tree, "written"))
		dir, fail = tree, errors.New("worktree_missing")
		turn()
		if exists(tree) || worker && (exists(root) || d.reqs[len(d.reqs)-1].Dir != "") {
			t.Errorf("%q kept writing after its worktree went away", r)
		}
	}
}

// Codex can't start servers in a folder or limit their tools.
func TestWorktreeNeedsAProviderThatLimitsTools(t *testing.T) {
	s := spec(100000)
	s.Role = moonspec.RoleWorker
	s.Tools.MCP = []moonspec.MCPServer{{Server: "files", Command: "files-mcp"}}
	d := okDriver(false)
	m, err := New(Config{Spec: s, Driver: d, Store: store.New(t.TempDir()),
		MCP:      &scripts.MCPGate{Moon: s.Name, Approve: func(context.Context, scripts.Request) (bool, error) { return true, nil }},
		Worktree: func(context.Context) (Worktree, error) { return Worktree{Dir: t.TempDir(), Branch: "b"}, nil }})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(context.Background(), "go"); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, Idle)
	if n := len(d.reqs[0].MCP); n != 0 {
		t.Errorf("%d servers passed", n)
	}
}

package role

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

func isDenied(err error) bool {
	var d *DeniedError
	return errors.As(err, &d)
}

func TestScriptsAndTools(t *testing.T) {
	for _, c := range []struct {
		role   moonspec.Role
		limits bool
	}{
		{"", false}, {moonspec.RoleWorker, true}, {moonspec.RoleOrchestrator, true}, {moonspec.RoleWatcher, true}, {"boss", true},
	} {
		g := For(moonspec.Moon{Role: c.role}, "/p")
		if err := g.CheckScript(moonspec.Script{Name: "fmt"}); isDenied(err) != c.limits {
			t.Errorf("%q: unmarked script: %v", c.role, err)
		}
		if err := g.CheckScript(moonspec.Script{Name: "lint", ReadOnly: true}); err != nil {
			t.Errorf("%q: read-only script: %v", c.role, err)
		}
		srv := moonspec.MCPServer{Server: "s", ReadOnly: []string{"get"}}
		if err := g.CheckTool(srv, "put"); isDenied(err) != c.limits {
			t.Errorf("%q: unmarked tool: %v", c.role, err)
		}
		if err := g.CheckTool(srv, "get"); err != nil {
			t.Errorf("%q: read-only tool: %v", c.role, err)
		}
	}
}

func TestToolsNeverMeansEveryTool(t *testing.T) {
	g := For(moonspec.Moon{Role: moonspec.RoleWatcher}, "")
	for _, c := range []struct{ allow, readOnly, want []string }{
		{nil, []string{"get"}, []string{"get"}},
		{[]string{"get", "put"}, []string{"get"}, []string{"get"}},
		{[]string{"put"}, []string{"get"}, nil},
		{[]string{"put"}, nil, nil},
		{nil, nil, nil},
	} {
		got, err := g.Tools(moonspec.MCPServer{Server: "s", Allow: c.allow, ReadOnly: c.readOnly})
		if !reflect.DeepEqual(got, c.want) || isDenied(err) != (c.want == nil) {
			t.Errorf("allow %v read_only %v: got %v, %v", c.allow, c.readOnly, got, err)
		}
	}
}

func TestCheckWritePath(t *testing.T) {
	root, tree, out := t.TempDir(), t.TempDir(), t.TempDir()
	roles := filepath.Join(root, ".moons", "state", "roles")
	link := func(target, name string) {
		t.Helper()
		if err := os.Symlink(target, name); err != nil {
			t.Skip("no symbolic links here")
		}
	}
	link(out, filepath.Join(tree, "out"))
	link(filepath.Join(out, "later"), filepath.Join(tree, "dangling"))
	worker := Gate{Role: moonspec.RoleWorker, Enforced: true, Root: root}
	assigned := worker
	assigned.Worktree = tree
	orch := Gate{Role: moonspec.RoleOrchestrator, Enforced: true, Root: root}
	watcher := Gate{Role: moonspec.RoleWatcher, Enforced: true, Root: root}
	for _, c := range []struct {
		name string
		g    Gate
		path string
		ok   bool
	}{
		{"no role", Gate{Root: root}, filepath.Join(root, "main.go"), true},
		{"watcher, source", watcher, filepath.Join(root, "main.go"), false},
		{"watcher, coordination", watcher, filepath.Join(roles, "queue.json"), false},
		{"orchestrator, source", orch, filepath.Join(root, "main.go"), false},
		{"orchestrator, coordination in a folder not made yet", orch, filepath.Join(roles, "worktrees", "a.json"), true},
		{"orchestrator, other state", orch, filepath.Join(root, ".moons", "state", "moons", "x"), false},
		{"orchestrator, dots", orch, roles + "/../../../main.go", false},
		{"orchestrator, no root", Gate{Role: moonspec.RoleOrchestrator, Enforced: true}, filepath.Join(roles, "q"), false},
		{"worker without worktree", worker, filepath.Join(root, "main.go"), false},
		{"worker in its worktree", assigned, filepath.Join(tree, "new", "main.go"), true},
		{"worker, main checkout", assigned, filepath.Join(root, "main.go"), false},
		{"worker, sibling prefix", assigned, tree + "-other/main.go", false},
		{"worker, link out", assigned, filepath.Join(tree, "out", "x"), false},
		{"worker, dangling link out", assigned, filepath.Join(tree, "dangling"), false},
		{"worker, relative", assigned, "main.go", false},
		{"unknown role", Gate{Role: "boss", Enforced: true, Root: root}, filepath.Join(root, "main.go"), false},
	} {
		if err := c.g.CheckWritePath(c.path); (err == nil) != c.ok || err != nil && !isDenied(err) {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestCoordinationFolderMustNotBeALink(t *testing.T) {
	root, out := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".moons", "state"), 0o700); err != nil {
		t.Fatal(err)
	}
	roles := filepath.Join(root, ".moons", "state", "roles")
	if err := os.Symlink(out, roles); err != nil {
		t.Skip("no symbolic links here")
	}
	g := Gate{Role: moonspec.RoleOrchestrator, Enforced: true, Root: root}
	if err := g.CheckWritePath(filepath.Join(roles, "queue.json")); !isDenied(err) {
		t.Errorf("a linked state folder let a write out: %v", err)
	}
}

func TestWorkingDir(t *testing.T) {
	for _, c := range []struct {
		g    Gate
		want string
		ok   bool
	}{
		{Gate{Root: "/p", Role: moonspec.RoleWorker}, "/p", true},
		{Gate{Root: "/p", Role: moonspec.RoleWatcher, Enforced: true}, "/p", true},
		{Gate{Root: "/p", Role: moonspec.RoleWorker, Enforced: true}, "", false},
		{Gate{Root: "/p", Role: moonspec.RoleWorker, Enforced: true, Worktree: "/w"}, "/w", true},
	} {
		if got, err := c.g.WorkingDir(); got != c.want || (err == nil) != c.ok {
			t.Errorf("%+v: %q, %v", c.g, got, err)
		}
	}
}

// Only a worker is freed by a worktree.
func TestWorktreeFreesOnlyTheWorker(t *testing.T) {
	for r, free := range map[moonspec.Role]bool{moonspec.RoleWorker: true, moonspec.RoleOrchestrator: false, moonspec.RoleWatcher: false} {
		g := Gate{Role: r, Enforced: true, Root: "/p", Worktree: "/p/tree"}
		srv := moonspec.MCPServer{Server: "s", Allow: []string{"a"}}
		_, err := g.Tools(srv)
		if (g.CheckScript(moonspec.Script{Name: "w"}) == nil) != free || (g.CheckTool(srv, "a") == nil) != free || (err == nil) != free {
			t.Errorf("%s: want free %v", r, free)
		}
	}
}

package moon

import (
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/role"
)

// US-37: what each turn asks the driver for.
func TestTurnAccess(t *testing.T) {
	for _, c := range []struct {
		access, worktree    string
		enforced            bool
		wantAccess, wantDir string
	}{
		// No role in the file: nothing limits it.
		{"", "", false, "", ""},
		{"", "/wt", false, "", "/wt"},
		{"read", "", false, "read", "/project"},
		{"ask", "", false, "ask", "/project"},
		{"write", "", false, "ask", "/project"}, // write only in a worktree
		{"write", "/wt", false, "write", "/wt"},
		{"read", "/wt", false, "read", "/wt"},
		// A role in the file: a worker changes things only in its worktree.
		{"ask", "", true, "read", "/project"},
		{"write", "", true, "read", "/project"},
		{"ask", "/wt", true, "ask", "/wt"},
		{"write", "/wt", true, "write", "/wt"},
	} {
		m := &Moon{spec: moonspec.Moon{Access: c.access}, role: role.Gate{Role: moonspec.RoleWorker, Enforced: c.enforced, Root: "/project", Worktree: c.worktree}}
		a, d := m.access()
		if a != c.wantAccess || d != c.wantDir {
			t.Errorf("%+v: got %q %q", c, a, d)
		}
	}
	// A watcher or an orchestrator only reads.
	for _, r := range []moonspec.Role{moonspec.RoleWatcher, moonspec.RoleOrchestrator} {
		m := &Moon{spec: moonspec.Moon{Access: "read"}, role: role.Gate{Role: r, Enforced: true, Root: "/project"}}
		if a, _ := m.access(); a != "read" {
			t.Errorf("%s: %q", r, a)
		}
	}
}

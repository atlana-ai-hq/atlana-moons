//go:build unix

package moon

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// A custom role (US-34) narrows the MCP tools on every turn: on a driver that
// limits tools (claude) only the listed ones are allowed, also for a worker
// in its worktree; on one that can't (codex) the server doesn't start.
func TestCustomRoleLimitsTools(t *testing.T) {
	servers := []moonspec.MCPServer{
		{Server: "gh", Command: "a", ReadOnly: []string{"get_pr", "list_prs"}},
		{Server: "other", Command: "b", ReadOnly: []string{"look"}},
	}
	reviewer := &moonspec.CustomRole{Base: moonspec.RoleWatcher, Tools: []string{"gh/get_pr"}, Purpose: "Review only."}
	fixer := &moonspec.CustomRole{Base: moonspec.RoleWorker, Tools: []string{"gh/get_pr", "gh/merge_pr"}}
	for _, c := range []struct {
		name     string
		custom   *moonspec.CustomRole
		limits   bool
		worktree bool
		asked    []string
		allowed  []string
	}{
		{"reviewer, claude", reviewer, true, false, []string{"gh"}, []string{"mcp__gh__get_pr"}},
		{"reviewer, codex", reviewer, false, false, nil, nil},
		{"fixer in worktree, claude", fixer, true, true, []string{"gh"}, []string{"mcp__gh__get_pr", "mcp__gh__merge_pr"}},
		{"fixer in worktree, codex", fixer, false, true, nil, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := spec(100000)
			s.Role, s.Custom, s.Tools.MCP = "reviewer", c.custom, servers
			d, st := okDriver(c.limits), store.New(t.TempDir())
			var asked []string
			cfg := Config{Spec: s, Driver: d, Store: st, MCP: &scripts.MCPGate{Moon: s.Name, Approve: func(_ context.Context, r scripts.Request) (bool, error) {
				asked = append(asked, r.MCP.Server)
				return true, nil
			}}}
			if c.worktree {
				dir := t.TempDir()
				cfg.Worktree = func(context.Context) (Worktree, error) { return Worktree{Dir: dir, Branch: "moons/s"}, nil }
			}
			m, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			_ = m.Send(context.Background(), "hi")
			until(t, m, EventTurnDone)
			if !reflect.DeepEqual(asked, c.asked) {
				t.Errorf("asked %v, want %v", asked, c.asked)
			}
			r := d.reqs[0]
			if !reflect.DeepEqual(r.AllowedTools, c.allowed) {
				t.Errorf("allowed %v, want %v", r.AllowedTools, c.allowed)
			}
			if !strings.Contains(logText(t, st, s.Name), "role_denied") {
				t.Error("the refused server isn't logged")
			}
			if c.custom.Purpose != "" && !strings.Contains(r.System, "## Role: reviewer\nReview only.") {
				t.Errorf("purpose missing from the prompt: %q", r.System)
			}
		})
	}
}

// A tool the provider asks about that the custom role doesn't list is
// refused without asking, even when it is marked read_only.
func TestCustomRoleAnswersPermissionRequests(t *testing.T) {
	s := spec(100000)
	s.Role = "reviewer"
	s.Custom = &moonspec.CustomRole{Base: moonspec.RoleWatcher, Tools: []string{"atlana/status"}}
	s.Tools.MCP = []moonspec.MCPServer{{Server: "atlana", Command: "x", ReadOnly: []string{"status", "plan_install"}}}
	d := &permDriver{answers: make(chan bool, 4)}
	st := store.New(t.TempDir())
	m := newMoon(t, s, &d.fakeDriver, st)
	m.drv = d
	_ = m.Send(context.Background(), "install it")
	denials := 0
	for _, e := range until(t, m, EventTurnDone) {
		if e.Kind == EventPermission {
			t.Errorf("the user was asked about %s", e.Perm.Tool)
		}
		if e.Kind == EventWarning && strings.Contains(e.Text, "its role doesn't list it") {
			denials++
		}
	}
	if denials != 2 {
		t.Errorf("%d denials shown", denials)
	}
}

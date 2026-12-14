package role

import (
	"reflect"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

func TestCustomRoleNarrows(t *testing.T) {
	srv := moonspec.MCPServer{Server: "gh", ReadOnly: []string{"get_pr", "list_prs"}}
	for _, c := range []struct {
		name     string
		custom   moonspec.CustomRole
		worktree string
		tools    []string
		put      bool // may call gh/merge_pr
		fix      bool // may run the unmarked script fix
	}{
		{"watcher base", moonspec.CustomRole{Base: moonspec.RoleWatcher, Tools: []string{"gh/get_pr"}, Scripts: []string{"lint"}}, "", []string{"get_pr"}, false, false},
		{"worker in worktree", moonspec.CustomRole{Base: moonspec.RoleWorker, Tools: []string{"gh/get_pr", "gh/merge_pr"}, Scripts: []string{"fix"}}, "/wt", []string{"get_pr", "merge_pr"}, true, true},
		{"worker in worktree, unlisted", moonspec.CustomRole{Base: moonspec.RoleWorker, Tools: []string{"gh/get_pr"}}, "/wt", []string{"get_pr"}, false, false},
		{"read_only worker in worktree", moonspec.CustomRole{Base: moonspec.RoleWorker, ReadOnly: true, Tools: []string{"gh/get_pr", "gh/merge_pr"}, Scripts: []string{"fix"}}, "/wt", []string{"get_pr"}, false, false},
		{"worker without worktree", moonspec.CustomRole{Base: moonspec.RoleWorker, Tools: []string{"gh/get_pr", "gh/merge_pr"}, Scripts: []string{"fix"}}, "", []string{"get_pr"}, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := For(moonspec.Moon{Role: "reviewer", Custom: &c.custom}, "/p")
			g.Worktree = c.worktree
			if g.Role != c.custom.Base || g.name() != "reviewer" {
				t.Errorf("role %q name %q", g.Role, g.name())
			}
			got, err := g.Tools(srv)
			if err != nil || !reflect.DeepEqual(got, c.tools) {
				t.Errorf("tools %v %v, want %v", got, err, c.tools)
			}
			if err := g.CheckTool(srv, "list_prs"); !isDenied(err) {
				t.Errorf("unlisted read-only tool: %v", err)
			}
			if err := g.CheckTool(srv, "merge_pr"); isDenied(err) == c.put {
				t.Errorf("merge_pr: %v", err)
			}
			if err := g.CheckScript(moonspec.Script{Name: "fix"}); isDenied(err) == c.fix {
				t.Errorf("fix: %v", err)
			}
			if err := g.CheckScript(moonspec.Script{Name: "other", ReadOnly: true}); !isDenied(err) {
				t.Errorf("unlisted script: %v", err)
			}
		})
	}
	// A role that lists none of a server's tools refuses the server.
	g := For(moonspec.Moon{Role: "reviewer", Custom: &moonspec.CustomRole{Base: moonspec.RoleWorker}}, "/p")
	g.Worktree = "/wt"
	if _, err := g.Tools(srv); !isDenied(err) {
		t.Errorf("server with no listed tools: %v", err)
	}
}

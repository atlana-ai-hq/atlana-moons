package moonspec

import "testing"

func TestReadOnlyMarks(t *testing.T) {
	load1 := func(extra string) *Result {
		dir := t.TempDir()
		write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", extra)})
		return load(t, Root{dir, SourceProject})
	}
	res := load1("scripts:\n  - {name: a, run: sh -c true, read_only: true}\n  - {name: b, run: sh -c true}\ntools:\n  mcp:\n    - {server: s, command: c, read_only: [get]}\n")
	if !res.OK() {
		t.Fatal(res.Issues)
	}
	m := res.Moons[0].Moon
	if !m.Scripts[0].ReadOnly || m.Scripts[1].ReadOnly || len(m.Tools.MCP[0].ReadOnly) != 1 {
		t.Errorf("%+v %+v", m.Scripts, m.Tools)
	}
	for extra, field := range map[string]string{
		"scripts:\n  - {name: a, run: sh -c true, read_only: maybe}\n":              "scripts.0.read_only",
		"tools:\n  mcp:\n    - {server: s, command: c, read_only: true}\n":          "tools.mcp.0.read_only",
		"tools:\n  mcp:\n    - {server: s, command: c, read_only: [\"get,put\"]}\n": "tools.mcp.0.read_only.0",
	} {
		if res := load1(extra); !hasIssue(res, field, "") {
			t.Errorf("%q: no issue at %s: %v", extra, field, res.Issues)
		}
	}
}

func TestRoleEnforcedOnlyWhenSet(t *testing.T) {
	if (Moon{}).RoleEnforced() || !(Moon{Role: RoleWorker}).RoleEnforced() {
		t.Error("only a role written in the file is enforced")
	}
}

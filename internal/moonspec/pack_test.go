package moonspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func packMoon(t *testing.T, tools string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "moon-a")
	files := map[string]string{
		"moon.yaml": "apiVersion: moons/v1\nname: moon-a\nprovider: claude\ncontext:\n  max_tokens: 100000\ngoals:\n  purpose: P.\n  tasks: [T]\n" +
			"skills:\n  - packs/tools/skills/greet\n" + tools,
		"packs/tools/atlana.yaml":           "apiVersion: atlana/v1\nkind: Pack\nname: tools\n",
		"packs/tools/skills/greet/SKILL.md": "---\nname: greet\ndescription: Says hello to the user politely.\n---\n# Greet\n",
		"packs/tools/mcp.json":              `{"mcpServers":{"atlana":{"command":"atlana","args":["mcp"],"env":{"A":"pack","B":"pack"}}}}`,
	}
	for name, body := range files {
		p := filepath.Join(dir, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestMCPServerFromAPack(t *testing.T) {
	dir := packMoon(t, "tools:\n  mcp:\n    - server: atlana\n      pack: tools\n      env: {B: moon}\n      allow: [validate]\n")
	l, issues := CheckDir(dir, nil)
	if len(issues) > 0 {
		t.Fatalf("issues: %v", issues)
	}
	srv := l.Moon.Tools.MCP[0]
	if srv.Command != "atlana" || strings.Join(srv.Args, " ") != "mcp" || srv.Env["A"] != "pack" || srv.Env["B"] != "moon" || srv.Allow[0] != "validate" {
		t.Errorf("server %+v", srv)
	}
}

func TestPackServerErrors(t *testing.T) {
	for tools, want := range map[string]string{
		"tools:\n  mcp:\n    - server: atlana\n      pack: nope\n":                    `pack "nope" isn't installed`,
		"tools:\n  mcp:\n    - server: other\n      pack: tools\n":                    `has no MCP server "other"`,
		"tools:\n  mcp:\n    - server: atlana\n      pack: tools\n      command: x\n": "either command or pack",
		"tools:\n  mcp:\n    - server: atlana\n":                                      "tools.mcp.0",
	} {
		_, issues := CheckDir(packMoon(t, tools), nil)
		var all []string
		for _, is := range issues {
			all = append(all, is.String())
		}
		if !strings.Contains(strings.Join(all, "\n"), want) {
			t.Errorf("%q: want %q in %v", tools, want, all)
		}
	}
}

func TestPackSkillsAreUsedOnlyWhenListed(t *testing.T) {
	dir := packMoon(t, "")
	l, issues := CheckDir(dir, nil)
	if len(issues) > 0 || len(l.Moon.Skills) != 1 || len(l.Moon.Tools.MCP) != 0 {
		t.Fatalf("an installed pack must not add anything by itself: %+v %v", l.Moon, issues)
	}
}

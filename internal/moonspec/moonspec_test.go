package moonspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const validMoon = `apiVersion: moons/v1
name: %NAME%
provider: claude
context:
  max_tokens: 60000
goals:
  purpose: test moon
  tasks: [do things]
`

// write creates files under dir from a path → content map.
func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func moon(name string, extra string) string {
	return strings.ReplaceAll(validMoon, "%NAME%", name) + extra
}

func load(t *testing.T, roots ...Root) *Result {
	t.Helper()
	res, err := Load(roots)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func hasIssue(res *Result, field, text string) bool {
	for _, is := range res.Issues {
		if is.Field == field && strings.Contains(is.Message, text) {
			return true
		}
	}
	return false
}

func TestValidMoonAndDefaults(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", "")})
	res := load(t, Root{dir, SourceProject})
	if !res.OK() || len(res.Moons) != 1 {
		t.Fatalf("issues %v moons %v", res.Issues, res.Moons)
	}
	m := res.Moons[0].Moon
	if m.Auth != "subscription" || m.Context.CompactAt != 0.8 || m.Context.KeepRecentTurns != 6 {
		t.Errorf("defaults not applied: %+v", m)
	}
}

func TestSchemaErrors(t *testing.T) {
	cases := []struct{ name, yaml, field, text string }{
		{"unknown provider", strings.Replace(moon("moon-a", ""), "provider: claude", "provider: gpt", 1), "provider", ""},
		{"unknown field", moon("moon-a", "colour: blue\n"), "", "colour"},
		{"bad name", moon("Moon_A", ""), "name", ""},
		{"compact_at out of range", strings.Replace(moon("moon-a", ""), "max_tokens: 60000", "max_tokens: 60000\n  compact_at: 0.99", 1), "context.compact_at", ""},
		{"no goals", "apiVersion: moons/v1\nname: moon-a\nprovider: claude\ncontext: {max_tokens: 5000}\n", "", "goals"},
		{"wrong apiVersion", strings.Replace(moon("moon-a", ""), "moons/v1", "moons/v2", 1), "apiVersion", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, map[string]string{"moons/a/moon.yaml": c.yaml})
			res := load(t, Root{dir, SourceProject})
			if res.OK() {
				t.Fatal("want an issue")
			}
			if !hasIssue(res, c.field, c.text) {
				t.Errorf("no issue for field %q containing %q: %v", c.field, c.text, res.Issues)
			}
		})
	}
}

func TestSkillsAndScripts(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"moons/a/moon.yaml": moon("moon-a", `skills: [skills/good, skills/missing, ../outside, skills/badname]
scripts:
  - {name: ok, run: scripts/ok.sh}
  - {name: escape, run: ../../evil.sh}
  - {name: gone, run: scripts/gone.sh}
  - {name: inline, run: sh -c "git status --short"}
`),
		"moons/a/skills/good/SKILL.md":    "---\nname: good\ndescription: a good skill\n---\nbody\n",
		"moons/a/skills/badname/SKILL.md": "---\nname: other\ndescription: x\n---\n",
		"moons/a/scripts/ok.sh":           "#!/bin/sh\n",
		"outside/SKILL.md":                "---\nname: outside\ndescription: x\n---\n",
	})
	res := load(t, Root{dir, SourceProject})
	want := []struct{ field, text string }{
		{"skills.1", "not found"},
		{"skills.2", "outside the moon folder"},
		{"skills.3", "must match the directory name"},
		{"scripts.1.run", "outside the moon folder"},
		{"scripts.2.run", "not found"},
	}
	for _, w := range want {
		if !hasIssue(res, w.field, w.text) {
			t.Errorf("missing issue %s %q in %v", w.field, w.text, res.Issues)
		}
	}
	if len(res.Issues) != len(want) {
		t.Errorf("got %d issues, want %d: %v", len(res.Issues), len(want), res.Issues)
	}
	if res.Moons[0].Valid {
		t.Error("moon with issues must not be valid")
	}
}

func TestSymlinkEscape(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	write(t, outside, map[string]string{"s/SKILL.md": "---\nname: s\ndescription: x\n---\n"})
	write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", "skills: [skills/s]\n")})
	if err := os.MkdirAll(filepath.Join(dir, "moons/a/skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "s"), filepath.Join(dir, "moons/a/skills/s")); err != nil {
		t.Skip("symlinks not supported:", err)
	}
	res := load(t, Root{dir, SourceProject})
	if !hasIssue(res, "skills.0", "symbolic link") {
		t.Errorf("want a symlink issue, got %v", res.Issues)
	}
}

func TestOverrideAndDuplicates(t *testing.T) {
	global, project := t.TempDir(), t.TempDir()
	write(t, global, map[string]string{
		"moons/a/moon.yaml": moon("moon-a", "model: global-model\n"),
		"moons/b/moon.yaml": moon("moon-b", ""),
	})
	write(t, project, map[string]string{
		"moons/a/moon.yaml":     moon("moon-a", "model: project-model\n"),
		"moons/a-dup/moon.yaml": moon("moon-a", ""),
	})
	res := load(t, Root{global, SourceGlobal}, Root{project, SourceProject})
	a, ok := res.Find("moon-a")
	if !ok || a.Source != SourceProject || a.Moon.Model != "project-model" || a.Overrides == "" {
		t.Errorf("project must override global: %+v", a)
	}
	if b, ok := res.Find("moon-b"); !ok || b.Source != SourceGlobal {
		t.Errorf("global-only moon must stay: %+v", b)
	}
	if len(res.Moons) != 2 {
		t.Errorf("want 2 moons, got %d", len(res.Moons))
	}
	if !hasIssue(res, "name", "duplicate moon name") {
		t.Errorf("duplicate inside one root must be an issue: %v", res.Issues)
	}
}

func TestChannelsMustBeDeclared(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"moons.yaml":        "channels:\n  - name: \"#frontend\"\n",
		"moons/a/moon.yaml": moon("moon-a", "channels: [\"#frontend\", \"#backend\"]\n"),
	})
	res := load(t, Root{dir, SourceProject})
	if len(res.Issues) != 1 || !hasIssue(res, "channels.1", "#backend") {
		t.Errorf("want one issue for #backend, got %v", res.Issues)
	}
}

func TestMissingRootIsSkipped(t *testing.T) {
	res := load(t, Root{filepath.Join(t.TempDir(), "nope"), SourceProject})
	if !res.OK() || len(res.Moons) != 0 {
		t.Errorf("missing root: %+v", res)
	}
}

func TestExamplesAreValid(t *testing.T) {
	res := load(t, Root{filepath.Join("..", "..", "examples"), SourcePath})
	if !res.OK() {
		t.Errorf("examples/: %v", res.Issues)
	}
	// One moon per role, one that leaves the role out, and a custom reviewer
	// (US-34) on a watcher base; a second orchestrator, the default being
	// moon-c-lead (US-52).
	want := map[string]Role{"moon-a-ui": RoleWorker, "moon-b-dev": RoleWorker, "moon-c-lead": RoleOrchestrator, "moon-d-watch": RoleWatcher, "moon-e-review": RoleWatcher, "moon-f-front": RoleOrchestrator}
	if res.Settings.Orchestrator.Default != "moon-c-lead" {
		t.Errorf("default orchestrator %q", res.Settings.Orchestrator.Default)
	}
	if len(res.Moons) != len(want) {
		t.Errorf("examples/ has %d moons, want %d", len(res.Moons), len(want))
	}
	for _, m := range res.Moons {
		if got := m.Moon.EffectiveRole(); got != want[m.Moon.Name] {
			t.Errorf("%s: role %q, want %q", m.Moon.Name, got, want[m.Moon.Name])
		}
	}
}

func TestMCPNamesCannotAddTools(t *testing.T) {
	cases := []struct{ name, server, allow, field string }{
		{"comma in allow", "fs", `["read,Bash"]`, "tools.mcp.0.allow.0"},
		{"space in allow", "fs", `["read Bash"]`, "tools.mcp.0.allow.0"},
		{"tab in allow", "fs", `["read\tBash"]`, "tools.mcp.0.allow.0"},
		{"empty allow", "fs", `[""]`, "tools.mcp.0.allow.0"},
		{"double underscore server", "a__b", `["read"]`, "tools.mcp.0.server"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			extra := "tools:\n  mcp:\n    - server: " + c.server + "\n      command: srv\n      allow: " + c.allow + "\n"
			write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", extra)})
			res := load(t, Root{dir, SourceProject})
			if res.OK() || !hasIssue(res, c.field, "") {
				t.Errorf("want an issue on %s: %v", c.field, res.Issues)
			}
		})
	}
	dir := t.TempDir()
	extra := "tools:\n  mcp:\n    - server: my_fs-1\n      command: srv\n      allow: [read_file, list-dir]\n"
	write(t, dir, map[string]string{"moons/a/moon.yaml": moon("moon-a", extra)})
	if res := load(t, Root{dir, SourceProject}); !res.OK() {
		t.Errorf("single underscores must stay valid: %v", res.Issues)
	}
}

func TestValidAllowEntry(t *testing.T) {
	for in, want := range map[string]bool{"read": true, "read_file": true, "": false, "a,b": false, "a b": false, "a\nb": false, "a b": false} {
		if got := validAllowEntry(in); got != want {
			t.Errorf("validAllowEntry(%q) = %v", in, got)
		}
	}
}

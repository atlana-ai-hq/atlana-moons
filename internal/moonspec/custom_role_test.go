package moonspec

import (
	"strings"
	"testing"
)

const reviewerTools = `
tools:
  mcp:
    - server: gh
      command: gh-mcp
      read_only: [get_pr, list_prs]
scripts:
  - name: lint
    run: sh -c "true"
    read_only: true
  - name: fix
    run: sh -c "true"
`

func TestCustomRoleResolves(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"moons.yaml":        "apiVersion: moons/v1\nroles:\n  reviewer:\n    base: watcher\n    tools: [gh/get_pr]\n    scripts: [lint]\n    purpose: Review, never change.\n",
		"moons/a/moon.yaml": moon("moon-a", "role: reviewer\n"+reviewerTools),
	})
	res := load(t, Root{dir, SourceProject})
	if !res.OK() {
		t.Fatalf("issues %v", res.Issues)
	}
	m := res.Moons[0].Moon
	if m.EffectiveRole() != RoleWatcher || m.RoleName() != "reviewer" || !m.RoleEnforced() {
		t.Errorf("role %q name %q", m.EffectiveRole(), m.RoleName())
	}
	if m.Custom == nil || !m.Custom.AllowsTool("gh", "get_pr") || m.Custom.AllowsTool("gh", "list_prs") || !m.Custom.AllowsScript("lint") || m.Custom.Purpose == "" {
		t.Errorf("custom %+v", m.Custom)
	}
}

func TestCustomRoleProjectOverridesGlobal(t *testing.T) {
	global, project := t.TempDir(), t.TempDir()
	write(t, global, map[string]string{"moons.yaml": "apiVersion: moons/v1\nroles:\n  reviewer: {base: watcher, tools: [gh/get_pr]}\n  docs: {base: worker}\n"})
	write(t, project, map[string]string{
		"moons.yaml":        "apiVersion: moons/v1\nroles:\n  reviewer: {base: watcher, tools: [gh/list_prs]}\n",
		"moons/a/moon.yaml": moon("moon-a", "role: reviewer\n"+reviewerTools),
		"moons/b/moon.yaml": moon("moon-b", "role: docs\n"),
	})
	res := load(t, Root{global, SourceGlobal}, Root{project, SourceProject})
	if !res.OK() {
		t.Fatalf("issues %v", res.Issues)
	}
	a, _ := res.Find("moon-a")
	if !a.Moon.Custom.AllowsTool("gh", "list_prs") || a.Moon.Custom.AllowsTool("gh", "get_pr") {
		t.Errorf("project role didn't win: %+v", a.Moon.Custom)
	}
	if b, _ := res.Find("moon-b"); b.Moon.EffectiveRole() != RoleWorker {
		t.Errorf("global role lost: %+v", b.Moon)
	}
}

func TestCustomRoleInvalid(t *testing.T) {
	for _, c := range []struct {
		name, roles, role, field, code string
	}{
		{"unknown name", "", "role: reviewer\n", "role", CodeInvalidRole},
		{"widens tool", "reviewer: {base: watcher, tools: [gh/merge_pr]}", "role: reviewer\n", "roles.reviewer.tools.0", CodeRoleWidens},
		{"widens script", "reviewer: {base: watcher, scripts: [lint, fix]}", "role: reviewer\n", "roles.reviewer.scripts.1", CodeRoleWidens},
		{"read_only worker widens", "reviewer: {base: worker, read_only: true, scripts: [fix]}", "role: reviewer\n", "roles.reviewer.scripts.0", CodeRoleWidens},
		{"orchestrator base", "boss: {base: orchestrator}", "role: boss\n", "roles.boss.base", ""},
		{"base is a custom role", "a: {base: b}\n  b: {base: a}", "role: a\n", "roles.a.base", ""},
		{"self cycle", "a: {base: a}", "role: a\n", "roles.a.base", ""},
		{"shadows a built-in", "watcher: {base: worker}", "role: watcher\n", "roles", ""},
		{"bad tool entry", "reviewer: {base: watcher, tools: [get_pr]}", "role: reviewer\n", "roles.reviewer.tools.0", ""},
		{"write access", "reviewer: {base: watcher}", "role: reviewer\naccess: write\n", "access", CodeInvalidAccess},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			settings := "apiVersion: moons/v1\n"
			if c.roles != "" {
				settings += "roles:\n  " + c.roles + "\n"
			}
			write(t, dir, map[string]string{"moons.yaml": settings, "moons/a/moon.yaml": moon("moon-a", c.role+reviewerTools)})
			res := load(t, Root{dir, SourceProject})
			found := false
			for _, is := range res.Issues {
				if strings.HasPrefix(is.Field, c.field) && (c.code == "" || is.Code == c.code) {
					found = true
				}
			}
			if !found {
				t.Errorf("want an issue at %s (%s), got %+v", c.field, c.code, res.Issues)
			}
			if c.field != "role" && c.field != "access" && c.code == "" {
				return // the moons.yaml itself is refused; the moon then has an unknown role
			}
			if len(res.Moons) == 1 && res.Moons[0].Valid {
				t.Error("moon is marked valid")
			}
		})
	}
}

// A read-only worker role passes when what it lists is marked read_only, and
// files without roles: are untouched (TestRoles covers the built-ins).
func TestCustomRoleNarrowingIsValid(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"moons.yaml":        "apiVersion: moons/v1\nroles:\n  docs: {base: worker, read_only: true, tools: [gh/get_pr], scripts: [lint]}\n  fixer: {base: worker, scripts: [fix]}\n",
		"moons/a/moon.yaml": moon("moon-a", "role: docs\n"+reviewerTools),
		"moons/b/moon.yaml": moon("moon-b", "role: fixer\naccess: write\n"+reviewerTools),
	})
	if res := load(t, Root{dir, SourceProject}); !res.OK() {
		t.Errorf("issues %v", res.Issues)
	}
}

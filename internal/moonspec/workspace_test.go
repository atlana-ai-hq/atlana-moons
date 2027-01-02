package moonspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const goodWorkspace = `apiVersion: moons/v1
kind: Workspace
id: acme
projects:
  app:
    path: app
    remote: github.com/acme/app
    plan: plans/app-plan
  site:
    path: site
`

func TestLoadWorkspace(t *testing.T) {
	load := func(t *testing.T, text string) (*Workspace, []Issue) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, WorkspaceFile), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return LoadWorkspace(dir)
	}
	w, issues := load(t, goodWorkspace)
	if len(issues) > 0 || w.ID != "acme" || len(w.Projects) != 2 || w.Projects["app"].Plan != "plans/app-plan" {
		t.Fatalf("%+v %v", w, issues)
	}
	for name, c := range map[string]struct{ old, new, says string }{
		"unknown field":         {"kind: Workspace", "kind: Workspace\nrun: true", "run"},
		"unknown project field": {"    path: site", "    path: site\n    clone: yes", "projects.site"},
		"repeated name":         {"  site:", "  app:", `"app"`},
		"newer version":         {"moons/v1", "moons/v2", "apiVersion"},
		"other kind":            {"Workspace", "team", "kind"},
		"no kind":               {"kind: Workspace\n", "", "kind"},
		"no id":                 {"id: acme\n", "", "id"},
		"no path":               {"path: site", "plan: x", "projects.site"},
		"bad name":              {"  site:", "  Site/x:", "Site/x"},
		"password in remote":    {"github.com/acme/app", "me:pw@github.com/acme/app", "projects.app.remote"},
		"not YAML":              {"projects:", "projects: [", "YAML"},
		"empty":                 {goodWorkspace, "", "projects"},
	} {
		t.Run(name, func(t *testing.T) {
			w, issues := load(t, strings.Replace(goodWorkspace, c.old, c.new, 1))
			if w != nil || len(issues) == 0 {
				t.Fatalf("it was accepted: %+v", w)
			}
			all := ""
			for _, is := range issues {
				if is.Code != CodeWorkspaceInvalid {
					t.Errorf("code %q", is.Code)
				}
				all += is.String() + "\n"
			}
			if !strings.Contains(all, c.says) {
				t.Errorf("doesn't name %q: %s", c.says, all)
			}
		})
	}
}

func TestLoadWorkspaceNeedsAPlainFile(t *testing.T) {
	dir := t.TempDir()
	if _, issues := LoadWorkspace(dir); len(issues) != 1 || issues[0].Code != CodeWorkspaceMissing {
		t.Errorf("missing: %v", issues)
	}
	if err := os.Mkdir(filepath.Join(dir, WorkspaceFile), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, issues := LoadWorkspace(dir); len(issues) != 1 || issues[0].Code != CodeWorkspaceInvalid {
		t.Errorf("a folder: %v", issues)
	}
}

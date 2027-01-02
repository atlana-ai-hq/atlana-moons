//go:build unix

package cli

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const workspaceYAML = `apiVersion: moons/v1
kind: Workspace
id: acme
projects:
  app:
    path: app
    plan: plans/app-plan
  broken:
    path: gone
  site:
    path: site
    plan: plans/notes
`

// workspaceEnv is a folder with two repositories and a plan, outside Git.
// serveEnv's project becomes the project app.
func workspaceEnv(t *testing.T) (Env, string) {
	t.Helper()
	env := serveEnv(t)
	root := t.TempDir()
	app := filepath.Join(root, "app")
	if err := os.CopyFS(app, os.DirFS(env.Cwd)); err != nil {
		t.Fatal(err)
	}
	put(t, root, map[string]string{
		"moons-workspace.yaml":                  workspaceYAML,
		"site/index.html":                       "hello",
		"plans/app-plan/plan.yml":               "version: 2\n",
		"plans/app-plan/stories/US-1/README.md": "# US-1",
		"plans/notes/README.md":                 "notes",
	})
	for _, d := range []string{app, filepath.Join(root, "site")} {
		for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."}, {"commit", "-q", "-m", "one"}} {
			cmd := exec.Command("git", append([]string{"-C", d, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v %s", args, err, out)
			}
		}
	}
	put(t, root, map[string]string{"site/new.txt": "x"})
	short := env.Getenv // where serveEnv keeps its sockets
	env.Cwd, env.LookPath, env.Run = root, exec.LookPath, SystemRunner
	env.Getenv = func(k string) string {
		if short != nil && short(k) != "" {
			return short(k)
		}
		return os.Getenv(k)
	}
	return env, root
}

// diskState is every file below root with its bytes, mode and time.
func diskState(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		sum := ""
		if fi.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum = fmt.Sprintf("%x", sha256.Sum256(b))
		}
		out[p] = fmt.Sprintf("%s %s %s", fi.Mode(), fi.ModTime(), sum)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameDisk(t *testing.T, when string, a, b map[string]string) {
	t.Helper()
	for p := range a {
		if a[p] != b[p] {
			t.Errorf("%s: %s changed: %q, then %q", when, p, a[p], b[p])
		}
	}
	for p := range b {
		if _, ok := a[p]; !ok {
			t.Errorf("%s: %s is new", when, p)
		}
	}
}

func TestWorkspaceDoctor(t *testing.T) {
	env, root := workspaceEnv(t)
	before := diskState(t, root)
	code, js, errOut := run(env, "workspace", "doctor", "--json")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	var r workspaceReport
	if err := json.Unmarshal([]byte(js), &r); err != nil {
		t.Fatal(err)
	}
	if r.OK || r.Workspace != "acme" || len(r.Projects) != 3 {
		t.Fatalf("report: %s", js)
	}
	app, broken, site := r.Projects[0], r.Projects[1], r.Projects[2]
	if s := app.State; !app.OK || s == nil || s.Branch != "main" || s.Changed != 0 || s.Plan != PlanReady || s.Project.State != StateReady || len(s.Project.Moons) == 0 || s.Serving {
		t.Errorf("app: %+v %+v", app, app.State)
	}
	if broken.OK || broken.State != nil || len(broken.Issues) != 1 {
		t.Errorf("broken: %+v", broken)
	}
	if s := site.State; !site.OK || s == nil || s.Changed != 1 || s.Plan != PlanPeopleOnly || s.Project.State != StateNoMoons {
		t.Errorf("site: %+v %+v", site, site.State)
	}
	_, text, _ := run(env, "workspace", "doctor")
	for _, want := range []string{"workspace acme", "app (app): ok", "broken (gone): can't be used", "path: there is no folder gone", "changed files: 1", "for people only", "Not checked"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if code, text, _ := run(env, "workspace", "validate"); code != ExitInvalid || strings.Contains(text, "branch:") {
		t.Errorf("validate with a missing folder: %d %s", code, text)
	}
	env.Cwd = t.TempDir()
	if code, _, _ := run(env, "workspace", "doctor", "--root", root); code != ExitOK {
		t.Errorf("--root: %d", code)
	}
	sameDisk(t, "after the commands", before, diskState(t, root))
}

// A server in one project is seen, and neither command changes anything there.
func TestWorkspaceDoctorWhileServing(t *testing.T) {
	env, root := workspaceEnv(t)
	served := env
	served.Cwd = filepath.Join(root, "app")
	srv := startServe(t, served)
	defer srv.shutdown(t)
	before := diskState(t, root)
	for range 3 {
		_, js, _ := run(env, "workspace", "doctor", "--json")
		var r workspaceReport
		if err := json.Unmarshal([]byte(js), &r); err != nil {
			t.Fatal(err)
		}
		if !r.Projects[0].State.Serving || r.Projects[2].State.Serving {
			t.Errorf("serving: app %v, site %v", r.Projects[0].State.Serving, r.Projects[2].State.Serving)
		}
		run(env, "workspace", "validate")
	}
	sameDisk(t, "while serving", before, diskState(t, root))
}

func TestWorkspaceRefusals(t *testing.T) {
	env, root := workspaceEnv(t)
	good := strings.Replace(workspaceYAML, "  broken:\n    path: gone\n", "", 1)
	put(t, root, map[string]string{"moons-workspace.yaml": good})
	if code, out, errOut := run(env, "workspace", "validate"); code != ExitOK {
		t.Errorf("a good file: %d %s %s", code, out, errOut)
	}
	put(t, root, map[string]string{"moons-workspace.yaml": good + "extra: 1\n"})
	for _, cmd := range []string{"validate", "doctor"} {
		if code, out, _ := run(env, "workspace", cmd); code != ExitInvalid || !strings.Contains(out, "extra") {
			t.Errorf("%s: %d %s", cmd, code, out)
		}
	}
	env.Cwd = t.TempDir()
	if code, out, _ := run(env, "workspace", "validate"); code != ExitInvalid || !strings.Contains(out, "no workspace file here") {
		t.Errorf("no file: %d %s", code, out)
	}
	for _, args := range [][]string{{}, {"run"}, {"doctor", "extra"}} {
		if code, _, errOut := run(env, append([]string{"workspace"}, args...)...); code != ExitInvalid || !strings.Contains(errOut, "usage") {
			t.Errorf("%v: %d %s", args, code, errOut)
		}
	}
}

// The other commands don't read a workspace's file, not even a broken one.
func TestWorkspaceFileChangesNothingElse(t *testing.T) {
	env, root := workspaceEnv(t)
	env.Cwd = filepath.Join(root, "app")
	outputs := func() string {
		all := ""
		for _, args := range [][]string{{"validate"}, {"ls"}, {"doctor", "--json"}, {"tasks"}} {
			code, out, errOut := run(env, args...)
			all += fmt.Sprint(args, code, out, errOut)
		}
		return all
	}
	before := outputs()
	put(t, env.Cwd, map[string]string{"moons-workspace.yaml": "not: [valid"})
	if after := outputs(); after != before {
		t.Errorf("before:\n%s\nafter:\n%s", before, after)
	}
}

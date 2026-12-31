package cli

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// setupEnv is an empty project folder with claude connected and a fake git
// and atlana: rev-parse fails until git init made .git.
func setupEnv(t *testing.T, tools ...string) Env {
	t.Helper()
	env := claudeEnv(t, "connected")
	env.GlobalDir = filepath.Join(t.TempDir(), "global")
	env.Cwd = t.TempDir()
	look, claude := env.LookPath, env.Run
	on := map[string]bool{}
	for _, n := range tools {
		on[n] = true
	}
	env.LookPath = func(name string) (string, error) {
		if on[name] {
			return "/fake/bin/" + name, nil
		}
		return look(name)
	}
	env.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		switch name {
		case "git":
			if args[0] == "--version" {
				return []byte("git version 2.50.0\n"), nil
			}
			dir := args[1]
			switch args[2] {
			case "rev-parse":
				if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
					return []byte("fatal: not a git repository"), errors.New("exit status 128")
				}
				return []byte("true\n"), nil
			case "init":
				return nil, os.Mkdir(filepath.Join(dir, ".git"), 0o755)
			}
		case "station":
			return []byte("station 0.1.29 · spec atlana/v1\n"), nil
		case "atlana":
			return []byte("atlana 0.1.18 · spec atlana/v1\n"), nil
		}
		return claude(ctx, name, args...)
	}
	return env
}

func exampleTeam() string {
	p, _ := filepath.Abs(filepath.Join("..", "..", "examples", "team.yaml"))
	return p
}

func TestInitWritesAValidProject(t *testing.T) {
	env := setupEnv(t, "git")
	code, out, errOut := run(env, "init", "--team", exampleTeam())
	if code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	for _, f := range []string{".git", ".moons/moons.yaml", ".moons/moons/lead/moon.yaml", ".moons/moons/qa/moon.yaml"} {
		if _, err := os.Stat(filepath.Join(env.Cwd, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	if !strings.Contains(out, "started a git repository") || !strings.Contains(out, "/goal <what to build> for lead") {
		t.Errorf("out: %s", out)
	}
	ig, _ := os.ReadFile(filepath.Join(env.Cwd, ".gitignore"))
	if string(ig) != ".moons/state/\n" {
		t.Errorf(".gitignore: %q", ig)
	}
	if code, out, _ := run(env, "validate"); code != ExitOK {
		t.Fatalf("validate exit %d: %s", code, out)
	}
	entries, _ := os.ReadDir(env.Cwd)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".moons-init-") {
			t.Errorf("staging folder left: %s", e.Name())
		}
	}
	// Run again: nothing is replaced without --force; .gitignore keeps one line.
	if code, _, errOut := run(env, "init", "--team", exampleTeam()); code != ExitError || !strings.Contains(errOut, "already exists") {
		t.Fatalf("second init exit %d: %s", code, errOut)
	}
	if code, out, errOut := run(env, "init", "--team", exampleTeam(), "--force"); code != ExitOK || strings.Contains(out, "started a git") {
		t.Fatalf("--force exit %d: %s %s", code, out, errOut)
	}
	if ig, _ := os.ReadFile(filepath.Join(env.Cwd, ".gitignore")); string(ig) != ".moons/state/\n" {
		t.Errorf(".gitignore after --force: %q", ig)
	}
}

func TestInitDryRunAndJSON(t *testing.T) {
	env := setupEnv(t, "git")
	code, out, errOut := run(env, "init", "--team", exampleTeam(), "--dry-run", "--json")
	if code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	var r initResult
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatal(err)
	}
	if !r.OK || !r.DryRun || len(r.Files) != 5 || r.Default != "lead" || len(r.Moons) != 4 || r.Next == "" {
		t.Fatalf("result: %+v", r)
	}
	entries, _ := os.ReadDir(env.Cwd)
	if len(entries) != 0 {
		t.Fatalf("dry run wrote %v", entries)
	}
}

func TestInitPlanLinkAndExistingRepo(t *testing.T) {
	env := setupEnv(t, "git")
	os.Mkdir(filepath.Join(env.Cwd, ".git"), 0o755)
	os.WriteFile(filepath.Join(env.Cwd, ".gitignore"), []byte("node_modules"), 0o644)
	team := filepath.Join(t.TempDir(), "team.yaml")
	os.WriteFile(team, []byte("apiVersion: moons/v1\nplan: ../app-plan\nmoons:\n  - name: lead\n    provider: claude\n    role: orchestrator\n    purpose: p\n    tasks: [t]\n"), 0o644)
	code, out, errOut := run(env, "init", "--team", team)
	if code != ExitOK || strings.Contains(out, "started a git") || !strings.Contains(out, "/distribute") {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if b, _ := os.ReadFile(filepath.Join(env.Cwd, ".atlana", "plan")); string(b) != "../app-plan\n" {
		t.Errorf("plan pointer: %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(env.Cwd, ".gitignore")); string(b) != "node_modules\n.moons/state/\n" {
		t.Errorf(".gitignore: %q", b)
	}
}

func TestInitRefusalsWriteNothing(t *testing.T) {
	cases := map[string]struct {
		body string
		code int
		want string
	}{
		"invalid spec": {"apiVersion: moons/v1\nmoons: []\n", ExitInvalid, moonspec.CodeTeamInvalid},
		"provider":     {"apiVersion: moons/v1\nmoons:\n  - name: m1\n    provider: grok\n    purpose: p\n    tasks: [t]\n", ExitNotConnected, CodeProviderUnavailable},
		"moon check":   {"apiVersion: moons/v1\nmoons:\n  - name: m1\n    provider: claude\n    purpose: p\n    tasks: [t]\n    max_tokens: 5\n", ExitInvalid, "context.max_tokens"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			env := setupEnv(t, "git")
			team := filepath.Join(t.TempDir(), "team.yaml")
			os.WriteFile(team, []byte(c.body), 0o644)
			code, out, _ := run(env, "init", "--team", team, "--json")
			if code != c.code || !strings.Contains(out, c.want) {
				t.Fatalf("exit %d: %s", code, out)
			}
			if entries, _ := os.ReadDir(env.Cwd); len(entries) != 0 {
				t.Fatalf("wrote %v", entries)
			}
		})
	}
}

func TestDoctor(t *testing.T) {
	env := setupEnv(t, "git", "station")
	report := func() doctorReport {
		t.Helper()
		code, out, errOut := run(env, "doctor", "--json")
		if code != ExitOK {
			t.Fatalf("exit %d: %s %s", code, out, errOut)
		}
		if strings.Contains(out, "someone@example.com") {
			t.Fatal("doctor printed an account detail")
		}
		var r doctorReport
		if err := json.Unmarshal([]byte(out), &r); err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := report()
	if !r.Tools["git"].Found || r.Tools["station"].Version != "station 0.1.29 · spec atlana/v1" || r.Project.State != StateNoGit {
		t.Fatalf("report: %+v", r)
	}
	usable := false
	for _, p := range r.Providers {
		if p.Provider == "claude" && p.Auth == "subscription" && p.Connected {
			usable = true
		}
	}
	if !usable {
		t.Errorf("claude not usable: %+v", r.Providers)
	}
	os.Mkdir(filepath.Join(env.Cwd, ".git"), 0o755)
	if r := report(); r.Project.State != StateNoMoons {
		t.Fatalf("state %s", r.Project.State)
	}
	if code, _, errOut := run(env, "init", "--team", exampleTeam()); code != ExitOK {
		t.Fatal(errOut)
	}
	if r := report(); r.Project.State != StateReady || r.Project.Orchestrator != "lead" || len(r.Project.Moons) != 4 {
		t.Fatalf("project %+v", r.Project)
	}
	os.WriteFile(filepath.Join(env.Cwd, ".moons", "moons", "qa", "moon.yaml"), []byte("apiVersion: moons/v1\nname: qa\n"), 0o644)
	if r := report(); r.Project.State != StateInvalid || len(r.Project.Issues) == 0 {
		t.Fatalf("project %+v", r.Project)
	}
	if code, out, _ := run(env, "doctor"); code != ExitOK || !strings.Contains(out, "project: invalid") || !strings.Contains(out, "station: station 0.1.29") {
		t.Fatalf("text: %s", out)
	}
}

// The JSON keeps the old "atlana" key, which installed moons-setup skills
// read, and an old Station is still found under its old name.
func TestDoctorFindsStationByEitherName(t *testing.T) {
	for binary, version := range map[string]string{"station": "station 0.1.29 · spec atlana/v1", "atlana": "atlana 0.1.18 · spec atlana/v1"} {
		code, out, _ := run(setupEnv(t, "git", binary), "doctor", "--json")
		var r doctorReport
		if err := json.Unmarshal([]byte(out), &r); err != nil || code != ExitOK {
			t.Fatalf("%s: exit %d %v", binary, code, err)
		}
		want := doctorTool{Found: true, Version: version}
		if r.Tools["station"] != want || r.Tools["atlana"] != want {
			t.Errorf("%s: %+v", binary, r.Tools)
		}
	}
}

func TestDoctorWithoutTools(t *testing.T) {
	env := setupEnv(t)
	env.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	code, out, _ := run(env, "doctor", "--json")
	var r doctorReport
	json.Unmarshal([]byte(out), &r)
	if code != ExitOK || r.Tools["git"].Found || r.Tools["station"].Found || r.Tools["atlana"].Found || r.Project.State != StateNoGit {
		t.Fatalf("exit %d: %s", code, out)
	}
}

func TestMoveTeamUndoesOnFailure(t *testing.T) {
	stage, project := t.TempDir(), t.TempDir()
	put(t, stage, map[string]string{"moons.yaml": "new", "moons/a/moon.yaml": "new a"})
	put(t, project, map[string]string{"moons.yaml": "old"})
	// moons/b is missing from the stage, so its move fails after two worked.
	err := moveTeam(stage, project, []string{"moons.yaml", "moons/a/moon.yaml", "moons/b/moon.yaml"})
	if err == nil {
		t.Fatal("the move should fail")
	}
	if b, _ := os.ReadFile(filepath.Join(project, "moons.yaml")); string(b) != "old" {
		t.Errorf("moons.yaml is %q, want the old one back", b)
	}
	for _, p := range []string{"moons/a/moon.yaml", "moons/a", "moons.yaml.init-old"} {
		if _, err := os.Stat(filepath.Join(project, p)); err == nil {
			t.Errorf("%s left behind", p)
		}
	}
}

func TestInitForceChecksTheWholeProject(t *testing.T) {
	env := setupEnv(t, "git")
	if code, _, errOut := run(env, "init", "--team", exampleTeam()); code != ExitOK {
		t.Fatal(errOut)
	}
	// A new team without an orchestrator named lead keeps the old moons
	// beside it; its default must still be a valid orchestrator of the whole.
	team := filepath.Join(t.TempDir(), "team.yaml")
	os.WriteFile(team, []byte("apiVersion: moons/v1\norchestrator: {default: boss}\nmoons:\n  - name: boss\n    provider: claude\n    role: orchestrator\n    purpose: p\n    tasks: [t]\n"), 0o644)
	if code, out, errOut := run(env, "init", "--team", team, "--force"); code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	// One whose channel only the old moons.yaml declared fails as a whole
	// project: the new moons.yaml replaces the old and drops #web.
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	os.WriteFile(bad, []byte("apiVersion: moons/v1\nmoons:\n  - name: lead\n    provider: claude\n    role: orchestrator\n    purpose: p\n    tasks: [t]\n"), 0o644)
	code, _, errOut := run(env, "init", "--team", bad, "--force")
	if code != ExitInvalid || !strings.Contains(errOut, "#web") {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if b, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons", "lead", "moon.yaml")); !strings.Contains(string(b), "Turn a goal into a plan") {
		t.Fatal("a failed --force changed lead")
	}
}

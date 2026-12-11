package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func moonFile(name, model string) string {
	return "apiVersion: moons/v1\nname: " + name + "\nprovider: claude\nmodel: " + model +
		"\ncontext:\n  max_tokens: 60000\ngoals:\n  purpose: p\n  tasks: [t]\n"
}

func put(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// moonsEnv has a global root and a project in Cwd; paths are replaced in output.
func moonsEnv(t *testing.T) Env {
	env := claudeEnv(t, "connected")
	env.GlobalDir = filepath.Join(t.TempDir(), "global")
	env.Cwd = t.TempDir()
	put(t, env.GlobalDir, map[string]string{
		"moons/moon-a/moon.yaml": moonFile("moon-a", "global"),
		"moons/moon-g/moon.yaml": moonFile("moon-g", "global"),
	})
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/moon-a/moon.yaml": moonFile("moon-a", "project"),
	})
	return env
}

func clean(env Env, s string) string {
	s = strings.ReplaceAll(s, env.GlobalDir, "$GLOBAL")
	return strings.ReplaceAll(s, env.Cwd, "$CWD")
}

func TestValidateDefaultRoots(t *testing.T) {
	env := moonsEnv(t)
	code, out, _ := run(env, "validate")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, out)
	}
	golden(t, "validate-ok", clean(env, out))
}

func TestValidateInvalid(t *testing.T) {
	env := moonsEnv(t)
	put(t, filepath.Join(env.Cwd, "bad"), map[string]string{
		"moons/x/moon.yaml": "apiVersion: moons/v1\nname: moon-x\nprovider: gpt\ncontext: {max_tokens: 60000}\n" +
			"goals: {purpose: p, tasks: [t]}\nskills: [skills/none]\nscripts: [{name: s, run: ../../../evil.sh}]\n",
	})
	code, out, _ := run(env, "validate", "bad")
	if code != ExitInvalid {
		t.Fatalf("exit %d, want %d", code, ExitInvalid)
	}
	golden(t, "validate-invalid", clean(env, out))
	for _, want := range []string{":provider: ", ":skills.0: ", ":scripts.0.run: "} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q", want)
		}
	}
	_, js, _ := run(env, "validate", "--json", "bad")
	golden(t, "validate-invalid.json", clean(env, js))
}

func TestLs(t *testing.T) {
	env := moonsEnv(t)
	code, out, _ := run(env, "ls")
	if code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	golden(t, "ls", clean(env, out))
	_, js, _ := run(env, "ls", "--json")
	golden(t, "ls.json", clean(env, js))

	empty := claudeEnv(t, "connected")
	empty.Cwd = t.TempDir()
	if _, out, _ := run(empty, "ls"); !strings.Contains(out, "no moons found") {
		t.Errorf("empty ls: %q", out)
	}
}

func TestRolesInValidateAndLs(t *testing.T) {
	env := moonsEnv(t)
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/moon-o/moon.yaml": moonFile("moon-o", "m") + "role: orchestrator\n",
		"moons/moon-w/moon.yaml": moonFile("moon-w", "m") + "role: watcher\n",
	})
	code, out, _ := run(env, "validate")
	if code != ExitOK {
		t.Fatalf("exit %d: %s", code, out)
	}
	golden(t, "validate-roles", clean(env, out))
	_, js, _ := run(env, "validate", "--json")
	golden(t, "validate-roles.json", clean(env, js))
	_, out, _ = run(env, "ls")
	golden(t, "ls-roles", clean(env, out))
}

func TestValidateInvalidRole(t *testing.T) {
	env := moonsEnv(t)
	put(t, filepath.Join(env.Cwd, "bad"), map[string]string{
		"moons/x/moon.yaml": moonFile("moon-x", "m") + "role: boss\n",
	})
	code, out, _ := run(env, "validate", "bad")
	if code != ExitInvalid {
		t.Fatalf("exit %d, want %d", code, ExitInvalid)
	}
	golden(t, "validate-invalid-role", clean(env, out))
	_, js, _ := run(env, "validate", "--json", "bad")
	golden(t, "validate-invalid-role.json", clean(env, js))
}

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// US-32: moons add names a shared moon's role, warns when it has none, and
// --role sets it in the installed copy only.
func TestAddMoonRole(t *testing.T) {
	cat := `{"v":1,"entries":[
 {"name":"moon-kit","kind":"moon","source":"github:acme/kit@v1","description":"Lints Go code.","author":"acme","role":"watcher"},
 {"name":"tools","kind":"pack","source":"github:acme/kit//packs/tools@main","description":"A pack."}]}`
	down := false
	withRole := strings.Replace(kitMoon, "provider: claude\n", "provider: claude\n# keep this comment\nrole: watcher\n", 1)
	tb := gz(t, map[string]string{"moons/moon-kit/moon.yaml": withRole, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\n"})
	env := constellationsEnv(t, tb, &cat, &down)

	if _, out, _ := run(env, "search", "lint"); !strings.Contains(out, "ROLE") || !strings.Contains(out, "watcher") {
		t.Fatalf("search: %q", out)
	}
	code, _, errOut := runIn(env, "n\n", "add", "moon-kit")
	if code != ExitOK || !strings.Contains(errOut, "(moon, role watcher)") {
		t.Fatalf("question: %d %q", code, errOut)
	}
	if code, out, e := runIn(env, "", "add", "moon-kit", "--yes", "--role", "worker"); code != ExitOK {
		t.Fatalf("--role: %d %q %q", code, out, e)
	}
	b, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons", "moon-kit", "moon.yaml"))
	want := strings.Replace(withRole, "role: watcher\n", "role: worker\n", 1)
	if string(b) != want {
		t.Fatalf("only the role line should change:\n%s\nwant:\n%s", b, want)
	}
	if code, _, e := run(env, "add", "moon-kit", "--yes", "--force", "--role", "boss"); code != ExitInvalid || !strings.Contains(e, "invalid_role") {
		t.Errorf("bad role: %d %q", code, e)
	}
	if code, _, e := run(env, "add", "tools", "--to", "moon-kit", "--role", "worker"); code != ExitInvalid || !strings.Contains(e, "a pack takes the role") {
		t.Errorf("pack with --role: %d %q", code, e)
	}
}

func TestAddMoonWithoutRoleWarns(t *testing.T) {
	cat, down := catalogueJSON, false
	tb := gz(t, map[string]string{"moons/moon-kit/moon.yaml": kitMoon, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\n"})
	env := constellationsEnv(t, tb, &cat, &down)
	code, _, errOut := runIn(env, "n\n", "add", "moon-kit")
	if code != ExitOK || !strings.Contains(errOut, "moon-kit sets no role, so nothing limits what it can do") || !strings.Contains(errOut, "(moon)") {
		t.Fatalf("%d %q", code, errOut)
	}
	if code, _, e := runIn(env, "", "add", "moon-kit", "--yes", "--role", "orchestrator"); code != ExitOK {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons", "moon-kit", "moon.yaml"))
	if !strings.Contains(string(b), "provider: claude\nrole: orchestrator\n") {
		t.Fatalf("role not added after provider:\n%s", b)
	}
	if code, out, e := run(env, "validate"); code != ExitOK {
		t.Fatalf("validate: %s%s", out, e)
	}
}

package cli

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/sources"
)

const catalogueJSON = `{"v":1,"entries":[
 {"name":"moon-kit","kind":"moon","source":"github:acme/kit@v1","description":"Lints Go code.","tags":["go","lint"],"author":"acme"},
 {"name":"tools","kind":"pack","source":"github:acme/kit//packs/tools@main","description":"Greeting skill and atlana MCP.","tags":["mcp"]}
]}`

// constellationsEnv serves acme/kit and atlana-ai-hq/constellations.
func constellationsEnv(t *testing.T, tarball []byte, catalogue *string, down *bool) Env {
	env := sourcesEnv(t, &tarball)
	env.DataDir = t.TempDir()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if *down {
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/acme/kit/commits/"), strings.HasPrefix(r.URL.Path, "/repos/atlana-ai-hq/constellations/commits/"):
			w.Write([]byte(commit))
		case r.URL.Path == "/acme/kit/tar.gz/"+commit:
			w.Write(tarball)
		case r.URL.Path == "/atlana-ai-hq/constellations/tar.gz/"+commit:
			w.Write(gz(t, map[string]string{"constellations.json": *catalogue}))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	env.Sources = &sources.Fetcher{API: srv.URL, Code: srv.URL, Hosts: []string{u.Host}}
	return env
}

func runIn(env Env, stdin string, args ...string) (int, string, string) {
	var o, e bytes.Buffer
	a := &App{Stdout: &o, Stderr: &e, Stdin: strings.NewReader(stdin), Env: env}
	code := a.Run(args)
	return code, o.String(), e.String()
}

func TestSearch(t *testing.T) {
	cat, down := catalogueJSON, false
	env := constellationsEnv(t, nil, &cat, &down)
	code, out, errOut := run(env, "search", "lint")
	if code != ExitOK || !strings.Contains(out, "moon-kit") || strings.Contains(out, "tools ") || !strings.Contains(out, "github:acme/kit@v1") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	if _, out, _ := run(env, "search", "--kind", "pack"); !strings.Contains(out, "tools") || strings.Contains(out, "moon-kit") {
		t.Errorf("kind: %q", out)
	}
	if _, out, _ := run(env, "search", "nothing-like-this"); !strings.Contains(out, "nothing in Constellations matches") {
		t.Errorf("no match: %q", out)
	}
	if _, out, _ := run(env, "search", "--json"); !strings.HasPrefix(strings.TrimSpace(out), "[") || !strings.Contains(out, `"kind": "pack"`) {
		t.Errorf("json: %q", out)
	}
	// Offline: the cache answers and says how old it is.
	down = true
	cat = `{"v":1,"entries":[]}`
	if code, out, errOut := run(env, "search", "lint", "--refresh"); code != ExitOK || !strings.Contains(out, "moon-kit") || !strings.Contains(errOut, "offline") {
		t.Errorf("offline: %d %q %q", code, out, errOut)
	}
	os.RemoveAll(filepath.Join(env.DataDir, "cache"))
	if code, _, errOut := run(env, "search", "lint"); code != ExitError || !strings.Contains(errOut, "can't read Constellations") {
		t.Errorf("no cache, no network: %d %q", code, errOut)
	}
}

func TestAddByName(t *testing.T) {
	cat, down := catalogueJSON, false
	tb := gz(t, map[string]string{"moons/moon-kit/moon.yaml": kitMoon, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\n"})
	env := constellationsEnv(t, tb, &cat, &down)

	code, out, errOut := runIn(env, "n\n", "add", "moon-kit")
	if code != ExitOK || !strings.Contains(out, "Nothing was installed") || !strings.Contains(errOut, "by acme from github:acme/kit@v1 at 89abcdef0123") || !strings.Contains(errOut, "untrusted") {
		t.Fatalf("declined: %d %q %q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(env.Cwd, ".moons", "moons", "moon-kit")); !os.IsNotExist(err) {
		t.Fatal("installed after a no")
	}

	if code, out, errOut := runIn(env, "y\n", "add", "moon-kit"); code != ExitOK || !strings.Contains(out, "installed moon-kit") {
		t.Fatalf("accepted: %d %q %q", code, out, errOut)
	}
	b, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons.lock"))
	if !strings.Contains(string(b), `"constellation": "moon-kit"`) || !strings.Contains(string(b), commit) {
		t.Errorf("lock:\n%s", b)
	}

	if code, _, errOut := run(env, "add", "nobody-here"); code != ExitInvalid || !strings.Contains(errOut, "moons search nobody-here") {
		t.Errorf("unknown: %d %q", code, errOut)
	}
	if code, _, errOut := run(env, "add", "tools", "--yes"); code != ExitInvalid || !strings.Contains(errOut, "--to <moon>") {
		t.Errorf("pack without --to: %d %q", code, errOut)
	}
}

func TestCustomConstellations(t *testing.T) {
	cat, down := catalogueJSON, false
	env := constellationsEnv(t, nil, &cat, &down)
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\nconstellations: github:acme/stars\n"})
	if code, _, errOut := run(env, "search"); code != ExitError || !strings.Contains(errOut, "not found") {
		t.Errorf("the setting must pick the repo: %d %q", code, errOut)
	}
}

func TestPublish(t *testing.T) {
	env := claudeEnv(t, "connected")
	env.Cwd = t.TempDir()
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons/moon-a/moon.yaml": moonFile("moon-a", "project")})
	code, out, errOut := run(env, "publish", "moon-a", "--source", "github:me/moons//moons/moon-a@v1", "--tags", "go, review", "--author", "me")
	if code != ExitOK || !strings.Contains(out, `"name": "moon-a"`) || !strings.Contains(out, `"tags": [`) || !strings.Contains(errOut, "Nothing was sent") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	// The printed entry is accepted by `constellations check`.
	os.WriteFile(filepath.Join(env.Cwd, "constellations.json"), []byte(`{"v":1,"entries":[`+out+`]}`), 0o644)
	if code, out, _ := run(env, "constellations", "check"); code != ExitOK || !strings.Contains(out, "1 entries") {
		t.Errorf("check: %d %q", code, out)
	}
	if code, _, _ := run(env, "publish", "moon-a", "--source", "https://x"); code != ExitInvalid {
		t.Errorf("bad source accepted: %d", code)
	}
	if code, _, _ := run(env, "publish", "moon-a"); code != ExitInvalid {
		t.Errorf("no source: %d", code)
	}
	if code, _, _ := run(env, "publish", "nobody", "--source", "github:a/b"); code != ExitInvalid {
		t.Errorf("unknown moon: %d", code)
	}
}

func TestConstellationsCheck(t *testing.T) {
	env := claudeEnv(t, "connected")
	env.Cwd = t.TempDir()
	os.WriteFile(filepath.Join(env.Cwd, "c.json"), []byte(`{"v":1,"entries":[{"name":"ab","kind":"tool","source":"github:a/b","description":"x"}]}`), 0o644)
	if code, out, _ := run(env, "constellations", "check", "c.json"); code != ExitInvalid || !strings.Contains(out, "/entries/0/kind") {
		t.Errorf("%d %q", code, out)
	}
	if code, _, _ := run(env, "constellations"); code != ExitInvalid {
		t.Errorf("no subcommand: %d", code)
	}
}

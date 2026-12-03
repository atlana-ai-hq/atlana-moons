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
	if code != ExitOK || !strings.Contains(out, "moon-kit") || strings.Contains(out, "tools ") || !strings.Contains(out, "atlana-ai-hq/constellations") {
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

// teamEnv serves the public catalogue and a private team one (acme/stars)
// that keeps moon-team inside its own repo, plus moon-kit from acme/kit.
func teamEnv(t *testing.T) (Env, *[]string) {
	tb := gz(t, map[string]string{"moons/moon-kit/moon.yaml": kitMoon, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\n"})
	team := strings.Replace(kitMoon, "moon-kit", "moon-team", 1)
	starsTar := gz(t, map[string]string{
		"constellations.json": `{"v":1,"entries":[
		 {"name":"moon-team","kind":"moon","source":"./moons/moon-team","description":"Team lint."},
		 {"name":"moon-kit","kind":"moon","source":"github:acme/kit@v1","description":"Our pinned lint kit."}]}`,
		"moons/moon-team/moon.yaml":       team,
		"moons/moon-team/scripts/lint.sh": "#!/bin/sh\n",
	})
	pubTar := gz(t, map[string]string{"constellations.json": catalogueJSON})
	env := sourcesEnv(t, &tb)
	env.DataDir = t.TempDir()
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.URL.Path+" "+r.Header.Get("Authorization"))
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/"):
			w.Write([]byte(commit))
		case r.URL.Path == "/acme/kit/tar.gz/"+commit:
			w.Write(tb)
		case r.URL.Path == "/acme/stars/tar.gz/"+commit:
			w.Write(starsTar)
		case r.URL.Path == "/atlana-ai-hq/constellations/tar.gz/"+commit:
			w.Write(pubTar)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	env.Sources = &sources.Fetcher{API: srv.URL, Code: srv.URL, Hosts: []string{u.Host}}
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\nconstellations:\n  - github:atlana-ai-hq/constellations\n  - github:acme/stars\n"})
	return env, &auth
}

func TestTeamCatalogues(t *testing.T) {
	env, auth := teamEnv(t)
	code, out, errOut := run(env, "search", "lint")
	if code != ExitOK || !strings.Contains(out, "moon-team") || !strings.Contains(out, "acme/stars") || strings.Count(out, "moon-kit ") != 2 {
		t.Fatalf("search across both: %d %q %q", code, out, errOut)
	}
	// moon-kit is in both: the name alone is ambiguous.
	if code, _, errOut := run(env, "add", "moon-kit", "--yes"); code != ExitInvalid || !strings.Contains(errOut, "acme/stars/moon-kit") {
		t.Errorf("ambiguous: %d %q", code, errOut)
	}
	if code, out, errOut := run(env, "add", "acme/stars/moon-kit", "--yes"); code != ExitOK || !strings.Contains(out, "installed moon-kit") {
		t.Fatalf("picked: %d %q %q", code, out, errOut)
	}
	// An in-repo entry downloads the catalogue repo at its commit.
	if code, out, errOut := run(env, "add", "moon-team", "--yes"); code != ExitOK || !strings.Contains(out, "installed moon-team from github:acme/stars//moons/moon-team@"+commit) {
		t.Fatalf("in-repo: %d %q %q", code, out, errOut)
	}
	b, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons.lock"))
	if !strings.Contains(string(b), `"catalogue": "github:acme/stars"`) || !strings.Contains(string(b), `"constellation": "moon-team"`) {
		t.Errorf("lock:\n%s", b)
	}
	// The private catalogue is read with GITHUB_TOKEN, never stored.
	for _, a := range *auth {
		if strings.Contains(a, "stars") && !strings.HasSuffix(a, "Bearer secret-token") {
			t.Errorf("token not sent: %s", a)
		}
	}
	if strings.Contains(string(b), "secret-token") {
		t.Error("token stored")
	}
}

func TestPublishInto(t *testing.T) {
	env := claudeEnv(t, "connected")
	env.Cwd = t.TempDir()
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/moon-a/moon.yaml":       moonFile("moon-a", "project") + "scripts:\n  - name: lint\n    run: scripts/lint.sh\n",
		"moons/moon-a/scripts/lint.sh": "#!/bin/sh\n",
	})
	os.Chmod(filepath.Join(env.Cwd, ".moons", "moons", "moon-a", "scripts", "lint.sh"), 0o755)
	checkout := t.TempDir()
	os.WriteFile(filepath.Join(checkout, "constellations.json"), []byte(`{"v":1,"entries":[{"name":"other","kind":"pack","source":"github:a/b","description":"x"}]}`), 0o644)
	code, out, errOut := run(env, "publish", "moon-a", "--into", checkout, "--tags", "go")
	if code != ExitOK || !strings.Contains(out, "Nothing was pushed") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	if fi, err := os.Stat(filepath.Join(checkout, "moons", "moon-a", "scripts", "lint.sh")); err != nil || fi.Mode()&0o111 == 0 {
		t.Errorf("script not copied runnable: %v", err)
	}
	env.Cwd = checkout
	if code, out, _ := run(env, "constellations", "check"); code != ExitOK || !strings.Contains(out, "2 entries") {
		t.Errorf("check: %d %q", code, out)
	}
	// Publishing again updates the entry instead of adding a second one.
	env.Cwd = filepath.Dir(filepath.Join(checkout, "x"))
	b, _ := os.ReadFile(filepath.Join(checkout, "constellations.json"))
	if strings.Count(string(b), `"moon-a"`) != 1 || !strings.Contains(string(b), `"source": "./moons/moon-a"`) {
		t.Errorf("catalogue:\n%s", b)
	}
	if code, _, _ := run(env, "publish", "moon-a", "--into", checkout, "--source", "github:a/b"); code != ExitInvalid {
		t.Errorf("both flags: %d", code)
	}
}

func TestPublishIntoSecretsAndLinks(t *testing.T) {
	env := claudeEnv(t, "connected")
	env.Cwd = t.TempDir()
	moon := filepath.Join(env.Cwd, ".moons", "moons", "moon-a")
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/moon-a/moon.yaml": moonFile("moon-a", "project"),
		"moons/moon-a/.env":      "TOKEN=x\n",
	})
	checkout := t.TempDir()
	code, _, errOut := run(env, "publish", "moon-a", "--into", checkout)
	if code != ExitError || !strings.Contains(errOut, ".env") || !strings.Contains(errOut, "--allow-secret-files") {
		t.Fatalf("secret file: %d %q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(checkout, "moons", "moon-a")); !os.IsNotExist(err) {
		t.Error("copied despite the secret file")
	}
	for _, n := range []string{"a.pem", "b.key", "id_rsa", "credentials.json", ".env.local"} {
		if !isSecretName(n) {
			t.Errorf("%s not seen as a secret", n)
		}
	}
	if isSecretName("moon.yaml") {
		t.Error("moon.yaml seen as a secret")
	}

	// A hard-linked file is left out; --allow-secret-files copies .env.
	outside := filepath.Join(t.TempDir(), "private")
	os.WriteFile(outside, []byte("private"), 0o600)
	if err := os.Link(outside, filepath.Join(moon, "notes.md")); err != nil {
		t.Skip("hard links not supported:", err)
	}
	// An older copy is replaced as a whole.
	os.MkdirAll(filepath.Join(checkout, "moons", "moon-a"), 0o755)
	os.WriteFile(filepath.Join(checkout, "moons", "moon-a", "stale.txt"), nil, 0o644)
	if code, out, errOut := run(env, "publish", "moon-a", "--into", checkout, "--allow-secret-files"); code != ExitOK {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	dest := filepath.Join(checkout, "moons", "moon-a")
	if _, err := os.Stat(filepath.Join(dest, ".env")); err != nil {
		t.Error(".env not copied with --allow-secret-files")
	}
	if _, err := os.Stat(filepath.Join(dest, "notes.md")); !os.IsNotExist(err) {
		t.Error("hard-linked file copied")
	}
	if _, err := os.Stat(filepath.Join(dest, "stale.txt")); !os.IsNotExist(err) {
		t.Error("older copy not replaced")
	}
	entries, _ := os.ReadDir(filepath.Join(checkout, "moons"))
	if len(entries) != 1 {
		t.Errorf("temp folders left: %v", entries)
	}
}

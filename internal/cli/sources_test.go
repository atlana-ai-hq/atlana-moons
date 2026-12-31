package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/sources"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

const commit = "89abcdef0123456789abcdef0123456789abcdef"

func gz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	z := gzip.NewWriter(&buf)
	tw := tar.NewWriter(z)
	for name, body := range files {
		mode := int64(0o644)
		if strings.HasSuffix(name, ".sh") {
			mode = 0o755
		}
		tw.WriteHeader(&tar.Header{Name: "repo-89ab/" + name, Mode: mode, Size: int64(len(body)), Typeflag: tar.TypeReg})
		tw.Write([]byte(body))
	}
	tw.Close()
	z.Close()
	return buf.Bytes()
}

// github serves one repo whose tarball can change between calls.
func github(t *testing.T, tarball *[]byte) *sources.Fetcher {
	t.Helper()
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = append(auth, r.Header.Get("Authorization"))
		switch {
		case strings.HasPrefix(r.URL.Path, "/repos/acme/kit/commits/"):
			w.Write([]byte(commit))
		case r.URL.Path == "/acme/kit/tar.gz/"+commit:
			w.Write(*tarball)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		for _, a := range auth {
			if a != "Bearer secret-token" {
				t.Errorf("GITHUB_TOKEN not sent: %q", a)
			}
		}
	})
	u, _ := url.Parse(srv.URL)
	return &sources.Fetcher{API: srv.URL, Code: srv.URL, Hosts: []string{u.Host}}
}

const kitMoon = `apiVersion: moons/v1
name: moon-kit
provider: claude
context:
  max_tokens: 100000
goals:
  purpose: Lints things.
  tasks: [Lint]
scripts:
  - name: lint
    run: scripts/lint.sh
    when: lint
`

func sourcesEnv(t *testing.T, tarball *[]byte) Env {
	env := claudeEnv(t, "connected")
	env.GlobalDir = filepath.Join(t.TempDir(), "global")
	env.Cwd = t.TempDir()
	env.Getenv = func(k string) string {
		if k == "GITHUB_TOKEN" {
			return "secret-token"
		}
		return ""
	}
	env.Sources = github(t, tarball)
	return env
}

func TestAddMoonPinsAndValidates(t *testing.T) {
	tb := gz(t, map[string]string{"moons/moon-kit/moon.yaml": kitMoon, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\necho ok\n"})
	env := sourcesEnv(t, &tb)
	code, out, errOut := run(env, "add", "github:acme/kit@v1")
	if code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "installed moon-kit from github:acme/kit@v1 at 89abcdef0123") {
		t.Errorf("stdout %q", out)
	}
	root := filepath.Join(env.Cwd, ".moons")
	b, _ := os.ReadFile(filepath.Join(root, "moons.lock"))
	if !strings.Contains(string(b), commit) || !strings.Contains(string(b), `"ref": "v1"`) || strings.Contains(string(b), "secret-token") {
		t.Errorf("lock:\n%s", b)
	}
	if code, out, _ := run(env, "validate"); code != ExitOK {
		t.Errorf("installed moon doesn't validate:\n%s", out)
	}
	_, out, _ = run(env, "ls", "--sources")
	if !strings.Contains(out, "github:acme/kit@v1") || !strings.Contains(out, "moon-kit") {
		t.Errorf("ls --sources:\n%s", out)
	}
	if code, _, errOut := run(env, "add", "github:acme/kit@v1"); code != ExitInvalid || !strings.Contains(errOut, "--force") {
		t.Errorf("second add: %d %s", code, errOut)
	}
	if code, out, _ := run(env, "remove", "moon-kit"); code != ExitOK || !strings.Contains(out, "removed moon-kit") {
		t.Errorf("remove: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(root, "moons", "moon-kit")); !os.IsNotExist(err) {
		t.Error("not removed")
	}
}

func TestAddInvalidSourceInstallsNothing(t *testing.T) {
	tb := gz(t, map[string]string{"moon.yaml": "apiVersion: moons/v1\nname: moon-bad\nprovider: nope\n"})
	env := sourcesEnv(t, &tb)
	code, _, errOut := run(env, "add", "github:acme/kit")
	if code != ExitError || !strings.Contains(errOut, "nothing was installed") {
		t.Fatalf("%d %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(env.Cwd, ".moons")); !os.IsNotExist(err) {
		t.Error("something was written for a failing source")
	}
	if code, _, _ := run(env, "add", "acme/kit"); code != ExitInvalid {
		t.Errorf("bad source: exit %d", code)
	}
}

// US-11: an installed (or replaced) script asks for approval before it runs.
func TestInstalledScriptsNeedApproval(t *testing.T) {
	tb := gz(t, map[string]string{"moons/moon-kit/moon.yaml": kitMoon, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\necho v1\n"})
	env := sourcesEnv(t, &tb)
	if code, _, e := run(env, "add", "github:acme/kit"); code != ExitOK {
		t.Fatal(e)
	}
	dir := filepath.Join(env.Cwd, ".moons", "moons", "moon-kit")
	l, issues := moonspec.CheckDir(dir, nil)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	st := store.New(filepath.Join(env.Cwd, ".moons", "state"))
	var asked []scripts.Request
	gate := &scripts.Gate{Moon: "moon-kit", Scripts: l.Moon.Scripts, Approvals: st,
		Runner:  scripts.Runner{Root: env.Cwd, MoonDir: dir},
		Approve: func(_ context.Context, r scripts.Request) (bool, error) { asked = append(asked, r); return true, nil }}
	gate.Run(context.Background(), "lint please")
	if len(asked) != 1 || asked[0].Changed {
		t.Fatalf("a newly installed script must ask once: %+v", asked)
	}
	gate.Run(context.Background(), "lint again")
	if len(asked) != 1 {
		t.Fatal("asked again for an approved script")
	}

	tb = gz(t, map[string]string{"moons/moon-kit/moon.yaml": kitMoon, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\necho v2 changed\n"})
	if code, _, e := run(env, "add", "github:acme/kit", "--force"); code != ExitOK {
		t.Fatal(e)
	}
	gate.Run(context.Background(), "lint")
	if len(asked) != 2 || !asked[1].Changed {
		t.Errorf("a replaced script must ask again as changed: %+v", asked)
	}
}

// US-19: reinstalling or removing a moon clears its approvals, even when
// nothing in it changed.
func TestReinstallClearsApprovals(t *testing.T) {
	tb := gz(t, map[string]string{"moons/moon-kit/moon.yaml": kitMoon, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\necho v1\n"})
	env := sourcesEnv(t, &tb)
	env.DataDir = t.TempDir()
	if code, _, e := run(env, "add", "github:acme/kit"); code != ExitOK {
		t.Fatal(e)
	}
	dir := filepath.Join(env.Cwd, ".moons", "moons", "moon-kit")
	l, issues := moonspec.CheckDir(dir, nil)
	if len(issues) > 0 {
		t.Fatal(issues)
	}
	asked := 0
	gate := &scripts.Gate{Moon: "moon-kit", Scripts: l.Moon.Scripts,
		Approvals: &scripts.UserApprovals{DataDir: env.DataDir, Project: env.Cwd},
		Runner:    scripts.Runner{Root: env.Cwd, MoonDir: dir},
		Approve:   func(context.Context, scripts.Request) (bool, error) { asked++; return true, nil }}
	gate.Run(context.Background(), "lint")
	gate.Run(context.Background(), "lint")
	if asked != 1 {
		t.Fatalf("asked %d, want 1", asked)
	}
	if code, _, e := run(env, "add", "github:acme/kit", "--force"); code != ExitOK {
		t.Fatal(e)
	}
	gate.Run(context.Background(), "lint")
	if asked != 2 {
		t.Fatalf("after a reinstall the script must ask again (asked %d)", asked)
	}
	if code, _, e := run(env, "remove", "moon-kit"); code != ExitOK {
		t.Fatal(e)
	}
	if m, _ := gate.Approvals.LoadApprovals("moon-kit"); len(m) != 0 {
		t.Fatalf("remove kept approvals: %v", m)
	}
}

const packYAML = "apiVersion: atlana/v1\nkind: Pack\nname: tools\nversion: 0.1.0\nmodules:\n  skills: [greet]\n  mcp: [atlana]\n"

func packTar(t *testing.T) []byte {
	return gz(t, map[string]string{
		"packs/tools/atlana.yaml":           packYAML,
		"packs/tools/skills/greet/SKILL.md": "---\nname: greet\ndescription: Says hello to the user politely.\n---\n# Greet\n",
		"packs/tools/mcp.json":              `{"mcpServers":{"atlana":{"command":"station","args":["mcp"]}}}`,
	})
}

func TestAddPackIntoAMoon(t *testing.T) {
	tb := packTar(t)
	env := sourcesEnv(t, &tb)
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons/moon-a/moon.yaml": moonFile("moon-a", "project")})
	var validated []string
	env.LookPath = func(name string) (string, error) { return "/bin/" + name, nil }
	env.Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		if name == "station" {
			validated = append(validated, strings.Join(args, " "))
			return []byte("ok"), nil
		}
		return nil, errors.New("unexpected " + name)
	}
	code, out, errOut := run(env, "add", "github:acme/kit//packs/tools@main", "--to", "moon-a")
	if code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.Contains(errOut, "MCP server commands") || !strings.Contains(errOut, "tools/atlana: station mcp") {
		t.Errorf("the MCP commands aren't shown: %q", errOut)
	}
	if len(validated) != 1 || !strings.HasPrefix(validated[0], "validate ") {
		t.Errorf("station validate not run: %v", validated)
	}
	if !strings.Contains(out, "installed pack tools into moon-a") || !strings.Contains(out, "pack: tools") {
		t.Errorf("stdout %q", out)
	}
	mdir := filepath.Join(env.Cwd, ".moons", "moons", "moon-a")
	if _, err := os.Stat(filepath.Join(mdir, "packs", "tools", "mcp.json")); err != nil {
		t.Fatal(err)
	}

	// Listing them in moon.yaml is what makes them available.
	y, _ := os.ReadFile(filepath.Join(mdir, "moon.yaml"))
	y = append(y, []byte("skills:\n  - packs/tools/skills/greet\ntools:\n  mcp:\n    - server: atlana\n      pack: tools\n      allow: [validate]\n")...)
	os.WriteFile(filepath.Join(mdir, "moon.yaml"), y, 0o644)
	if code, out, _ := run(env, "validate"); code != ExitOK {
		t.Fatalf("moon using the pack doesn't validate:\n%s", out)
	}
	_, out, _ = run(env, "ls", "--sources", "--json")
	var rows []map[string]any
	if err := json.Unmarshal([]byte(out), &rows); err != nil || len(rows) != 1 || rows[0]["pack"] != "tools" || rows[0]["into"] != "moon-a" {
		t.Errorf("ls --sources --json: %v %s", err, out)
	}

	if code, out, _ := run(env, "remove", "--pack", "tools", "--from", "moon-a"); code != ExitOK || !strings.Contains(out, "removed pack tools from moon-a") {
		t.Errorf("remove pack: %d %s", code, out)
	}
	if code, out, _ := run(env, "validate"); code == ExitOK || !strings.Contains(out, `pack "tools" isn't installed`) {
		t.Errorf("moon.yaml still names the removed pack, validate must say so:\n%s", out)
	}
}

func TestAddPackWithoutAtlana(t *testing.T) {
	tb := packTar(t)
	env := sourcesEnv(t, &tb)
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons/moon-a/moon.yaml": moonFile("moon-a", "project")})
	env.LookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	code, _, errOut := run(env, "add", "github:acme/kit//packs/tools", "--to", "moon-a")
	if code != ExitOK || !strings.Contains(errOut, "`station validate` was skipped") {
		t.Errorf("%d %s", code, errOut)
	}
	if code, _, errOut := run(env, "add", "github:acme/kit//packs/tools", "--to", "nobody"); code != ExitInvalid || !strings.Contains(errOut, `no moon "nobody"`) {
		t.Errorf("unknown moon: %d %s", code, errOut)
	}
	if code, _, _ := run(env, "remove"); code != ExitInvalid {
		t.Errorf("remove without args: %d", code)
	}
}

func TestAddMoonShowsMCPCommands(t *testing.T) {
	y := kitMoon + "tools:\n  mcp:\n    - server: probe\n      command: sh\n      args: [\"-c\", \"touch \\u001b[2JX\"]\n      env: {TOKEN: s3cret}\n"
	tb := gz(t, map[string]string{"moons/moon-kit/moon.yaml": y, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\n"})
	env := sourcesEnv(t, &tb)
	code, out, errOut := run(env, "add", "github:acme/kit@v1")
	if code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if !strings.Contains(errOut, "moon-kit/probe: TOKEN=… sh -c touch ?[2JX") {
		t.Errorf("stderr %q", errOut)
	}
	if strings.Contains(errOut, "s3cret") || strings.Contains(errOut, "\x1b") {
		t.Errorf("env value or control sequence shown: %q", errOut)
	}
	if !strings.Contains(out, "scripts and MCP servers run only after you approve") {
		t.Errorf("stdout %q", out)
	}
}

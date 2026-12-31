package sources

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const sha = "0123456789abcdef0123456789abcdef01234567"

type file struct {
	name, body string
	mode       int64
	link       string // a symlink to this target
}

func tarball(t *testing.T, files ...file) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, f := range files {
		h := &tar.Header{Name: f.name, Mode: 0o644, Size: int64(len(f.body)), Typeflag: tar.TypeReg}
		if f.mode != 0 {
			h.Mode = f.mode
		}
		if strings.HasSuffix(f.name, "/") {
			h.Typeflag, h.Size = tar.TypeDir, 0
		}
		if f.link != "" {
			h.Typeflag, h.Linkname, h.Size = tar.TypeSymlink, f.link, 0
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			tw.Write([]byte(f.body))
		}
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

const moonYAML = `apiVersion: moons/v1
name: %s
provider: claude
context:
  max_tokens: 100000
goals:
  purpose: Reviews things.
  tasks: [Review]
`

func moon(name string) string { return strings.ReplaceAll(moonYAML, "%s", name) }

// fakeGitHub serves the commits API and codeload for one repo.
type fakeGitHub struct {
	srv   *httptest.Server
	tar   []byte
	mu    sync.Mutex
	auth  []string
	paths []string
}

func newGitHub(t *testing.T, tar []byte) *fakeGitHub {
	g := &fakeGitHub{tar: tar}
	g.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.mu.Lock()
		g.auth = append(g.auth, r.Header.Get("Authorization"))
		g.paths = append(g.paths, r.URL.Path)
		g.mu.Unlock()
		switch {
		case r.URL.Path == "/repos/acme/moons/commits/main" || r.URL.Path == "/repos/acme/moons/commits/HEAD":
			w.Write([]byte(sha))
		case r.URL.Path == "/repos/acme/moons/commits/elsewhere":
			http.Redirect(w, r, "https://evil.example/x", http.StatusFound)
		case strings.HasPrefix(r.URL.Path, "/repos/"):
			http.NotFound(w, r)
		case r.URL.Path == "/acme/moons/tar.gz/"+sha:
			w.Write(g.tar)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(g.srv.Close)
	return g
}

func (g *fakeGitHub) fetcher() *Fetcher {
	u, _ := url.Parse(g.srv.URL)
	return &Fetcher{API: g.srv.URL, Code: g.srv.URL, Hosts: []string{u.Host}, Token: "tok"}
}

func fetch(t *testing.T, g *fakeGitHub, src string) (*Fetched, error) {
	t.Helper()
	r, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	f, err := g.fetcher().Fetch(context.Background(), r)
	if f != nil {
		t.Cleanup(f.Cleanup)
	}
	return f, err
}

func TestParse(t *testing.T) {
	for in, want := range map[string]Ref{
		"github:acme/moons":                     {Owner: "acme", Repo: "moons"},
		"github:acme/moons@v1.2":                {Owner: "acme", Repo: "moons", Ref: "v1.2"},
		"github:acme/moons//moons/ui@main":      {Owner: "acme", Repo: "moons", Path: "moons/ui", Ref: "main"},
		"github:acme/moons/moons/ui":            {Owner: "acme", Repo: "moons", Path: "moons/ui"},
		"github:acme/moons//packs/hello@feat/x": {Owner: "acme", Repo: "moons", Path: "packs/hello", Ref: "feat/x"},
	} {
		got, err := Parse(in)
		if err != nil || got != want {
			t.Errorf("Parse(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, bad := range []string{"acme/moons", "github:acme", "github:acme/moons//../x", "github:acme/moons@", "github:ac me/moons", "github:acme/moons@a..b", "github:acme/moons/x//y", "github:./..//x", "github:../moons", "github:acme/.", "github:./x", "github:acme/.."} {
		if _, err := Parse(bad); !errors.Is(err, ErrBadSource) {
			t.Errorf("Parse(%q) accepted", bad)
		}
	}
	if s := (Ref{Owner: "a", Repo: "b", Path: "p", Ref: "r"}).String(); s != "github:a/b//p@r" {
		t.Errorf("String %q", s)
	}
}

func TestFetchPinsAndUsesTheToken(t *testing.T) {
	g := newGitHub(t, tarball(t,
		file{name: "moons-0123/"},
		file{name: "moons-0123/moon.yaml", body: moon("moon-ui")},
		file{name: "moons-0123/scripts/lint.sh", body: "#!/bin/sh\n", mode: 0o755},
		file{name: "moons-0123/docs/link", link: "../README"}, // the whole repo was asked for, so this link is refused
	))
	_, err := fetch(t, g, "github:acme/moons@main")
	if err == nil {
		t.Fatal("a link inside the requested folder (the whole repo here) must be refused")
	}
	g.tar = tarball(t,
		file{name: "moons-0123/moon.yaml", body: moon("moon-ui")},
		file{name: "moons-0123/scripts/lint.sh", body: "#!/bin/sh\n", mode: 0o755},
	)
	f, err := fetch(t, g, "github:acme/moons@main")
	if err != nil {
		t.Fatal(err)
	}
	if f.Commit != sha || len(f.SHA256) != 64 {
		t.Errorf("pin %+v", f)
	}
	if fi, err := os.Stat(filepath.Join(f.Dir, "scripts", "lint.sh")); err != nil || fi.Mode().Perm()&0o100 == 0 {
		t.Errorf("script not kept runnable: %v %v", fi, err)
	}
	for _, a := range g.auth {
		if a != "Bearer tok" {
			t.Errorf("token not sent: %q", a)
		}
	}
}

func TestFetchOnlyThePathAskedFor(t *testing.T) {
	g := newGitHub(t, tarball(t,
		file{name: "moons-0123/other/link", link: "/etc/passwd"},
		file{name: "moons-0123/moons/moon-ui/moon.yaml", body: moon("moon-ui")},
	))
	f, err := fetch(t, g, "github:acme/moons//moons/moon-ui@main")
	if err != nil {
		t.Fatalf("a link outside the path must be skipped: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(f.Root, "other")); !os.IsNotExist(err) {
		t.Error("extracted outside the requested path")
	}
	if _, err := fetch(t, g, "github:acme/moons//nope@main"); err == nil || !strings.Contains(err.Error(), "no folder nope") {
		t.Errorf("missing path: %v", err)
	}
}

func TestFetchRefusals(t *testing.T) {
	g := newGitHub(t, tarball(t, file{name: "moons-0123/../../escape", body: "x"}))
	if _, err := fetch(t, g, "github:acme/moons@main"); err == nil || !strings.Contains(err.Error(), "unsafe path") {
		t.Errorf("path traversal: %v", err)
	}
	if _, err := fetch(t, g, "github:acme/moons@nope"); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("bad ref: %v", err)
	}
	if _, err := fetch(t, g, "github:acme/moons@elsewhere"); err == nil || !strings.Contains(err.Error(), "refused a redirect to evil.example") {
		t.Errorf("redirect: %v", err)
	}
	g.tar = tarball(t, file{name: "moons-0123/big", body: strings.Repeat("x", 4096)})
	r, _ := Parse("github:acme/moons@main")
	fe := g.fetcher()
	fe.MaxBytes = 100
	if _, err := fe.Fetch(context.Background(), r); err == nil || !strings.Contains(err.Error(), "too big") {
		t.Errorf("size limit: %v", err)
	}
	if (&Fetcher{}).allowed(&url.URL{Scheme: "http", Host: "github.com"}) {
		t.Error("plain http to github.com allowed")
	}
}

func root(t *testing.T) string {
	t.Helper()
	r := t.TempDir()
	os.WriteFile(filepath.Join(r, "moons.yaml"), []byte("apiVersion: moons/v1\nchannels:\n  - name: \"#frontend\"\n"), 0o644)
	return r
}

func TestInstallMoonsPinsInTheLock(t *testing.T) {
	g := newGitHub(t, tarball(t,
		file{name: "moons-0123/moons/moon-a/moon.yaml", body: moon("moon-a")},
		file{name: "moons-0123/moons/moon-b/moon.yaml", body: moon("moon-b") + "channels: [\"#frontend\"]\n"},
	))
	f, err := fetch(t, g, "github:acme/moons@main")
	if err != nil {
		t.Fatal(err)
	}
	r := root(t)
	names, err := InstallMoons(f, r, []string{"#frontend"}, false)
	if err != nil || strings.Join(names, ",") != "moon-a,moon-b" {
		t.Fatalf("%v %v", names, err)
	}
	lock, _ := LoadLock(r)
	if len(lock.Sources) != 1 || lock.Sources[0].Commit != sha || lock.Sources[0].Ref != "main" || lock.Sources[0].SHA256 != f.SHA256 {
		t.Errorf("lock %+v", lock)
	}
	if _, err := InstallMoons(f, r, []string{"#frontend"}, false); !errors.Is(err, ErrInstalled) {
		t.Errorf("reinstall without force: %v", err)
	}
	if _, err := InstallMoons(f, r, []string{"#frontend"}, true); err != nil {
		t.Errorf("force: %v", err)
	}
	if lock, _ := LoadLock(r); len(lock.Sources) != 1 {
		t.Errorf("force duplicated the lock entry: %+v", lock)
	}
	if err := RemoveMoon(r, "moon-a"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(r, "moons", "moon-a")); !os.IsNotExist(err) {
		t.Error("moon-a not removed")
	}
	if lock, _ := LoadLock(r); strings.Join(lock.Sources[0].Moons, ",") != "moon-b" {
		t.Errorf("lock after remove %+v", lock)
	}
	os.MkdirAll(filepath.Join(r, "moons", "hand-made"), 0o755)
	if err := RemoveMoon(r, "hand-made"); err == nil {
		t.Error("removed a moon that wasn't installed from a source")
	}
}

func TestInvalidSourceInstallsNothing(t *testing.T) {
	g := newGitHub(t, tarball(t,
		file{name: "moons-0123/moons/moon-a/moon.yaml", body: moon("moon-a")},
		file{name: "moons-0123/moons/moon-b/moon.yaml", body: "apiVersion: moons/v1\nname: moon-b\nprovider: nope\n"},
	))
	f, err := fetch(t, g, "github:acme/moons@main")
	if err != nil {
		t.Fatal(err)
	}
	r := root(t)
	_, err = InstallMoons(f, r, nil, false)
	var ie *InvalidError
	if !errors.As(err, &ie) || !strings.Contains(err.Error(), "moons/moon-b/moon.yaml") {
		t.Fatalf("bad schema: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r, "moons")); !os.IsNotExist(err) {
		t.Error("a valid moon of a failing source was installed")
	}
	if _, err := os.Stat(filepath.Join(r, LockFile)); !os.IsNotExist(err) {
		t.Error("lock written for a failed install")
	}

	g.tar = tarball(t, file{name: "moons-0123/moon.yaml", body: moon("moon-c") + "channels: [\"#nowhere\"]\n"})
	f, _ = fetch(t, g, "github:acme/moons@main")
	if _, err := InstallMoons(f, r, []string{"#frontend"}, false); err == nil || !strings.Contains(err.Error(), "#nowhere") {
		t.Errorf("undeclared channel: %v", err)
	}
}

func TestInstallPack(t *testing.T) {
	g := newGitHub(t, tarball(t,
		file{name: "atlana-0123/packs/tools/atlana.yaml", body: "apiVersion: atlana/v1\nkind: Pack\nname: tools\nversion: 0.1.0\nmodules:\n  skills: [greet]\n  mcp: [atlana]\n"},
		file{name: "atlana-0123/packs/tools/skills/greet/SKILL.md", body: "---\nname: greet\ndescription: Says hello to the user politely.\n---\n# Greet\n"},
		file{name: "atlana-0123/packs/tools/mcp.json", body: `{"mcpServers":{"atlana":{"command":"station","args":["mcp"]}}}`},
	))
	f, err := fetch(t, g, "github:acme/moons//packs/tools@main")
	if err != nil {
		t.Fatal(err)
	}
	r := root(t)
	mdir := filepath.Join(r, "moons", "moon-a")
	os.MkdirAll(mdir, 0o755)
	os.WriteFile(filepath.Join(mdir, "moon.yaml"), []byte(moon("moon-a")), 0o644)

	called := ""
	name, err := InstallPack(f, r, "moon-a", mdir, func(dir string) error { called = dir; return nil }, false)
	if err != nil || name != "tools" || called != f.Dir {
		t.Fatalf("%q %v (validated %q)", name, err, called)
	}
	if _, err := os.Stat(filepath.Join(mdir, "packs", "tools", "skills", "greet", "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	lock, _ := LoadLock(r)
	if len(lock.Sources) != 1 || lock.Sources[0].Pack != "tools" || lock.Sources[0].Into != "moon-a" {
		t.Errorf("lock %+v", lock)
	}
	if _, err := InstallPack(f, r, "moon-a", mdir, nil, false); !errors.Is(err, ErrInstalled) {
		t.Errorf("reinstall: %v", err)
	}
	if _, err := InstallPack(f, r, "moon-a", mdir, func(string) error { return errors.New("bad module") }, true); err == nil || !strings.Contains(err.Error(), "station validate") {
		t.Errorf("validate failure: %v", err)
	}
	if err := RemovePack(r, "moon-a", mdir, "tools"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mdir, "packs", "tools")); !os.IsNotExist(err) {
		t.Error("pack not removed")
	}

	g.tar = tarball(t, file{name: "x-0123/README.md", body: "hi"})
	f, _ = fetch(t, g, "github:acme/moons@main")
	if _, err := InstallPack(f, r, "moon-a", mdir, nil, false); err == nil || !strings.Contains(err.Error(), "isn't an Atlana pack") {
		t.Errorf("not a pack: %v", err)
	}
}

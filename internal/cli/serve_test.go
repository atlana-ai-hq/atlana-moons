package cli

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
)

// syncBuf is a bytes.Buffer safe for the server goroutine and the test.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// serveEnv is a project with one moon and one channel; sockets go under a
// short /tmp folder (Unix socket paths are limited to ~104 bytes on macOS).
func serveEnv(t *testing.T) Env {
	env := claudeEnv(t, "connected")
	env.Cwd = t.TempDir()
	env.DataDir = t.TempDir()
	env.LogDir = t.TempDir()
	run, err := os.MkdirTemp("", "mr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(run) })
	env.Getenv = func(k string) string {
		if k == "XDG_RUNTIME_DIR" {
			return run
		}
		return ""
	}
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons.yaml":             "apiVersion: moons/v1\nchannels:\n  - name: \"#dev\"\n",
		"moons/moon-a/moon.yaml": moonFile("moon-a", "sonnet") + "channels: [\"#dev\"]\n",
	})
	return env
}

type served struct {
	app    *App
	out    *syncBuf
	errOut *syncBuf
	code   chan int
	stop   context.CancelFunc
}

func startServe(t *testing.T, env Env) *served {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	s := &served{out: &syncBuf{}, errOut: &syncBuf{}, code: make(chan int, 1), stop: cancel}
	s.app = &App{Stdout: s.out, Stderr: s.errOut, Env: env, ServeContext: ctx}
	go func() { s.code <- s.app.Run([]string{"serve"}) }()
	path := s.app.socketPath()
	for i := 0; i < 300; i++ {
		if c, err := net.Dial("unix", path); err == nil {
			c.Close()
			return s
		}
		select {
		case code := <-s.code:
			t.Fatalf("serve exited %d: %s", code, s.errOut.String())
		default:
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no socket: %s", s.errOut.String())
	return nil
}

func (s *served) shutdown(t *testing.T) {
	t.Helper()
	s.stop()
	select {
	case code := <-s.code:
		if code != ExitOK {
			t.Fatalf("serve exit %d: %s", code, s.errOut.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve didn't stop")
	}
}

func dialServe(t *testing.T, s *served) *session.Remote {
	t.Helper()
	c, err := net.Dial("unix", s.app.socketPath())
	if err != nil {
		t.Fatal(err)
	}
	r, err := session.Dial(c, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestServe(t *testing.T) {
	env := serveEnv(t)
	s := startServe(t, env)
	path := s.app.socketPath()
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("socket mode %v %v", fi.Mode(), err)
	}
	if di, _ := os.Stat(filepath.Dir(path)); di.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", di.Mode())
	}
	// The socket accepts connections a moment before serve prints its message.
	for i := 0; i < 300 && !strings.Contains(s.out.String(), "serving 1 moons"); i++ {
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(s.out.String(), "serving 1 moons") {
		t.Errorf("stdout %q", s.out.String())
	}
	// A second server on the same project is refused.
	if code, _, errOut := run(env, "serve"); code != ExitError || !strings.Contains(errOut, "already runs") {
		t.Errorf("second serve: %d %q", code, errOut)
	}
	r := dialServe(t, s)
	if ms := r.Moons(); len(ms) != 1 || ms[0].Name() != "moon-a" {
		t.Fatalf("moons %v", ms)
	}
	if err := r.Channels().Post("#dev", bus.ChannelMsg{From: bus.User, Kind: bus.KindMessage, Text: "remember this"}); err != nil {
		t.Fatal(err)
	}
	r.Close()
	s.shutdown(t)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Error("socket left behind")
	}
	if !strings.Contains(s.out.String(), "server stopped") {
		t.Errorf("stdout %q", s.out.String())
	}
	// Restart: the channel history is back.
	s = startServe(t, env)
	r = dialServe(t, s)
	h, err := r.Channels().History("#dev")
	if err != nil || len(h) == 0 || h[len(h)-1].Text != "remember this" {
		t.Errorf("history after restart: %v %v", h, err)
	}
	r.Close()
	s.shutdown(t)
}

func TestServeStaleSocket(t *testing.T) {
	env := serveEnv(t)
	a := &App{Env: env}
	path := a.socketPath()
	os.MkdirAll(filepath.Dir(path), 0o700)
	// A regular file in the way is not ours to remove.
	os.WriteFile(path, nil, 0o600)
	if code, _, errOut := run(env, "serve"); code != ExitError || !strings.Contains(errOut, "not a socket") {
		t.Errorf("file in the way: %d %q", code, errOut)
	}
	os.Remove(path)
	// A socket left by a server that died is removed.
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	s := startServe(t, env)
	s.shutdown(t)
	if code, _, _ := run(env, "serve", "--root", "/does/not/exist"); code != ExitInvalid {
		t.Errorf("bad root: %d", code)
	}
}

func TestServeRefusesUnsafeSocketFolder(t *testing.T) {
	env := serveEnv(t)
	run0 := env.Getenv("XDG_RUNTIME_DIR")
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(run0, "atlana-moons")); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := run(env, "serve"); code != ExitError || !strings.Contains(errOut, "not a real folder") {
		t.Errorf("symlinked folder: %d %q", code, errOut)
	}
	if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
		t.Errorf("wrote through the symlink: %v", entries)
	}
}

func TestPrepareSocketDirForeignOwner(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root owns everything")
	}
	if err := prepareSocketDir("/"); err == nil || !strings.Contains(err.Error(), "another user") {
		t.Errorf("foreign-owned folder: %v", err)
	}
}

func TestPrepareSocketDirFixesMode(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "run")
	os.Mkdir(dir, 0o755)
	if err := prepareSocketDir(dir); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("mode %v", fi.Mode())
	}
}

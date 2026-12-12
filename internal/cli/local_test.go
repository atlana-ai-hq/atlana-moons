package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func ollama(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			fmt.Fprint(w, `{"data":[{"id":"llama3.2:3b"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func localMoon(name, endpoint string) string {
	return "apiVersion: moons/v1\nname: " + name + "\nprovider: local\nendpoint: " + endpoint +
		"\ncontext:\n  max_tokens: 60000\ngoals:\n  purpose: p\n  tasks: [t]\n"
}

func TestLoginShowsLocalEndpoints(t *testing.T) {
	srv := ollama(t)
	env := claudeEnv(t, "connected")
	env.Cwd = t.TempDir()
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/moon-l/moon.yaml":    localMoon("moon-l", srv.URL),
		"moons/moon-down/moon.yaml": localMoon("moon-down", "http://127.0.0.1:1"),
	})
	code, out, _ := run(env, "login", "local")
	if code != ExitOK || !strings.Contains(out, "local-api "+srv.URL+" 1 model(s): llama3.2:3b") || !strings.Contains(out, "unreachable") {
		t.Errorf("exit %d\n%s", code, out)
	}
	if _, out, _ := run(env, "login"); !strings.Contains(out, "claude") || !strings.Contains(out, "llama3.2:3b") {
		t.Errorf("full login misses local:\n%s", out)
	}
	empty := claudeEnv(t, "connected")
	empty.Cwd = t.TempDir()
	if code, _, errOut := run(empty, "login", "local"); code != ExitNotConnected || !strings.Contains(errOut, "no moon uses `provider: local`") {
		t.Errorf("no local moons: %d %s", code, errOut)
	}
}

func TestNewLocalMoon(t *testing.T) {
	srv := ollama(t)
	env := claudeEnv(t, "connected")
	env.GlobalDir = filepath.Join(t.TempDir(), "global")
	env.Cwd = t.TempDir()
	keys := []string{"moon-l", "enter"}
	for i := 0; i < 12; i++ {
		keys = append(keys, "down") // local is last
	}
	keys = append(keys, "enter")
	for i := 0; i < 40; i++ {
		keys = append(keys, "backspace")
	}
	keys = append(keys, srv.URL, "enter", "llama3.2:3b", "enter", "enter", "Runs locally.", "enter", "enter", "Chat", "enter", "enter", "enter")
	code, out, errOut := newRun(env, answer(keys...), "new")
	if code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	b, err := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons", "moon-l", "moon.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	y := string(b)
	if !strings.Contains(y, "provider: local") || !strings.Contains(y, "endpoint: "+srv.URL) || strings.Contains(y, "auth:") || !strings.Contains(y, "model: llama3.2:3b") {
		t.Errorf("moon.yaml:\n%s", y)
	}
	if code, out, _ := run(env, "validate"); code != ExitOK {
		t.Errorf("validate:\n%s", out)
	}
}

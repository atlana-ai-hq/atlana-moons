package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// goldenArgs is the shared case with atlana (US-20 / atlana US-2): the same
// flags must give the same bytes as testdata/new-moon/hello.yaml there.
var goldenArgs = []string{"hello", "--provider", "claude", "--purpose", "A first moon to try.",
	"--task", "Say hello", "--task", "Explain what a moon can do", "--budget", "100000"}

func flagsEnv(t *testing.T) Env {
	env := claudeEnv(t, "connected")
	env.GlobalDir = filepath.Join(t.TempDir(), "global")
	env.Cwd = t.TempDir()
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\nchannels:\n  - name: \"#frontend\"\n"})
	return env
}

func noTUI(t *testing.T) func(tea.Model) error {
	return func(tea.Model) error { t.Fatal("the TUI must not open"); return nil }
}

func TestNewFromFlagsGolden(t *testing.T) {
	env := flagsEnv(t)
	code, out, errOut := newRun(env, noTUI(t), append([]string{"new"}, goldenArgs...)...)
	if code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	got, err := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons", "hello", "moon.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	want, _ := os.ReadFile(filepath.Join("testdata", "new-moon", "hello.yaml"))
	if string(got) != string(want) {
		t.Fatalf("moon.yaml differs from the golden file:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(out, "wrote") {
		t.Fatalf("out: %s", out)
	}
	if code, out, _ := newRun(env, noTUI(t), "validate"); code != ExitOK {
		t.Fatalf("validate exit %d: %s", code, out)
	}
}

func TestNewFromFlagsErrorsWriteNothing(t *testing.T) {
	base := []string{"--provider", "claude", "--purpose", "p", "--task", "t"}
	cases := map[string][]string{
		"bad name":           append([]string{"Hello!"}, base...),
		"no provider":        {"m1", "--purpose", "p", "--task", "t"},
		"no purpose":         {"m1", "--provider", "claude", "--task", "t"},
		"no task":            {"m1", "--provider", "claude", "--purpose", "p"},
		"endpoint not local": append([]string{"m1", "--endpoint", "http://localhost:1"}, base...),
		"local no endpoint":  {"m1", "--provider", "local", "--purpose", "p", "--task", "t"},
		"bad auth":           append([]string{"m1", "--auth", "token"}, base...),
		"unknown provider":   {"m1", "--provider", "nope", "--purpose", "p", "--task", "t"},
		"unknown channel":    append([]string{"m1", "--channel", "#nope"}, base...),
		"negative budget":    append([]string{"m1", "--budget", "-1"}, base...),
		"bad fallback":       append([]string{"m1", "--fallback", "mistral/big"}, base...),
		"local fallback":     append([]string{"m1", "--fallback", "local/qwen"}, base...),
		"flags without name": base,
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			env := flagsEnv(t)
			code, _, errOut := newRun(env, noTUI(t), append([]string{"new"}, args...)...)
			if code == ExitOK {
				t.Fatalf("exit 0; stderr %s", errOut)
			}
			if _, err := os.Stat(filepath.Join(env.Cwd, ".moons", "moons")); err == nil {
				entries, _ := os.ReadDir(filepath.Join(env.Cwd, ".moons", "moons"))
				if len(entries) > 0 {
					t.Fatalf("wrote %v", entries)
				}
			}
		})
	}
}

func TestNewFromFlagsForceGlobalJSONLocal(t *testing.T) {
	env := flagsEnv(t)
	args := []string{"new", "m1", "--provider", "claude", "--purpose", "p", "--task", "t", "--channel", "#frontend"}
	if code, _, e := newRun(env, noTUI(t), args...); code != ExitOK {
		t.Fatal(e)
	}
	if code, _, e := newRun(env, noTUI(t), args...); code == ExitOK || !strings.Contains(e, "--force") {
		t.Fatalf("second write: %d %s", code, e)
	}
	if code, _, e := newRun(env, noTUI(t), append(args, "--force")...); code != ExitOK {
		t.Fatal(e)
	}
	code, out, e := newRun(env, noTUI(t), "new", "m2", "--global", "--json", "--provider", "local",
		"--endpoint", "http://localhost:11434", "--model", "llama3", "--purpose", "p", "--task", "t")
	if code != ExitOK {
		t.Fatal(e)
	}
	var res struct {
		Path      string `json:"path"`
		Connected bool   `json:"provider_connected"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil || !res.Connected || !strings.HasPrefix(res.Path, env.GlobalDir) {
		t.Fatalf("json %q: %v", out, err)
	}
	b, _ := os.ReadFile(res.Path)
	if !strings.Contains(string(b), "endpoint: http://localhost:11434") || strings.Contains(string(b), "auth:") {
		t.Fatalf("local moon:\n%s", b)
	}
}

func TestNewFromFlagsDisconnectedHint(t *testing.T) {
	env := flagsEnv(t)
	code, out, e := newRun(env, noTUI(t), "new", "g1", "--provider", "grok", "--purpose", "p", "--task", "t")
	if code != ExitOK {
		t.Fatal(e)
	}
	if !strings.Contains(out, "moons login grok") {
		t.Fatalf("no login hint: %s", out)
	}
}

func TestNewFromFlagsFallback(t *testing.T) {
	env := flagsEnv(t)
	args := []string{"new", "fb", "--provider", "opencode", "--purpose", "p", "--task", "t",
		"--fallback", "opencode/ollama/qwen3:8b", "--fallback", "claude"}
	if code, out, errOut := newRun(env, noTUI(t), args...); code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	got, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons", "fb", "moon.yaml"))
	want := "fallback:\n  - provider: opencode\n    model: ollama/qwen3:8b\n  - provider: claude\n"
	if !strings.Contains(string(got), want) {
		t.Fatalf("moon.yaml:\n%s", got)
	}
	if code, out, _ := newRun(env, noTUI(t), "validate"); code != ExitOK {
		t.Fatalf("validate exit %d: %s", code, out)
	}
}

func TestNewFromFlagsOpenRouter(t *testing.T) {
	env := flagsEnv(t)
	if code, out, errOut := newRun(env, noTUI(t), "new", "or", "--provider", "openrouter", "--model", "meta-llama/llama-3.3-70b-instruct:free", "--purpose", "p", "--task", "t"); code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	got, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons", "or", "moon.yaml"))
	if !strings.Contains(string(got), "provider: openrouter\nauth: api_key\n") {
		t.Fatalf("moon.yaml:\n%s", got)
	}
	if code, out, _ := newRun(env, noTUI(t), "validate"); code != ExitOK {
		t.Fatalf("validate exit %d: %s", code, out)
	}
}

// US-31: --role sets the role; a bad one writes nothing.
func TestNewFromFlagsRole(t *testing.T) {
	env := flagsEnv(t)
	code, out, e := newRun(env, noTUI(t), "new", "w1", "--json", "--provider", "claude", "--purpose", "p", "--task", "t", "--role", "watcher")
	if code != ExitOK || !strings.Contains(out, `"role":"watcher"`) {
		t.Fatalf("%d %s %s", code, out, e)
	}
	var res struct{ Path string }
	_ = json.Unmarshal([]byte(out), &res)
	if b, _ := os.ReadFile(res.Path); !strings.Contains(string(b), "role: watcher") {
		t.Fatalf("file:\n%s", b)
	}
	if code, o, e := run(env, "validate"); code != ExitOK {
		t.Fatalf("validate: %s%s", o, e)
	}
	code, _, e = newRun(env, noTUI(t), "new", "w2", "--provider", "claude", "--purpose", "p", "--task", "t", "--role", "boss")
	if code != ExitInvalid || !strings.Contains(e, "invalid_role") {
		t.Fatalf("bad role: %d %s", code, e)
	}
	if _, err := os.Stat(filepath.Join(env.Cwd, ".moons", "moons", "w2")); err == nil {
		t.Fatal("a bad role wrote a moon")
	}
	code, out, _ = newRun(env, noTUI(t), "new", "w3", "--provider", "claude", "--purpose", "p", "--task", "t")
	if b, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons", "w3", "moon.yaml")); code != ExitOK || strings.Contains(string(b), "role:") {
		t.Fatalf("no --role wrote a role: %s\n%s", out, b)
	}
}

// The second shared case with atlana: --role gives the same bytes as
// testdata/new-moon/hello-worker.yaml there.
func TestNewFromFlagsRoleGolden(t *testing.T) {
	env := flagsEnv(t)
	args := append([]string{"new"}, goldenArgs...)
	args[1] = "hello-worker"
	if code, _, e := newRun(env, noTUI(t), append(args, "--role", "worker")...); code != ExitOK {
		t.Fatal(e)
	}
	got, _ := os.ReadFile(filepath.Join(env.Cwd, ".moons", "moons", "hello-worker", "moon.yaml"))
	want, _ := os.ReadFile(filepath.Join("testdata", "new-moon", "hello-worker.yaml"))
	if string(got) != string(want) {
		t.Fatalf("moon.yaml differs from the golden file:\n%s\nwant:\n%s", got, want)
	}
}

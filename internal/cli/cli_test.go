package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

var update = flag.Bool("update", false, "rewrite golden files")

// claudeEnv fakes a system where `claude` is missing, logged out or logged in.
func claudeEnv(t *testing.T, state string) Env {
	t.Helper()
	return Env{
		ConfigDir: t.TempDir(),
		LookPath: func(name string) (string, error) {
			if state == "missing" || name != "claude" {
				return "", exec.ErrNotFound
			}
			return "/fake/bin/" + name, nil
		},
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			if args[0] == "--version" {
				return []byte("2.1.334 (Claude Code)\n"), nil
			}
			if state == "logged-out" {
				return []byte(`{"loggedIn":false}`), errors.New("exit status 1")
			}
			return []byte(`{"loggedIn":true,"authMethod":"claude.ai","subscriptionType":"pro","email":"someone@example.com"}`), nil
		},
	}
}

func run(env Env, args ...string) (code int, stdout, stderr string) {
	var o, e bytes.Buffer
	a := &App{Stdout: &o, Stderr: &e, Env: env}
	code = a.Run(args)
	return code, o.String(), e.String()
}

func golden(t *testing.T, name, got string) {
	t.Helper()
	p := filepath.Join("testdata", name+".golden")
	if *update {
		if err := os.MkdirAll("testdata", 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(p)
	if err != nil {
		t.Fatalf("%v (run with -update)", err)
	}
	if got != string(want) {
		t.Errorf("%s mismatch\n--- got\n%s--- want\n%s", name, got, want)
	}
}

func TestVersion(t *testing.T) {
	code, out, _ := run(claudeEnv(t, "connected"), "--version")
	if code != ExitOK || out != "moons dev\n" {
		t.Errorf("code %d out %q", code, out)
	}
}

func TestUnknownCommand(t *testing.T) {
	code, _, errOut := run(claudeEnv(t, "connected"), "frobnicate")
	if code != ExitError || !strings.Contains(errOut, `unknown command "frobnicate"`) {
		t.Errorf("code %d stderr %q", code, errOut)
	}
}

func TestLangFlag(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	code, _, errOut := run(claudeEnv(t, "connected"), "--lang", "pt-BR", "frobnicate")
	if code != ExitError || !strings.Contains(errOut, `comando desconhecido "frobnicate"`) {
		t.Errorf("code %d stderr %q", code, errOut)
	}
	if code, _, _ := run(claudeEnv(t, "connected"), "--lang", "xx"); code != ExitError {
		t.Errorf("unknown language must exit 1, got %d", code)
	}
}

func TestLogin(t *testing.T) {
	for _, state := range []string{"connected", "missing", "logged-out"} {
		t.Run(state, func(t *testing.T) {
			env := claudeEnv(t, state)
			code, out, _ := run(env, "login")
			want := ExitOK
			if state != "connected" {
				want = ExitNotConnected
			}
			if code != want {
				t.Errorf("exit %d, want %d", code, want)
			}
			golden(t, "login-"+state, out)
			_, js, _ := run(env, "login", "--json")
			golden(t, "login-"+state+".json", js)
			if strings.Contains(out+js, "@") {
				t.Error("login output leaks account details")
			}
			// Checking never stores anything.
			if _, err := os.Stat(filepath.Join(env.ConfigDir, "atlana-moons")); !os.IsNotExist(err) {
				t.Errorf("login wrote to the config dir: %v", err)
			}
		})
	}
}

func TestLogoutThenLogin(t *testing.T) {
	env := claudeEnv(t, "connected")
	if code, out, _ := run(env, "logout", "claude"); code != ExitOK || !strings.Contains(out, "disconnected") {
		t.Fatalf("logout: %d %q", code, out)
	}
	code, out, _ := run(env, "login")
	if code != ExitNotConnected || !strings.Contains(out, "disconnected") {
		t.Fatalf("after logout: %d %q", code, out)
	}
	golden(t, "login-after-logout", out)
	if code, out, _ := run(env, "login", "claude"); code != ExitOK || !strings.Contains(out, "connected") || strings.Contains(out, "disconnected") {
		t.Fatalf("login claude must re-enable: %d %q", code, out)
	}
}

func TestLoginLogoutErrors(t *testing.T) {
	env := claudeEnv(t, "connected")
	if code, _, _ := run(env, "login", "nope"); code != ExitInvalid {
		t.Errorf("unknown provider: exit %d", code)
	}
	if code, _, _ := run(env, "logout"); code != ExitInvalid {
		t.Errorf("logout without provider: exit %d", code)
	}
	if code, _, _ := run(env, "logout", "nope"); code != ExitInvalid {
		t.Errorf("logout unknown provider: exit %d", code)
	}
}

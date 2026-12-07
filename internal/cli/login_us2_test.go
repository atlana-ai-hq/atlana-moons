package cli

import (
	"context"

	"errors"
	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"strings"
	"testing"
)

// allCLIsEnv fakes a system with claude, grok, opencode and codex installed; opencode
// is logged in when opencodeLoggedIn is true.
func allCLIsEnv(t *testing.T, opencodeLoggedIn bool) Env {
	t.Helper()
	return Env{
		ConfigDir: t.TempDir(),
		Keys:      &auth.Keys{Backend: &fakeKeyring{m: map[string]string{"atlana-moons/xai": goodKey}}},
		LookPath:  func(name string) (string, error) { return "/fake/bin/" + name, nil },
		Run: func(_ context.Context, name string, args ...string) ([]byte, error) {
			switch name + " " + strings.Join(args, " ") {
			case "/fake/bin/claude --version":
				return []byte("2.1.334 (Claude Code)\n"), nil
			case "/fake/bin/claude auth status":
				return []byte(`{"loggedIn":true,"subscriptionType":"pro"}`), nil
			case "/fake/bin/grok --version":
				return []byte("grok 1.0.97 (945b2101f8a1) [stable]\n"), nil
			case "/fake/bin/codex --version":
				return []byte("codex-cli 0.174.0\n"), nil
			case "/fake/bin/codex login status":
				return []byte("Logged in using ChatGPT\n"), nil
			case "/fake/bin/opencode --version":
				return []byte("1.18.31\n"), nil
			case "/fake/bin/opencode providers list":
				if !opencodeLoggedIn {
					return []byte("┌  Credentials ~/.local/share/opencode/auth.json\n│\n└  0 credentials\n"), nil
				}
				return []byte("┌  Credentials ~/.local/share/opencode/auth.json\n│\n●  Anthropic oauth\n│\n└  1 credentials\n"), nil
			}
			return nil, errors.New("unexpected call " + name)
		},
	}
}

func TestLoginAllCLIs(t *testing.T) {
	code, out, _ := run(allCLIsEnv(t, true), "login")
	if code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	golden(t, "login-all-clis", out)
	code, out, _ = run(allCLIsEnv(t, false), "login", "opencode")
	if code != ExitNotConnected || !strings.Contains(out, "not_logged_in") || !strings.Contains(out, "opencode providers login") {
		t.Fatalf("opencode logged out: %d %q", code, out)
	}
	if code, out, _ := run(allCLIsEnv(t, true), "login", "grok"); code != ExitOK || !strings.Contains(out, "grok-cli 1.0.97") {
		t.Fatalf("login grok: %d %q", code, out)
	}
}

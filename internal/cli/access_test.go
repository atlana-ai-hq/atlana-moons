package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// US-37: `moons new --access`, and the ACCESS column of `moons ls`.
func TestNewAccessFlag(t *testing.T) {
	base := []string{"--purpose", "p", "--task", "t"}
	for _, c := range []struct {
		name string
		args []string
		code int
		want string // in stderr, or the access line written
	}{
		{"ask", append([]string{"m1", "--provider", "claude", "--access", "ask"}, base...), ExitOK, "access: ask\n"},
		{"write worker", append([]string{"m2", "--provider", "claude", "--role", "worker", "--access", "write"}, base...), ExitOK, "access: write\n"},
		{"codex write", append([]string{"m3", "--provider", "openai", "--access", "write"}, base...), ExitOK, "access: write\n"},
		{"bogus", append([]string{"m4", "--provider", "claude", "--access", "bogus"}, base...), ExitInvalid, "invalid_access"},
		{"write watcher", append([]string{"m5", "--provider", "claude", "--role", "watcher", "--access", "write"}, base...), ExitInvalid, "invalid_access"},
		{"ask orchestrator", append([]string{"m6", "--provider", "claude", "--role", "orchestrator", "--access", "ask"}, base...), ExitInvalid, "invalid_access"},
		{"codex ask", append([]string{"m7", "--provider", "openai", "--access", "ask"}, base...), ExitInvalid, "access_unsupported"},
		{"grok read", append([]string{"m8", "--provider", "grok", "--access", "read"}, base...), ExitInvalid, "access_unsupported"},
		{"api key read", append([]string{"m9", "--provider", "claude", "--auth", "api_key", "--access", "read"}, base...), ExitInvalid, "access_unsupported"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := flagsEnv(t)
			code, _, errOut := newRun(env, noTUI(t), append([]string{"new"}, c.args...)...)
			if code != c.code {
				t.Fatalf("exit %d, want %d: %s", code, c.code, errOut)
			}
			file := filepath.Join(env.Cwd, ".moons", "moons", c.args[0], "moon.yaml")
			b, err := os.ReadFile(file)
			if c.code != ExitOK {
				if err == nil {
					t.Errorf("nothing must be written:\n%s", b)
				}
				if !strings.Contains(errOut, c.want) {
					t.Errorf("stderr %q, want %q", errOut, c.want)
				}
				return
			}
			if err != nil || !strings.Contains(string(b), c.want) {
				t.Fatalf("%v\n%s", err, b)
			}
			if code, out, _ := newRun(env, noTUI(t), "validate"); code != ExitOK {
				t.Errorf("validate exit %d: %s", code, out)
			}
		})
	}
}

func TestLsAccess(t *testing.T) {
	env := flagsEnv(t)
	for _, args := range [][]string{
		{"m-read", "--provider", "claude", "--access", "read"},
		{"m-none", "--provider", "claude"},
	} {
		if code, _, errOut := newRun(env, noTUI(t), append(append([]string{"new"}, args...), "--purpose", "p", "--task", "t")...); code != ExitOK {
			t.Fatalf("new %v: %s", args, errOut)
		}
	}
	code, out, _ := run(env, "ls")
	if code != ExitOK {
		t.Fatalf("exit %d", code)
	}
	lines := strings.Split(out, "\n")
	if !strings.Contains(lines[0], "ACCESS") {
		t.Fatalf("no ACCESS column:\n%s", out)
	}
	if !strings.Contains(out, "set access:") {
		t.Errorf("no hint for an unset access:\n%s", out)
	}
	for _, l := range lines {
		f := strings.Fields(l)
		switch {
		case len(f) > 0 && f[0] == "m-read" && !strings.Contains(l, " read "):
			t.Errorf("m-read: %q", l)
		case len(f) > 0 && f[0] == "m-none" && !strings.Contains(l, " - "):
			t.Errorf("m-none: %q", l)
		}
	}
	// No hint when every moon sets access.
	if err := os.RemoveAll(filepath.Join(env.Cwd, ".moons", "moons", "m-none")); err != nil {
		t.Fatal(err)
	}
	if _, out, _ := run(env, "ls"); strings.Contains(out, "set access:") {
		t.Errorf("hint shown though every moon sets access:\n%s", out)
	}
}

// moons add says what a shared moon may change before it is installed.
func TestAddMoonShowsAccess(t *testing.T) {
	cat, down := catalogueJSON, false
	withAccess := strings.Replace(kitMoon, "provider: claude\n", "provider: claude\naccess: write\n", 1)
	tb := gz(t, map[string]string{"moons/moon-kit/moon.yaml": withAccess, "moons/moon-kit/scripts/lint.sh": "#!/bin/sh\n"})
	env := constellationsEnv(t, tb, &cat, &down)
	code, out, errOut := runIn(env, "n\n", "add", "moon-kit")
	if code != ExitOK || !strings.Contains(errOut, "moon-kit: access write") || !strings.Contains(out, "Nothing was installed.") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
}

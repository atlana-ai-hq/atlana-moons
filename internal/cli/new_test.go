package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// answer plays keys into the wizard, the way a user would.
func answer(keys ...string) func(tea.Model) error {
	return func(m tea.Model) error {
		for _, k := range keys {
			var msg tea.KeyPressMsg
			switch k {
			case "enter":
				msg = tea.KeyPressMsg{Code: tea.KeyEnter}
			case "esc":
				msg = tea.KeyPressMsg{Code: tea.KeyEscape}
			case "down":
				msg = tea.KeyPressMsg{Code: tea.KeyDown}
			case "backspace":
				msg = tea.KeyPressMsg{Code: tea.KeyBackspace}
			default:
				for _, r := range k {
					m, _ = m.Update(tea.KeyPressMsg{Code: r, Text: string(r)})
				}
				continue
			}
			m, _ = m.Update(msg)
		}
		return nil
	}
}

func newRun(env Env, program func(tea.Model) error, args ...string) (int, string, string) {
	var o, e bytes.Buffer
	a := &App{Stdout: &o, Stderr: &e, Env: env, RunProgram: program}
	return a.Run(args), o.String(), e.String()
}

func TestNewWritesAMoonThatValidates(t *testing.T) {
	env := claudeEnv(t, "connected")
	env.GlobalDir = filepath.Join(t.TempDir(), "global")
	env.Cwd = t.TempDir()
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\nchannels:\n  - name: \"#frontend\"\n"})

	var seen tea.Model
	keys := answer("moon-new", "enter", "enter", "enter", "enter", "Writes docs.", "enter", "enter", "enter", "Draft docs", "enter", "enter", "enter", "enter")
	code, out, errOut := newRun(env, func(m tea.Model) error { seen = m; return keys(m) }, "new")
	if code != ExitOK {
		t.Fatalf("exit %d: %s %s", code, out, errOut)
	}
	if _, ok := seen.(*tui.WizardProgram); !ok {
		t.Fatalf("ran %T", seen)
	}
	file := filepath.Join(env.Cwd, ".moons", "moons", "moon-new", "moon.yaml")
	if !strings.Contains(out, file) {
		t.Errorf("stdout %q doesn't name %s", out, file)
	}
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := run(env, "validate"); code != ExitOK {
		t.Errorf("moons validate: exit %d\n%s", code, out)
	}
}

func TestNewCancelledAndGlobal(t *testing.T) {
	env := claudeEnv(t, "missing") // claude not installed: still offered, shown as not connected
	env.GlobalDir = filepath.Join(t.TempDir(), "global")
	env.Cwd = t.TempDir()
	code, out, _ := newRun(env, answer("esc"), "new")
	if code != ExitError || !strings.Contains(out, "No moon was created.") {
		t.Errorf("cancel: %d %q", code, out)
	}
	code, out, _ = newRun(env, answer("moon-g", "enter", "enter", "enter", "enter", "Global.", "enter", "enter", "enter", "Help", "enter", "enter", "enter"), "new", "--global")
	if code != ExitOK || !strings.Contains(out, filepath.Join(env.GlobalDir, "moons", "moon-g")) || !strings.Contains(out, "install Claude Code") {
		t.Errorf("global, claude missing: %d %q", code, out)
	}
	env2 := claudeEnv(t, "logged-out")
	env2.GlobalDir, env2.Cwd = filepath.Join(t.TempDir(), "global"), t.TempDir()
	code, out, _ = newRun(env2, answer("moon-l", "enter", "enter", "enter", "enter", "Logs.", "enter", "enter", "enter", "Read", "enter", "enter", "enter"), "new")
	if code != ExitOK || !strings.Contains(out, "run `moons login claude`") {
		t.Errorf("logged out: %d %q", code, out)
	}
	if code, _, _ := run(env, "new", "extra"); code != ExitInvalid {
		t.Errorf("extra argument: exit %d", code)
	}
}

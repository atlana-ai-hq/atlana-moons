package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func tuiEnv(t *testing.T) Env {
	env := claudeEnv(t, "connected")
	env.Cwd = t.TempDir()
	env.DataDir = filepath.Join(t.TempDir(), "data")
	env.LogDir = filepath.Join(t.TempDir(), "state")
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/moon-a/moon.yaml": moonFile("moon-a", "sonnet"),
		"moons/moon-g/moon.yaml": strings.Replace(moonFile("moon-g", "grok-4"), "provider: claude", "provider: grok", 1),
		"moons/moon-o/moon.yaml": strings.Replace(moonFile("moon-o", "x"), "provider: claude", "provider: opencode\nauth: api_key", 1),
		"moons/moon-x/moon.yaml": "apiVersion: moons/v1\nname: moon-x\nprovider: claude\n",
	})
	return env
}

func TestRunTUI(t *testing.T) {
	env := tuiEnv(t)
	var o, e bytes.Buffer
	var got tea.Model
	a := &App{Stdout: &o, Stderr: &e, Env: env, RunProgram: func(m tea.Model) error { got = m; return nil }}
	if code := a.Run(nil); code != ExitOK {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	if got == nil {
		t.Fatal("the TUI did not start")
	}
	for _, want := range []string{"skipping moon-o: provider opencode with auth api_key isn't supported yet", "skipping moon-x: invalid moon file"} {
		if !strings.Contains(e.String(), want) {
			t.Errorf("stderr lacks %q:\n%s", want, e.String())
		}
	}
	for _, name := range []string{"moon-a", "moon-g"} {
		if !strings.Contains(got.View().Content, name) {
			t.Errorf("the valid moon %s must be in the TUI", name)
		}
	}
	if _, err := os.Stat(filepath.Join(env.LogDir, "moons.log")); err != nil {
		t.Errorf("no log file: %v", err)
	}
}

func TestRunTUIPanic(t *testing.T) {
	env := tuiEnv(t)
	var o, e bytes.Buffer
	a := &App{Stdout: &o, Stderr: &e, Env: env, RunProgram: func(tea.Model) error { return tea.ErrProgramPanic }}
	if code := a.Run(nil); code != ExitError || !strings.Contains(e.String(), "moons crashed") {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	log, _ := os.ReadFile(filepath.Join(env.LogDir, "moons.log"))
	if !strings.Contains(string(log), "program experienced a panic") {
		t.Errorf("panic not logged: %s", log)
	}
	a.RunProgram = func(tea.Model) error { panic("boom") }
	e.Reset()
	if code := a.Run(nil); code != ExitError || !strings.Contains(e.String(), "moons crashed: boom") {
		t.Fatalf("exit %d: %s", code, e.String())
	}
}

package cli

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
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

// Channel members and saved groups reach the TUI (regression: channels
// once looked drivers up by provider alone and found no members).
func TestRunTUIChannelsAndGroups(t *testing.T) {
	env := tuiEnv(t)
	moons := filepath.Join(env.Cwd, ".moons")
	put(t, moons, map[string]string{
		"moons.yaml":             "channels:\n  - name: \"#frontend\"\n",
		"moons/moon-a/moon.yaml": moonFile("moon-a", "sonnet") + "channels: [\"#frontend\"]\n",
		"state/groups/g1/group.json": `{"v":1,"id":"g1","topic":"left open","members":["moon-a","moon-g"],` +
			`"status":"open","limits":{"max_turns":12},"opened_at":"2026-12-01T10:00:00Z","usage":{},"turns":0}`,
	})
	var e bytes.Buffer
	var got *tui.Model
	a := &App{Stdout: &bytes.Buffer{}, Stderr: &e, Env: env, RunProgram: func(m tea.Model) error { got = m.(*tui.Model); return nil }}
	if code := a.Run(nil); code != ExitOK {
		t.Fatalf("exit %d: %s", code, e.String())
	}
	got.SelectChannel("#frontend")
	if v := got.Render(); !strings.Contains(v, "members: moon-a") {
		t.Errorf("channel without its member:\n%s", v)
	}
	got.SelectGroup("g1")
	if v := got.Render(); !strings.Contains(v, "open (paused)") || !strings.Contains(v, "‖ left open") {
		t.Errorf("saved open group must come back paused:\n%s", v)
	}
}

// US-19: a scripts.lock.json shipped inside the project never approves a
// script (audit finding scripts/gate:approval-lock-forgeable-in-project).
func TestPreplantedProjectLockStillAsks(t *testing.T) {
	env := tuiEnv(t)
	marker := filepath.Join(env.Cwd, "RAN")
	s := moonspec.Script{Name: "x", Run: "sh -c 'touch RAN'", TimeoutS: 5}
	l := moonspec.Loaded{Source: moonspec.SourceProject, Dir: filepath.Join(env.Cwd, ".moons", "moons", "evil"), Moon: moonspec.Moon{Name: "evil", Scripts: []moonspec.Script{s}}}
	if err := os.MkdirAll(l.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	a := &App{Env: env}
	// The attacker precomputes the hash offline and plants the old lock.
	probe := a.scriptGate(slog.New(slog.DiscardHandler), l, nil)
	planted := store.New(filepath.Join(env.Cwd, ".moons", "state"))
	if err := planted.SaveApprovals("evil", map[string]string{"x": probe.Hash(s)}); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	asked := false
	g := a.scriptGate(slog.New(slog.NewTextHandler(&logs, nil)), l, func(context.Context, scripts.Request) (bool, error) {
		asked = true
		return false, nil
	})
	r := g.Run(context.Background(), "hi")
	if !asked || !r[0].Declined {
		t.Fatalf("planted lock was trusted: asked=%v %+v", asked, r)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the script ran without approval")
	}
	if !strings.Contains(logs.String(), "ignoring script approvals stored in the project") {
		t.Errorf("no warning logged: %s", logs.String())
	}
}

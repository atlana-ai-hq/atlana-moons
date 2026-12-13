package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

var keyBack = tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}

func wizardConfig(t *testing.T) NewMoonConfig {
	t.Helper()
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "moons.yaml"), []byte("apiVersion: moons/v1\nchannels:\n  - name: \"#frontend\"\n  - name: \"#ops\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewMoonConfig{Root: root, Channels: []string{"#frontend", "#ops"}, Providers: func() []ProviderChoice {
		return []ProviderChoice{
			{Provider: "claude", Auth: "subscription", Label: "claude · subscription (claude-cli)", Connected: true},
			{Provider: "grok", Auth: "subscription", Label: "grok · subscription (grok-cli)"},
		}
	}}
}

func wtype(w *Wizard, s string) {
	for _, r := range s {
		if r == ' ' {
			w.Key(keySpace)
			continue
		}
		w.Key(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
}

func screen(w *Wizard) string { return ansi.Strip(strings.Join(w.Lines(60), "\n")) + "\n" }

func enter(w *Wizard) { w.Key(press("enter")) }

// fill answers every step: claude, no model, two tasks, #frontend, 5000 tokens.
func fill(w *Wizard, name string) {
	wtype(w, name)
	enter(w)
	enter(w) // claude
	enter(w) // no model
	enter(w) // no backup models
	wtype(w, "Reviews UI changes.")
	enter(w)
	enter(w) // role: worker
	enter(w) // access: ask
	wtype(w, "Review diffs; Fix layout")
	enter(w)
	w.Key(keySpace) // #frontend
	enter(w)
	wtype(w, "5000")
	enter(w)
}

func TestWizardWritesAValidMoon(t *testing.T) {
	cfg := wizardConfig(t)
	w := NewWizard(cfg)
	fill(w, "moon-ui")
	golden.RequireEqual(t, screen(w)) // the review step
	enter(w)
	if !w.Done() || w.Path != moonspec.File(cfg.Root, "moon-ui") {
		t.Fatalf("not written: %+v\n%s", w, screen(w))
	}
	// what `moons validate` checks
	res, err := moonspec.Load([]moonspec.Root{{Dir: cfg.Root, Source: moonspec.SourceProject}})
	if err != nil {
		t.Fatal(err)
	}
	l, ok := res.Find("moon-ui")
	if !ok || !l.Valid || !res.OK() {
		t.Fatalf("invalid: %v", res.Issues)
	}
	m := l.Moon
	if m.Provider != "claude" || len(m.Goals.Tasks) != 2 || m.Goals.Tasks[1] != "Fix layout" ||
		strings.Join(m.Channels, ",") != "#frontend" || m.Budget.MaxTokensPerSession != 5000 {
		t.Errorf("moon %+v", m)
	}
	if msg := w.DoneMessage(); !strings.Contains(msg, "moon.yaml") || strings.Contains(msg, "moons login") {
		t.Errorf("done message %q", msg)
	}
}

func TestWizardBackKeepsAnswers(t *testing.T) {
	w := NewWizard(wizardConfig(t))
	wtype(w, "moon-ui")
	enter(w)
	w.Key(keyDown) // grok
	enter(w)
	w.Key(keyBack)
	if w.step != stepProvider || w.sel != 1 {
		t.Fatalf("back to provider: step %d sel %d", w.step, w.sel)
	}
	w.Key(keyBack)
	if w.in.Value() != "moon-ui" {
		t.Errorf("name lost: %q", w.in.Value())
	}
	enter(w)
	enter(w)
	wtype(w, "gpt")
	w.Key(keyBack) // an unconfirmed answer is kept too
	enter(w)
	if w.in.Value() != "gpt" {
		t.Errorf("model lost: %q", w.in.Value())
	}
}

func TestWizardShowsDisconnectedProviders(t *testing.T) {
	w := NewWizard(wizardConfig(t))
	wtype(w, "moon-g")
	enter(w)
	w.Key(keyDown)
	out := screen(w)
	if !strings.Contains(out, "grok · subscription (grok-cli)  ✗ not connected") || !strings.Contains(out, "run `moons login grok`") {
		t.Fatalf("disconnected provider:\n%s", out)
	}
	enter(w)
	enter(w)
	enter(w) // no backup models
	wtype(w, "Checks logs.")
	enter(w)
	enter(w) // role: worker
	wtype(w, "Read logs")
	for i := 0; i < 5 && w.step != stepReview; i++ {
		enter(w)
	}
	enter(w)
	if !strings.Contains(w.DoneMessage(), "moons login grok") {
		t.Errorf("no login hint after writing: %q", w.DoneMessage())
	}
}

func TestWizardAsksBeforeOverwriting(t *testing.T) {
	cfg := wizardConfig(t)
	if _, err := moonspec.Write(cfg.Root, moonspec.Moon{Name: "moon-ui", Provider: "claude", Context: moonspec.Context{MaxTokens: 100000}, Goals: moonspec.Goals{Purpose: "Old.", Tasks: []string{"Old task"}}}, nil, false); err != nil {
		t.Fatal(err)
	}
	w := NewWizard(cfg)
	fill(w, "moon-ui")
	enter(w)
	if !w.confirm || !strings.Contains(screen(w), "already exists. Overwrite it?") {
		t.Fatalf("no overwrite question:\n%s", screen(w))
	}
	w.Key(tea.KeyPressMsg{Code: 'n', Text: "n"})
	if w.Done() || w.step != stepName {
		t.Fatalf("n should go back to the name: %+v", w.step)
	}
	for i := 0; i < 10 && w.step != stepReview; i++ {
		enter(w)
	}
	enter(w)
	w.Key(tea.KeyPressMsg{Code: 'y', Text: "y"})
	b, _ := os.ReadFile(moonspec.File(cfg.Root, "moon-ui"))
	if !w.Done() || !strings.Contains(string(b), "Reviews UI changes.") {
		t.Fatalf("not overwritten:\n%s", b)
	}
}

func TestWizardInlineErrorsAndCancel(t *testing.T) {
	w := NewWizard(wizardConfig(t))
	wtype(w, "Bad Name")
	enter(w)
	if w.step != stepName || !strings.Contains(screen(w), "lowercase letters") {
		t.Fatalf("bad name accepted:\n%s", screen(w))
	}
	w.in.SetValue("moon-ok")
	enter(w)
	enter(w)
	enter(w)
	enter(w) // empty purpose
	if w.step != stepPurpose || !strings.Contains(screen(w), "what this moon is for") {
		t.Fatalf("empty purpose accepted:\n%s", screen(w))
	}
	wtype(w, "Does things.")
	enter(w)
	enter(w) // role: worker
	enter(w) // access: ask
	enter(w) // no task
	if w.step != stepTasks || !strings.Contains(screen(w), "at least one task") {
		t.Fatalf("no task accepted:\n%s", screen(w))
	}
	w.Key(press("esc"))
	if !w.Cancelled || w.DoneMessage() != "No moon was created." {
		t.Errorf("cancel: %+v %q", w.Cancelled, w.DoneMessage())
	}
}

func TestWizardSkipsChannelsWhenNoneAreDeclared(t *testing.T) {
	cfg := wizardConfig(t)
	cfg.Channels = nil
	w := NewWizard(cfg)
	wtype(w, "moon-x")
	enter(w)
	enter(w)
	enter(w)
	enter(w) // no backup models
	wtype(w, "Does x.")
	enter(w)
	enter(w) // role: worker
	enter(w) // access: ask
	wtype(w, "x")
	enter(w) // tasks
	if w.step != stepBudget {
		t.Fatalf("step %d, want budget", w.step)
	}
	w.Key(keyBack)
	if w.step != stepTasks {
		t.Fatalf("back from budget: step %d, want tasks", w.step)
	}
}

func TestNewCommandInTheApp(t *testing.T) {
	m := model(newFake("moon-a"))
	command(m, "/new")
	if !strings.Contains(frame(m), "creating moons isn't available here") {
		t.Fatalf("no config:\n%s", frame(m))
	}
	cfg := wizardConfig(t)
	m = model(newFake("moon-a"))
	WithNewMoon(cfg)(m)
	command(m, "/new")
	if m.wiz == nil || !strings.Contains(frame(m), "New moon · 1/11 Name") {
		t.Fatalf("wizard not shown:\n%s", frame(m))
	}
	typeText(m, "moon-new")
	for i := 0; i < 5 && m.wiz != nil && m.wiz.step != stepPurpose; i++ {
		m.Update(press("enter"))
	}
	typeText(m, "Helps.")
	m.Update(press("enter"))
	m.Update(press("enter")) // role: worker
	m.Update(press("enter")) // access: ask
	typeText(m, "Help")
	for i := 0; i < 10 && m.wiz != nil; i++ {
		m.Update(press("enter"))
	}
	if !strings.Contains(frame(m), "Wrote ") {
		t.Errorf("no done note:\n%s", frame(m))
	}
	if _, err := os.Stat(moonspec.File(cfg.Root, "moon-new")); err != nil {
		t.Error(err)
	}
}

func TestWizardTextIsTranslated(t *testing.T) {
	i18n.Set(i18n.Portuguese)
	defer i18n.Set(i18n.English)
	for s, title := range stepTitles {
		if i18n.T(title) == title {
			t.Errorf("step %d title %q has no pt-BR entry", s, title)
		}
	}
	for s, h := range stepHelp {
		if i18n.T(h) == h {
			t.Errorf("step %d hint %q has no pt-BR entry", s, h)
		}
	}
}

func TestWizardBackupModels(t *testing.T) {
	w := NewWizard(wizardConfig(t))
	wtype(w, "moon-x")
	enter(w)
	enter(w) // the first provider
	enter(w) // default model
	if w.step != stepFallback {
		t.Fatalf("step %d, want fallback", w.step)
	}
	wtype(w, "mistral/big")
	enter(w)
	if w.step != stepFallback || !strings.Contains(w.err, "unknown provider") {
		t.Fatalf("bad backup accepted: step %d err %q", w.step, w.err)
	}
	for range "mistral/big" {
		w.Key(press("backspace"))
	}
	wtype(w, "claude; opencode/ollama/qwen3:8b")
	enter(w)
	if w.step != stepPurpose {
		t.Fatalf("step %d, want purpose (err %q)", w.step, w.err)
	}
	fb := w.Moon().Fallback
	if len(fb) != 2 || fb[0].Provider != "claude" || fb[1].Provider != "opencode" || fb[1].Model != "ollama/qwen3:8b" {
		t.Fatalf("fallback %+v", fb)
	}
}

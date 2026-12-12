package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// toAccess answers the steps before the access one, with the role at index
// role and the provider at index prov.
func toAccess(t *testing.T, w *Wizard, prov, role int) {
	t.Helper()
	wtype(w, "moon-r")
	enter(w)
	for range prov {
		w.Key(keyDown)
	}
	enter(w) // provider
	enter(w) // no model
	enter(w) // no backup models
	wtype(w, "Does things.")
	enter(w)
	for range role {
		w.Key(keyDown)
	}
	enter(w) // role
}

func accessConfig(t *testing.T) NewMoonConfig {
	cfg := wizardConfig(t)
	cfg.Providers = func() []ProviderChoice {
		return []ProviderChoice{
			{Provider: "claude", Auth: "subscription", Label: "claude · subscription (claude-cli)", Connected: true},
			{Provider: "openai", Auth: "subscription", Label: "openai · subscription (codex-cli)", Connected: true},
			{Provider: "grok", Auth: "subscription", Label: "grok · subscription (grok-cli)", Connected: true},
			{Provider: "claude", Auth: "api_key", Label: "claude · api_key (anthropic-api)", Connected: true},
		}
	}
	return cfg
}

// US-37: read, ask (the default) and write, one line each.
func TestWizardAccessStepFrame(t *testing.T) {
	w := NewWizard(accessConfig(t))
	toAccess(t, w, 0, 0)
	if w.step != stepAccess {
		t.Fatalf("step %d, want access", w.step)
	}
	golden.RequireEqual(t, screen(w))
}

func TestWizardAccessOptions(t *testing.T) {
	for _, c := range []struct {
		name       string
		prov, role int
		want       string // the options' labels, the default first
		def        string
	}{
		{"claude worker", 0, 0, "read ask write none", "ask"},
		{"claude no role", 0, 3, "read ask write none", "ask"},
		{"claude watcher", 0, 2, "read none", "none"},
		{"claude orchestrator", 0, 1, "read none", "none"},
		{"codex worker", 1, 0, "read write none", "none"},
		{"grok", 2, 0, "", ""},
		{"claude api key", 3, 0, "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := NewWizard(accessConfig(t))
			toAccess(t, w, c.prov, c.role)
			var got []string
			for _, i := range w.accessOptions() {
				got = append(got, accessChoices[i].label)
			}
			if c.want == "" {
				if w.step == stepAccess {
					t.Fatalf("the access step must be skipped: %v", got)
				}
				if a := w.Moon().Access; a != "" {
					t.Fatalf("access %q", a)
				}
				return
			}
			if w.step != stepAccess || strings.Join(got, " ") != c.want {
				t.Fatalf("step %d options %v, want %q", w.step, got, c.want)
			}
			if def := accessChoices[w.accessOptions()[w.sel]].label; def != c.def {
				t.Errorf("default %q, want %q", def, c.def)
			}
		})
	}
}

// Each choice writes a moon that validates, with the right access line.
func TestWizardAccessChoices(t *testing.T) {
	for i, want := range []string{"read", "ask", "write", ""} {
		cfg := accessConfig(t)
		w := NewWizard(cfg)
		toAccess(t, w, 0, 0)
		w.sel = 0
		for range i {
			w.Key(keyDown)
		}
		enter(w)
		wtype(w, "x")
		for j := 0; j < 5 && !w.Done(); j++ {
			enter(w)
		}
		if w.Path == "" {
			t.Fatalf("%q: not written: %s", want, screen(w))
		}
		b, _ := os.ReadFile(w.Path)
		if has := strings.Contains(string(b), "access: "+want+"\n"); want != "" && !has {
			t.Errorf("no access %s:\n%s", want, b)
		}
		if want == "" && strings.Contains(string(b), "access:") {
			t.Errorf("none wanted:\n%s", b)
		}
		res, err := moonspec.Load([]moonspec.Root{{Dir: cfg.Root}})
		if err != nil || !res.OK() || res.Moons[0].Moon.Access != want {
			t.Errorf("%q: %v %+v", want, err, res)
		}
	}
}

// Going back to a role that can't have the chosen access drops it.
func TestWizardAccessFollowsRole(t *testing.T) {
	w := NewWizard(accessConfig(t))
	toAccess(t, w, 0, 0)
	w.Key(keyDown) // write
	enter(w)
	if w.Moon().Access != "write" {
		t.Fatalf("access %q", w.Moon().Access)
	}
	w.Key(keyBack)
	w.Key(keyBack) // role
	w.Key(keyDown)
	w.Key(keyDown) // watcher
	enter(w)
	if w.step != stepAccess || accessChoices[w.accessOptions()[w.sel]].label != "none" {
		t.Fatalf("step %d sel %d", w.step, w.sel)
	}
	if got := w.Moon().Access; got != "" {
		t.Errorf("a watcher can't keep write: %q", got)
	}
}

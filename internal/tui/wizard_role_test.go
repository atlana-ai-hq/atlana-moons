package tui

import (
	"os"
	"strings"
	"testing"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// toRole answers the steps before the role one.
func toRole(t *testing.T, w *Wizard) {
	t.Helper()
	wtype(w, "moon-r")
	enter(w)
	enter(w) // claude
	enter(w) // no model
	enter(w) // no backup models
	wtype(w, "Does things.")
	enter(w)
	if w.step != stepRole {
		t.Fatalf("step %d, want role", w.step)
	}
}

func TestWizardRoleStepFrame(t *testing.T) {
	w := NewWizard(wizardConfig(t))
	toRole(t, w)
	golden.RequireEqual(t, screen(w))
}

// Each choice writes a file that validates; "no role" writes no role line.
func TestWizardRoleChoices(t *testing.T) {
	for i, c := range roleChoices {
		t.Run(c.label, func(t *testing.T) {
			cfg := wizardConfig(t)
			w := NewWizard(cfg)
			toRole(t, w)
			for range i {
				w.Key(keyDown)
			}
			enter(w)
			enter(w) // access: the default
			wtype(w, "x")
			for j := 0; j < 5 && !w.Done(); j++ {
				enter(w)
			}
			if w.Path == "" {
				t.Fatalf("not written: %s", screen(w))
			}
			b, _ := os.ReadFile(w.Path)
			if has := strings.Contains(string(b), "role: "+string(c.role)); c.role != "" && !has {
				t.Fatalf("no role %s:\n%s", c.role, b)
			}
			if c.role == "" && strings.Contains(string(b), "role:") {
				t.Fatalf("no role wanted:\n%s", b)
			}
			res, err := moonspec.Load([]moonspec.Root{{Dir: cfg.Root}})
			if err != nil || len(res.Moons) != 1 || !res.Moons[0].Valid {
				t.Fatalf("invalid: %v %+v", err, res)
			}
		})
	}
}

func TestWizardRoleKeptGoingBack(t *testing.T) {
	w := NewWizard(wizardConfig(t))
	toRole(t, w)
	w.Key(keyDown)
	w.Key(keyDown) // watcher
	enter(w)
	w.Key(keyBack)
	if w.step != stepRole || w.sel != 2 {
		t.Fatalf("step %d sel %d", w.step, w.sel)
	}
	if got := w.Moon().Role; got != moonspec.RoleWatcher {
		t.Fatalf("role %q", got)
	}
}

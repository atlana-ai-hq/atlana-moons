package tui

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// bg is the code that sets c as the background.
func bg(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("48;2;%d;%d;%d", r>>8, g>>8, b>>8)
}

// highlighted are the screen's lines with c behind them.
func highlighted(m *Model, c color.Color) string {
	var out []string
	for l := range strings.SplitSeq(m.Render(), "\n") {
		if strings.Contains(l, bg(c)) {
			out = append(out, ansi.Strip(l))
		}
	}
	return strings.Join(out, "\n")
}

func attentionTeam(t *testing.T, mode string) *Model {
	t.Helper()
	t.Cleanup(func() { WithAttention(AttentionHighlight, "")(&Model{}) }) // the state colours are shared
	m, _, _ := team(t, 160, 48, WithAttention(mode, ""))
	return m
}

// What waits is highlighted and says so in words: the counter, the sidebar and
// the lists of every view.
func TestWhatWaitsIsHighlighted(t *testing.T) {
	m := attentionTeam(t, AttentionHighlight)
	wants(t, highlighted(m, colorWarn), "[! 3 waiting for you]", "! t_aaaaaaaaaaaa !1", "      waiting for you", "! Review task t_aaaaaaaaaaaa", "! report ready · t_aaaaaaaaaaaa · waiting for you")
	if strings.Contains(highlighted(m, colorWarn), "Budget") {
		t.Error("what doesn't wait is highlighted")
	}
	if m.hl.left != 0 {
		t.Error("it moves")
	}
	keys(m, "f")
	wants(t, highlighted(m, colorWarn), "! report ready · t_aaaaaaaaaaaa · waiting for you")
	keys(m, "c")
	m.SelectMoon("sentry")
	wants(t, highlighted(m, colorWarn), "    waiting for you")
	// Nothing waits: nothing is highlighted.
	m.merges, m.plans, m.queue = nil, nil, nil
	m.Update(frameMsg{})
	for _, k := range []string{"shift+tab", "f", "m"} {
		if s := highlighted(m, colorWarn); s != "" {
			t.Errorf("nothing waits:\n%s", s)
		}
		keys(m, k)
	}
}

// The selection stays visible on a row that waits.
func TestSelectionShowsOverTheHighlight(t *testing.T) {
	m := attentionTeam(t, AttentionHighlight)
	m.shell.mainFocus, m.shell.mainKey = true, keyDecision+"t_aaaaaaaaaaaa"
	wants(t, highlighted(m, colorMain), "› ! Review task t_aaaaaaaaaaaa")
}

// A closed group says that something in it waits.
func TestClosedGroupShowsWhatWaits(t *testing.T) {
	m := attentionTeam(t, AttentionHighlight)
	m.shell.expanded = map[string]bool{"active": false}
	wants(t, highlighted(m, colorWarn), "▸ Active tasks [2] !2")
}

// The neutral mode keeps the words and the marks, and has no state colours.
func TestNeutralHasNoHighlight(t *testing.T) {
	m := attentionTeam(t, AttentionNeutral)
	out := m.Render()
	for _, c := range append(pulseShades[:], colorBad, colorThird) {
		if strings.Contains(out, bg(c)) || strings.Contains(out, strings.Replace(bg(c), "48;", "38;", 1)) {
			t.Errorf("%v is on the screen", c)
		}
	}
	wants(t, ansi.Strip(out), "[! 3 waiting for you]", "! t_aaaaaaaaaaaa !1", "      waiting for you", "report ready · t_aaaaaaaaaaaa · waiting for you")
	if m.hl.left != 0 {
		t.Error("it moves")
	}
}

// A pulse is short, starts over when the notice comes back, and never changes
// a word or takes a key.
func TestPulseEnds(t *testing.T) {
	m := attentionTeam(t, AttentionPulse)
	if time.Duration(m.hl.left)*pulseStep != 5*time.Second {
		t.Fatalf("%d steps left", m.hl.left)
	}
	words, shades := lit(m), map[string]bool{}
	old := pulseMsg{m.hl.n - 1}
	for range pulseSteps {
		m.Update(old) // an older one's timer
		for _, c := range pulseShades {
			if highlighted(m, c) != "" {
				shades[bg(c)] = true
			}
		}
		m.Update(pulseMsg{m.hl.n})
		if lit(m) != words {
			t.Fatal("the words changed")
		}
	}
	if m.hl.left != 0 || len(shades) != 3 || highlighted(m, colorWarn) == "" {
		t.Errorf("left %d, shades %v", m.hl.left, shades)
	}
	if _, cmd := m.Update(pulseMsg{m.hl.n}); cmd != nil || m.hl.left != 0 {
		t.Error("it goes on")
	}
	m.Update(toastDoneMsg{m.toastN})
	m.Update(toastAgainMsg{m.toastN})
	if m.hl.left != pulseSteps {
		t.Error("the notice came back without a pulse")
	}
	m.merges, m.plans, m.queue = nil, nil, nil
	m.Update(frameMsg{})
	m.Update(pulseMsg{m.hl.n})
	if m.hl.left != 0 {
		t.Error("nothing waits, and it pulses")
	}
}

// Every shade of a pulse is readable under the text on it (WCAG AA, 4.5 to 1).
func TestPulseIsReadable(t *testing.T) {
	light := func(c color.Color) float64 {
		r, g, b, _ := c.RGBA()
		f := func(v uint32) float64 { // close enough to sRGB
			x := float64(v) / 0xffff
			return x * x * (0.2 + 0.8*x)
		}
		return 0.2126*f(r) + 0.7152*f(g) + 0.0722*f(b)
	}
	for _, c := range pulseShades {
		if got := (light(c) + 0.05) / (light(colorNavy) + 0.05); got < 4.5 {
			t.Errorf("%v: %.1f", c, got)
		}
	}
}

// The words fit the sidebar in both languages, and a problem with the file
// shows until the next key.
func TestAttentionTexts(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	i18n.Set(i18n.Portuguese)
	m, _, _ := team(t, 80, 24, WithAttention(AttentionHighlight, "can't read it"))
	if out := lit(m); !strings.Contains(out, "      esperando você") || !strings.Contains(out, "can't read it") {
		t.Errorf("%s", out)
	}
	if waitText(mission.Agent{}) != "" {
		t.Error("nothing waits there")
	}
	var _ tea.Model = m
}

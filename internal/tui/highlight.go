package tui

import (
	"image/color"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// How strongly the screen shows what waits for the person (D18). The person
// chooses it in their own file; the words and marks are the same in all three.
const (
	AttentionPulse     = "pulse"     // highlighted, and it pulses for a moment
	AttentionHighlight = "highlight" // highlighted, nothing moves
	AttentionNeutral   = "neutral"   // no highlight, and neutral state colours
)

// A pulse is slow and short: one beat a second, five in all.
const (
	pulseStep  = 250 * time.Millisecond
	pulseSteps = 20
)

// pulseShades are the backgrounds of one beat, all readable under dark text.
var pulseShades = [4]color.Color{colorWarn, lipgloss.Color("#c8a86b"), lipgloss.Color("#a98f5a"), lipgloss.Color("#c8a86b")}

// pulseTick waits for the next step; tests put in one that never comes.
var pulseTick = tea.Tick

type pulseMsg struct{ n int }

// highlight is the state of what waits, as drawn.
type highlight struct {
	mode string
	n    int // numbers the pulses, so that an older one's timer doesn't touch it
	left int // steps still to come
}

// WithAttention sets how what waits is shown; problem, when there is one, says
// what is wrong with the person's file.
func WithAttention(mode, problem string) Option {
	return func(m *Model) {
		m.hl.mode = mode
		setAttention(mode)
		m.shell.notice = problem
	}
}

// setAttention sets the colours of the states, which every view shares.
func setAttention(mode string) {
	tokenActive, tokenDecision, tokenCritical = colorThird, colorWarn, colorBad
	if mode == AttentionNeutral {
		tokenActive, tokenDecision, tokenCritical = colorMuted, colorText, colorText
	}
}

// waitFill is the background of what waits now; nil in the neutral mode.
func (m *Model) waitFill() color.Color {
	if m.hl.mode == AttentionNeutral {
		return nil
	}
	return pulseShades[(pulseSteps-m.hl.left)%len(pulseShades)]
}

// waitBorder is the colour of the frame of a card or a toast.
func (m *Model) waitBorder() color.Color {
	if c := m.waitFill(); c != nil {
		return c
	}
	return tokenDecision
}

// pulse starts a pulse, in the mode that has one.
func (m *Model) pulse() tea.Cmd {
	if m.hl.mode != AttentionPulse {
		return nil
	}
	m.hl.n++
	m.hl.left = pulseSteps
	return m.nextPulse()
}

func (m *Model) nextPulse() tea.Cmd {
	n := m.hl.n
	return pulseTick(pulseStep, func(time.Time) tea.Msg { return pulseMsg{n} })
}

func (m *Model) onPulse(msg pulseMsg) tea.Cmd {
	if msg.n != m.hl.n || m.hl.left == 0 {
		return nil
	}
	m.hl.left--
	if len(m.waited) == 0 && len(m.missionState().Decisions) == 0 {
		m.hl.left = 0
	}
	if m.hl.left == 0 {
		return nil
	}
	return m.nextPulse()
}

// filled is text on the background of what waits.
func filled(text string, bg color.Color) string {
	return lipgloss.NewStyle().Bold(true).Foreground(colorNavy).Background(bg).Render(ansi.Strip(text))
}

// waitText says in words that a's chat waits for the person.
func waitText(a mission.Agent) string {
	if a.Waiting == 0 {
		return ""
	}
	return i18n.T("waiting for you")
}

// waitLine is waitText for a chat of the sidebar, w cells wide.
func (m *Model) waitLine(indent string, w int) string {
	text := sized(indent+i18n.T("waiting for you"), w)
	if c := m.waitFill(); c != nil {
		return filled(text, c)
	}
	return toned(toneDecision, text)
}

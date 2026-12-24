package tui

import (
	"image/color"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// The Mission Control design system (docs/adr/0009-mission-control-shell.md):
// colours named by what they mean, states that read without colour, and the
// panes, modal and drawer its views are made of.

// The brand palette by meaning.
var (
	tokenIdentity = colorMain  // the app's name, the open view
	tokenActive   = colorThird // at work
	tokenDecision = colorWarn  // waits for a person
	tokenCritical = colorBad   // failed or stopped
	tokenIdle     = colorMuted // nothing going on, secondary text
	tokenFocus    = colorSecond
	tokenBorder   = colorLine
	tokenText     = colorText
)

// tone is what a state means to the person looking at it.
type tone int

const (
	toneIdle tone = iota
	toneActive
	toneDone
	toneDecision
	toneCritical
	toneUnknown
)

func (t tone) color() color.Color {
	switch t {
	case toneActive, toneDone:
		return tokenActive
	case toneDecision:
		return tokenDecision
	case toneCritical:
		return tokenCritical
	}
	return tokenIdle
}

// mark is one cell that differs for each tone, so a state never depends on
// its colour.
func (t tone) mark() string {
	switch t {
	case toneActive:
		return "●"
	case toneDone:
		return "✓"
	case toneDecision:
		return "!"
	case toneCritical:
		return "✗"
	case toneUnknown:
		return "?"
	}
	return "○"
}

// toned is text in a tone's colour.
func toned(t tone, text string) string {
	return lipgloss.NewStyle().Foreground(t.color()).Render(text)
}

// Sizes that change the layout.
const (
	wideWidth    = 120 // the inspector fits beside the main pane
	drawerWidth  = 100 // the drawer fits under the main pane
	drawerHeight = 28  // rows of body: 30 with the header and the footer
	inspectorW   = 36
	drawerH      = 10
)

// inspectorSize is the inspector's width, and whether it fits beside the main
// pane; it takes the whole body when it doesn't.
func inspectorSize(w int) (int, bool) {
	if w >= wideWidth {
		return inspectorW, true
	}
	return w, false
}

// drawerSize is the drawer's height in a body of h rows, and whether it fits
// under the main pane; it takes the whole body when it doesn't.
func drawerSize(w, h int) (int, bool) {
	if w >= drawerWidth && h >= drawerHeight {
		return drawerH, true
	}
	return h, false
}

// sized cuts or pads s to one row of exactly w cells.
func sized(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(w-ansi.StringWidth(s), 0))
}

// listRow is a row of a list. The selected one starts with "›", and is
// highlighted while its pane has the focus.
func listRow(text string, selected, focused bool, w int) string {
	if !selected {
		return sized("  "+text, w)
	}
	row := sized("› "+text, w)
	if focused {
		return lipgloss.NewStyle().Bold(true).Foreground(colorNavy).Background(tokenIdentity).Render(ansi.Strip(row))
	}
	return lipgloss.NewStyle().Bold(true).Foreground(tokenText).Render(ansi.Strip(row))
}

// pane draws lines in a box of exactly w by h cells. The title of the pane
// with the focus is in brackets, so focus doesn't depend on colour either.
func pane(title string, lines []string, w, h int, focused bool) []string {
	if w < 4 || h < 2 {
		return make([]string, max(h, 0))
	}
	st := lipgloss.NewStyle().Foreground(tokenBorder)
	if focused {
		st = lipgloss.NewStyle().Foreground(tokenFocus)
		title = "[" + title + "]"
	}
	inner := w - 2
	top := ansi.Truncate("─ "+title+" ", inner, "…")
	top += strings.Repeat("─", max(inner-ansi.StringWidth(top), 0))
	out := make([]string, 0, h)
	out = append(out, st.Render("╭"+top+"╮"))
	for i := range h - 2 {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out = append(out, st.Render("│")+sized(l, inner)+st.Render("│"))
	}
	return append(out, st.Render("╰"+strings.Repeat("─", inner)+"╯"))
}

// beside puts blocks of the same height next to each other.
func beside(blocks ...[]string) []string {
	var out []string
	for _, b := range blocks {
		if out == nil {
			out = make([]string, len(b))
		}
		for i := range out {
			if i < len(b) {
				out[i] += b[i]
			}
		}
	}
	return out
}

// over puts box in the middle of body, whose rows are w cells wide.
func over(body, box []string, w int) []string {
	if len(box) == 0 {
		return body
	}
	bw := ansi.StringWidth(box[0])
	x, y := max((w-bw)/2, 0), max((len(body)-len(box))/2, 0)
	out := append([]string(nil), body...)
	for i, l := range box {
		if y+i >= len(out) {
			break
		}
		// A wide character cut by an edge leaves a gap: sized fills it.
		left := sized(ansi.Truncate(out[y+i], x, ""), x)
		right := ansi.TruncateLeft(out[y+i], x+bw, "")
		out[y+i] = left + l + strings.Repeat(" ", max(w-x-bw-ansi.StringWidth(right), 0)) + right
	}
	return out
}

// window is the h rows of lines that start at top; top is moved so the
// window stays inside them.
func window(lines []string, top, h int) ([]string, int) {
	h = max(h, 0)
	top = max(min(top, len(lines)-h), 0)
	return lines[top:min(top+h, len(lines))], top
}

// reveal moves top so that row sel is among the h rows shown.
func reveal(top, sel, h int) int {
	return max(min(top, sel), sel-h+1, 0)
}

// asciiLines draws the app's own lines and marks with ASCII, one cell for one
// cell, for a terminal whose locale isn't UTF-8.
var asciiLines = strings.NewReplacer(
	"╭", "+", "╮", "+", "╰", "+", "╯", "+", "─", "-", "│", "|",
	"●", "*", "○", "o", "✓", "v", "✗", "x", "⏸", "=", "›", ">", "…", "~",
	"·", "-", "▾", "v", "▸", ">", "▍", "_", "⚙", "#", "↳", ">",
	"←", "<", "→", ">", "↑", "^", "↓", "v",
)

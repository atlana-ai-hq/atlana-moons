// Package termtext makes untrusted text safe to write to a terminal. The
// TUI and the CLI commands that print remote or model-written text use it.
package termtext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Clean makes untrusted text (model replies, channel posts, group
// transcripts, tool output, remote content) safe to write to the terminal.
// Escape sequences are dropped whole: CSI, and the string sequences OSC, DCS,
// SOS, PM and APC up to their terminator (BEL or ST), in both their 7-bit
// (ESC x) and 8-bit (C1) forms. Every other C0 and C1 control character is
// dropped except newline and tab, and invalid UTF-8 becomes U+FFFD.
// Unicode format characters (category Cf: bidi overrides and isolates,
// zero-width spaces and joiners, ...) are dropped too, so text can't reorder
// or hide what the terminal shows. An unterminated string sequence swallows
// the rest of the text, so a sequence split across stream chunks never
// reaches the terminal.
func Clean(s string) string {
	if !needsClean(s) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n <= 1 {
			b.WriteRune(utf8.RuneError)
			i++
			continue
		}
		i += n
		intro := r
		if r == 0x1b {
			if i >= len(s) {
				break
			}
			c, cn := utf8.DecodeRuneInString(s[i:])
			i += cn
			switch c {
			case '[':
				intro = 0x9b
			case ']':
				intro = 0x9d
			case 'P':
				intro = 0x90
			case 'X':
				intro = 0x98
			case '^':
				intro = 0x9e
			case '_':
				intro = 0x9f
			default:
				continue // a two-character escape: drop both
			}
		}
		switch {
		case intro == 0x9b: // CSI: parameters and intermediates, then a final byte
			for i < len(s) {
				c := s[i]
				i++
				if c >= 0x40 && c <= 0x7e || c < 0x20 {
					break
				}
			}
		case intro == 0x9d || intro == 0x90 || intro == 0x98 || intro == 0x9e || intro == 0x9f:
			i = skipString(s, i, intro == 0x9d)
		case intro == '\n' || intro == '\t':
			b.WriteRune(intro)
		case intro < 0x20 || intro == 0x7f || intro >= 0x80 && intro <= 0x9f:
			// other control characters are dropped
		case unicode.Is(unicode.Cf, intro):
			// format characters (bidi, zero-width) are dropped
		default:
			b.WriteRune(intro)
		}
	}
	return b.String()
}

// skipString returns the index just past the terminator of a string
// sequence that starts at i: ST (ESC \ or U+009C), or BEL for OSC. It
// returns len(s) when the sequence is not terminated.
func skipString(s string, i int, bel bool) int {
	for i < len(s) {
		r, n := utf8.DecodeRuneInString(s[i:])
		switch {
		case r == 0x9c:
			return i + n
		case r == 0x07 && bel:
			return i + n
		case r == 0x1b && i+1 < len(s) && s[i+1] == '\\':
			return i + 2
		}
		i += n
	}
	return len(s)
}

// needsClean reports whether s has anything Clean would change.
func needsClean(s string) bool {
	for _, r := range s {
		if r == utf8.RuneError || r < 0x20 && r != '\n' && r != '\t' || r == 0x7f || r >= 0x80 && r <= 0x9f || unicode.Is(unicode.Cf, r) {
			return true
		}
	}
	return false
}

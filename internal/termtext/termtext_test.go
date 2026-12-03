package termtext

import (
	"testing"
	"unicode"
	"unicode/utf8"
)

func TestClean(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"plain", "hello\n\tworld", "hello\n\tworld"},
		{"csi", "a\x1b[31mb", "ab"},
		{"osc", "\x1b]0;title\x07x", "x"},
		{"c1 csi", "a\u009b31mb", "ab"},
		{"bidi override", "evil\u202Etxt.exe", "eviltxt.exe"},
		{"bidi isolate", "a\u2066b\u2069c", "abc"},
		{"zero width", "pa\u200Bss\u200Cw\u200Dord\uFEFF", "password"},
		{"invalid utf8", "a\xffb", "a\uFFFDb"},
		{"accents kept", "ação", "ação"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Clean(tt.in); got != tt.want {
				t.Errorf("Clean(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// From audit run 2 (h-local), extended with format characters.
func FuzzClean(f *testing.F) {
	for _, s := range []string{"a\x1b[31mb", "\x1b]0;x\x07", "\xc2\x9b31m", "\x1bP\x1b\\", "\xff\x1b", "ok\n\t", "a\u202Eb", "\u200B"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		o := Clean(s)
		if !utf8.ValidString(o) {
			t.Fatalf("invalid utf8 %q", o)
		}
		for _, r := range o {
			if r == 0x1b || (r < 0x20 && r != '\n' && r != '\t') || r == 0x7f || (r >= 0x80 && r <= 0x9f) || unicode.Is(unicode.Cf, r) {
				t.Fatalf("bad rune %U in %q from %q", r, o, s)
			}
		}
	})
}

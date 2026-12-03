package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
)

func TestCleanText(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"plain", "hello\n\tworld", "hello\n\tworld"},
		{"unicode", "olá · 世界 ✓", "olá · 世界 ✓"},
		{"apc", "a\x1b_Gx\x1b\\b", "ab"},
		{"dcs", "a\x1bP1;2|payload\x1b\\b\nc", "ab\nc"},
		{"osc bel", "a\x1b]0;title\x07b", "ab"},
		{"osc st", "a\x1b]8;;http://x\x1b\\link\x1b]8;;\x1b\\b", "alinkb"},
		{"csi", "a\x1b[31mred\x1b[0m\x1b[2Jb", "aredb"},
		{"c1 apc", "a\u009fGx\u009cb", "ab"},
		{"c1 csi", "a\u009b2Jb", "ab"},
		{"other c0 c1", "a\rb\x07c\x08d\x7fe\u0085f", "abcdef"},
		{"two-char escape", "a\x1bcb", "ab"},
		{"unterminated", "safe\x1b_Gxxxx", "safe"},
		{"trailing esc", "safe\x1b", "safe"},
		{"invalid utf8", "a\xffb", "a\uFFFDb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cleanText(tt.in); got != tt.want {
				t.Errorf("cleanText(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

// A channel post carrying APC and DCS sequences must not reach the terminal;
// the text around them and its newlines must.
func TestChannelPostEscapesNotRendered(t *testing.T) {
	b := testBus(t)
	text := "before\x1b_Gi=1;AAAA\x1b\\ middle\nnext \x1bP+q544e\x1b\\after"
	if err := b.Post("#frontend", bus.ChannelMsg{From: "moon-a-ui", Kind: bus.KindMessage, Text: text}); err != nil {
		t.Fatal(err)
	}
	m := channelModel(t, b)
	command(m, "/channel #frontend")
	out := m.channelContent(m.channels[0])
	for _, bad := range []string{"\x1b_", "\x1bP", "AAAA", "544e"} {
		if strings.Contains(out, bad) {
			t.Errorf("rendered channel contains %q:\n%q", bad, out)
		}
	}
	if !regexp.MustCompile(`before middle *\nnext after`).MatchString(out) {
		t.Errorf("text or newline lost:\n%q", out)
	}
}

// Model text goes through markdown, which cleans it too.
func TestMarkdownCleansEscapes(t *testing.T) {
	m := channelModel(t, testBus(t))
	got := m.markdown("hi\x1b_Gx\x1b\\\nthere\x1bPq\x1b\\")
	if got != "hi\nthere" {
		t.Errorf("markdown = %q", got)
	}
}

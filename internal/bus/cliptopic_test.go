package bus

import "testing"

// Audit run 2: a proposed group topic is model-written and is shown in the
// TUI and the CLI, so it is cleaned like any other untrusted text.
func TestClipTopicCleans(t *testing.T) {
	tests := []struct{ in, want string }{
		{`  "Fix the build"  `, "Fix the build"},
		{"fix\x1b]0;pwn\x07 it\u202e\nnow", "fix it now"},
		{"a\u200bb", "ab"},
	}
	for _, tt := range tests {
		if got := clipTopic(tt.in); got != tt.want {
			t.Errorf("clipTopic(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

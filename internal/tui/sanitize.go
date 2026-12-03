package tui

import "github.com/atlana-ai-hq/atlana-moons/internal/termtext"

// cleanText makes untrusted text (model replies, channel posts, group
// transcripts, tool output, remote content) safe to write to the terminal;
// see termtext.Clean.
func cleanText(s string) string { return termtext.Clean(s) }

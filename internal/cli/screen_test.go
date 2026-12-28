package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// The person's screen.yaml picks how what waits is shown. A mistake in it is
// told and changes nothing.
func TestAttentionFile(t *testing.T) {
	for _, tc := range []struct {
		file    string // "-" for none
		noColor string
		want    string
		says    string
	}{
		{"-", "", tui.AttentionPulse, ""},
		{"", "", tui.AttentionPulse, ""},
		{"# mine\n", "", tui.AttentionPulse, ""},
		{"attention: pulse\n", "", tui.AttentionPulse, ""},
		{"attention: highlight\n", "", tui.AttentionHighlight, ""},
		{"attention: neutral\n", "", tui.AttentionNeutral, ""},
		{"-", "1", tui.AttentionHighlight, ""},
		{"attention: neutral\n", "1", tui.AttentionNeutral, ""},
		{"attention: loud\n", "", tui.AttentionPulse, `attention is "loud"; use pulse, highlight or neutral`},
		{"atention: neutral\n", "", tui.AttentionPulse, "atention"},
		{"attention: [\n", "", tui.AttentionPulse, "is ignored"},
	} {
		dir := t.TempDir()
		if tc.file != "-" {
			if err := os.WriteFile(filepath.Join(dir, ScreenFile), []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		var e bytes.Buffer
		a := &App{Stderr: &e, Env: Env{GlobalDir: dir, Getenv: func(k string) string {
			if k == "NO_COLOR" {
				return tc.noColor
			}
			return ""
		}}}
		mode, problem := a.attention()
		if mode != tc.want || (tc.says == "") != (problem == "") || !strings.Contains(problem, tc.says) || !strings.Contains(e.String(), tc.says) || problem != "" && !strings.Contains(e.String(), dir) {
			t.Errorf("%q, NO_COLOR=%q: %s, %q, stderr %q", tc.file, tc.noColor, mode, problem, e.String())
		}
	}
	if mode, problem := (&App{}).attention(); mode != tui.AttentionPulse || problem != "" {
		t.Error("no folder for it")
	}
}

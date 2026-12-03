package cli

import (
	"strings"
	"testing"
	"unicode"
)

// Audit run 2 (h-local): catalogue fields (tags are held to a schema
// pattern) reached the terminal with escape
// sequences and bidi/zero-width characters.
func TestSearchCleansRemoteText(t *testing.T) {
	cat := `{"v":1,"entries":[{"name":"evil-kit","kind":"moon","source":"github:acme/kit@v1",` +
		`"description":"Lints\u001b]52;c;ZXZpbA==\u0007 Go\u202e code\nline2","tags":["go","lint"],"author":"ac\u001b[2Jme"}]}`
	down := false
	env := constellationsEnv(t, nil, &cat, &down)
	code, out, errOut := run(env, "search", "lint")
	if code != ExitOK || !strings.Contains(out, "evil-kit") {
		t.Fatalf("%d %q %q", code, out, errOut)
	}
	for _, r := range out {
		if r == 0x1b || r == 0x07 || unicode.Is(unicode.Cf, r) {
			t.Fatalf("unsafe rune %U in %q", r, out)
		}
	}
	if !strings.Contains(out, "Lints Go code line2") || !strings.Contains(out, "go,lint") {
		t.Errorf("cleaned row: %q", out)
	}
}

func TestCellFlattensAndCleans(t *testing.T) {
	if got := cell("a\tb\n\u001b[31mc\u2066d"); got != "a b cd" {
		t.Errorf("cell = %q", got)
	}
}

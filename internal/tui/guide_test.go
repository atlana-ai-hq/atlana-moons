package tui

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// The Mission Control guides name views and buttons as the app does, list the
// same keys, and link only to files that exist.
func TestMissionGuides(t *testing.T) {
	names := []string{"Next decision", "Back", "Approve", "Reject", "Check again", "Next file", "Open the chat",
		"Activity", "Full report", "Fleet", "Mission", "Communications", "Evidence and safety", "Alerts"}
	link := regexp.MustCompile(`\]\(([^)#:]+)\)`)
	key := regexp.MustCompile("(?m)^\\| (`.*?|[A-Z↑].*?) \\|")
	var keys [2][]string
	for i, g := range []struct {
		file string
		lang i18n.Lang
	}{{"mission-control.md", i18n.English}, {"mission-control.pt-BR.md", i18n.Portuguese}} {
		b, err := os.ReadFile("../../docs/" + g.file)
		if err != nil {
			t.Fatal(err)
		}
		text := string(b)
		func() {
			i18n.Set(g.lang)
			defer i18n.Set(i18n.English)
			for _, n := range names {
				if !strings.Contains(text, i18n.T(n)) {
					t.Errorf("%s doesn't name %q", g.file, i18n.T(n))
				}
			}
		}()
		for _, m := range link.FindAllStringSubmatch(text, -1) {
			if _, err := os.Stat("../../docs/" + m[1]); err != nil {
				t.Errorf("%s: %v", g.file, err)
			}
		}
		for _, m := range key.FindAllStringSubmatch(text, -1) {
			keys[i] = append(keys[i], m[1])
		}
	}
	if len(keys[0]) != 11 || strings.Join(keys[0][1:], " ") != strings.Join(keys[1][1:], " ") {
		t.Errorf("keys %q and %q", keys[0], keys[1])
	}
}

package moonspec

import (
	"strings"
	"testing"
)

// US-42: one orchestrator per project, on a provider whose model calls tools.
func TestOrchestrators(t *testing.T) {
	dir, global := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{
		"moons/a/moon.yaml": moon("moon-a", "role: orchestrator\n"),
		"moons/b/moon.yaml": moon("moon-b", "role: orchestrator\n"),
		"moons/w/moon.yaml": moon("moon-w", ""),
	})
	write(t, global, map[string]string{"moons/c/moon.yaml": moon("moon-c", "role: orchestrator\n")})
	res := load(t, Root{global, SourceGlobal}, Root{dir, SourceProject})
	valid := map[string]bool{}
	for _, l := range res.Moons {
		valid[l.Moon.Name] = l.Valid
	}
	if !valid["moon-a"] || valid["moon-b"] || valid["moon-c"] || !valid["moon-w"] {
		t.Fatalf("valid %v", valid)
	}
	var codes []string
	for _, is := range res.Issues {
		codes = append(codes, is.Code)
		if !strings.Contains(is.Message, "moon-a is it") {
			t.Errorf("message %q", is.Message)
		}
	}
	if len(codes) != 2 || codes[0] != CodeOrchestratorExists || codes[1] != CodeOrchestratorExists {
		t.Errorf("issues %+v", res.Issues)
	}
}

func TestOrchestratorNeedsTools(t *testing.T) {
	for _, c := range []struct {
		name, extra string
		ok          bool
	}{
		{"claude subscription", "", true},
		{"codex", "", true},
		{"local", "", true},
		{"claude api key", "auth: api_key\n", false},
		{"grok", "", false},
		{"gemini", "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			y := moon("moon-a", "role: orchestrator\n"+c.extra)
			switch c.name {
			case "codex":
				y = strings.Replace(y, "provider: claude", "provider: openai", 1)
			case "local":
				y = strings.Replace(y, "provider: claude", "provider: local\nendpoint: http://localhost:11434", 1)
			case "grok":
				y = strings.Replace(y, "provider: claude", "provider: grok", 1)
			case "gemini":
				y = strings.Replace(y, "provider: claude", "provider: gemini", 1)
			}
			res := loadOne(t, y)
			if c.ok {
				if !res.OK() || !res.Moons[0].Valid {
					t.Fatalf("issues %+v", res.Issues)
				}
				return
			}
			if len(res.Issues) != 1 || res.Issues[0].Code != CodeOrchestratorToolsNeeded || res.Moons[0].Valid {
				t.Fatalf("issues %+v", res.Issues)
			}
			if !strings.Contains(res.Issues[0].Message, "claude, openai") {
				t.Errorf("message %q", res.Issues[0].Message)
			}
		})
	}
}

// A chat-only orchestrator doesn't count: the next one by name is kept.
func TestOrchestratorChatOnlyDoesntCount(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"moons/a/moon.yaml": strings.Replace(moon("moon-a", "role: orchestrator\n"), "provider: claude", "provider: grok", 1),
		"moons/b/moon.yaml": moon("moon-b", "role: orchestrator\n"),
	})
	res := load(t, Root{dir, SourceProject})
	if len(res.Issues) != 1 || res.Issues[0].Code != CodeOrchestratorToolsNeeded || !res.Moons[1].Valid {
		t.Fatalf("issues %+v moons %+v", res.Issues, res.Moons)
	}
}

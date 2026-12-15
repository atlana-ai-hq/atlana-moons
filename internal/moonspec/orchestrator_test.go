package moonspec

import (
	"strings"
	"testing"
)

// US-52: a project may have several orchestrators, global and project ones.
func TestOrchestrators(t *testing.T) {
	dir, global := t.TempDir(), t.TempDir()
	write(t, dir, map[string]string{
		"moons/a/moon.yaml": moon("moon-a", "role: orchestrator\n"),
		"moons/b/moon.yaml": moon("moon-b", "role: orchestrator\n"),
		"moons/w/moon.yaml": moon("moon-w", ""),
	})
	write(t, global, map[string]string{"moons/c/moon.yaml": moon("moon-c", "role: orchestrator\n")})
	res := load(t, Root{global, SourceGlobal}, Root{dir, SourceProject})
	if !res.OK() {
		t.Fatalf("issues %+v", res.Issues)
	}
	if got := strings.Join(res.Orchestrators(), ","); got != "moon-a,moon-b,moon-c" {
		t.Errorf("orchestrators %s", got)
	}
}

// orchestrator.default must name a valid orchestrator; a project's
// replaces a global one (US-52).
func TestOrchestratorDefault(t *testing.T) {
	for _, c := range []struct {
		name, global, project, want, code string
	}{
		{"none", "", "", "", ""},
		{"good", "", "moon-b", "moon-b", ""},
		{"project over global", "moon-a", "moon-b", "moon-b", ""},
		{"global only", "moon-a", "", "moon-a", ""},
		{"a worker", "", "moon-w", "", CodeUnknownOrchestrator},
		{"missing", "", "moon-x", "", CodeUnknownOrchestrator},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, global := t.TempDir(), t.TempDir()
			files := map[string]string{
				"moons/a/moon.yaml": moon("moon-a", "role: orchestrator\n"),
				"moons/b/moon.yaml": moon("moon-b", "role: orchestrator\n"),
				"moons/w/moon.yaml": moon("moon-w", "role: worker\n"),
			}
			if c.project != "" {
				files["moons.yaml"] = "orchestrator:\n  default: " + c.project + "\n"
			}
			write(t, dir, files)
			if c.global != "" {
				write(t, global, map[string]string{"moons.yaml": "orchestrator:\n  default: " + c.global + "\n"})
			}
			res := load(t, Root{global, SourceGlobal}, Root{dir, SourceProject})
			if res.Settings.Orchestrator.Default != c.want {
				t.Errorf("default %q, want %q", res.Settings.Orchestrator.Default, c.want)
			}
			var codes []string
			for _, is := range res.Issues {
				codes = append(codes, is.Code)
			}
			if got := strings.Join(codes, ","); got != c.code {
				t.Errorf("issues %+v", res.Issues)
			}
		})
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

// A chat-only orchestrator is refused; the others are kept.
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

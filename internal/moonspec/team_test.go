package moonspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTeam(t *testing.T, body string) string {
	t.Helper()
	f := filepath.Join(t.TempDir(), "team.yaml")
	if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return f
}

const teamHead = "apiVersion: moons/v1\n"

func TestLoadTeamExample(t *testing.T) {
	team, issues := LoadTeam(filepath.Join("..", "..", "examples", "team.yaml"))
	if len(issues) > 0 {
		t.Fatalf("issues: %v", issues)
	}
	if len(team.Moons) != 4 || team.Orchestrator.Default != "lead" || team.Moons[1].Access != "write" {
		t.Fatalf("team: %+v", team)
	}
}

func TestLoadTeamRefusals(t *testing.T) {
	moon := func(extra string) string {
		return "  - name: m1\n    provider: claude\n    purpose: p\n    tasks: [t]\n" + extra
	}
	cases := map[string]struct{ body, field string }{
		"bad role":        {teamHead + "moons:\n" + moon("    role: boss\n"), "moons.0.role"},
		"no provider":     {teamHead + "moons:\n  - name: m1\n    purpose: p\n    tasks: [t]\n", "moons.0"},
		"unknown field":   {teamHead + "colour: red\nmoons:\n" + moon(""), ""},
		"no moons":        {teamHead + "moons: []\n", "moons"},
		"twice":           {teamHead + "moons:\n" + moon("") + moon(""), "moons.1.name"},
		"default worker":  {teamHead + "orchestrator: {default: m1}\nmoons:\n" + moon("    role: worker\n"), "orchestrator.default"},
		"default missing": {teamHead + "orchestrator: {default: nope}\nmoons:\n" + moon(""), "orchestrator.default"},
		"channel":         {teamHead + "moons:\n" + moon("    channels: [\"#x\"]\n"), "moons.0.channels.0"},
		"local endpoint":  {teamHead + "moons:\n  - name: m1\n    provider: local\n    purpose: p\n    tasks: [t]\n", "moons.0.endpoint"},
		"two, no default": {teamHead + "moons:\n" + moon("    role: orchestrator\n") + strings.Replace(moon("    role: orchestrator\n"), "m1", "m2", 1), "orchestrator.default"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			team, issues := LoadTeam(writeTeam(t, c.body))
			if team != nil || len(issues) == 0 {
				t.Fatalf("loaded: %+v", team)
			}
			found := false
			for _, is := range issues {
				if is.Code != CodeTeamInvalid {
					t.Errorf("code %q", is.Code)
				}
				if is.Field == c.field {
					found = true
				}
			}
			if !found {
				t.Errorf("no issue on %q: %v", c.field, issues)
			}
		})
	}
}

// The skill's reference spec is the example, and loads.
func TestSkillReferenceTeam(t *testing.T) {
	ref, _ := os.ReadFile(filepath.Join("..", "..", "packs", "moons-setup", "skills", "moons-setup", "references", "team.yaml"))
	ex, _ := os.ReadFile(filepath.Join("..", "..", "examples", "team.yaml"))
	if len(ref) == 0 || string(ref) != string(ex) {
		t.Fatal("packs/moons-setup/…/references/team.yaml must match examples/team.yaml")
	}
}

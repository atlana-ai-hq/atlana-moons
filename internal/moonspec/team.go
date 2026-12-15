package moonspec

import (
	"bytes"
	"fmt"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec/schema"
)

// CodeTeamInvalid marks a team spec that `moons init` can't use (US-53).
const CodeTeamInvalid = "team_invalid"

// Team is a team spec: one file that describes a whole project's moons, for
// `moons init --team` (US-53). Agents write it; init turns it into moons.yaml
// and one moon.yaml per moon.
type Team struct {
	APIVersion   string               `yaml:"apiVersion" json:"apiVersion"`
	Kind         string               `yaml:"kind" json:"kind,omitempty"`
	Plan         string               `yaml:"plan" json:"plan,omitempty"`
	Orchestrator OrchestratorSettings `yaml:"orchestrator" json:"orchestrator,omitempty"`
	Channels     []Channel            `yaml:"channels" json:"channels,omitempty"`
	Moons        []TeamMoon           `yaml:"moons" json:"moons"`
}

// TeamMoon is one moon of a team: the same fields as `moons new`'s flags.
type TeamMoon struct {
	Name      string   `yaml:"name" json:"name"`
	Provider  string   `yaml:"provider" json:"provider"`
	Auth      string   `yaml:"auth" json:"auth,omitempty"`
	Endpoint  string   `yaml:"endpoint" json:"endpoint,omitempty"`
	Model     string   `yaml:"model" json:"model,omitempty"`
	Role      string   `yaml:"role" json:"role,omitempty"`
	Access    string   `yaml:"access" json:"access,omitempty"`
	Purpose   string   `yaml:"purpose" json:"purpose"`
	Tasks     []string `yaml:"tasks" json:"tasks"`
	Channels  []string `yaml:"channels" json:"channels,omitempty"`
	Budget    int      `yaml:"budget" json:"budget,omitempty"`
	MaxTokens int      `yaml:"max_tokens" json:"max_tokens,omitempty"`
}

var (
	teamOnce sync.Once
	teamSch  *jsonschema.Schema
	teamErr  error
)

func teamSchema() (*jsonschema.Schema, error) {
	teamOnce.Do(func() {
		c := jsonschema.NewCompiler()
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema.Team))
		if err != nil {
			teamErr = err
			return
		}
		if teamErr = c.AddResource("team.schema.json", doc); teamErr != nil {
			return
		}
		teamSch, teamErr = c.Compile("team.schema.json")
	})
	return teamSch, teamErr
}

// LoadTeam reads and checks the team spec in file. Every issue it returns
// has the code team_invalid; a team with no issues is safe to hand to init.
func LoadTeam(file string) (*Team, []Issue) {
	sch, err := teamSchema()
	if err != nil {
		return nil, []Issue{{File: file, Code: CodeTeamInvalid, Message: err.Error()}}
	}
	res := &Result{}
	var t Team
	ok := decode(file, sch, &t, res)
	if ok {
		checkTeam(file, &t, res)
	}
	for i := range res.Issues {
		res.Issues[i].Code = CodeTeamInvalid
	}
	if len(res.Issues) > 0 {
		return nil, res.Issues
	}
	return &t, nil
}

// checkTeam is what the schema can't say: unique names, declared channels,
// and a default that is an orchestrator of the team.
func checkTeam(file string, t *Team, res *Result) {
	seen := map[string]bool{}
	declared := map[string]bool{}
	for _, c := range t.Channels {
		declared[c.Name] = true
	}
	orchestrators := 0
	for i, m := range t.Moons {
		field := fmt.Sprintf("moons.%d", i)
		if seen[m.Name] {
			res.add(file, field+".name", i18n.Sprintf("%s appears twice", m.Name))
		}
		seen[m.Name] = true
		if Role(m.Role) == RoleOrchestrator {
			orchestrators++
		}
		if m.Provider == "local" && strings.TrimSpace(m.Endpoint) == "" {
			res.add(file, field+".endpoint", i18n.T("a local moon needs an endpoint"))
		}
		if m.Provider != "local" && m.Endpoint != "" {
			res.add(file, field+".endpoint", i18n.T("endpoint is only for provider local"))
		}
		for j, c := range m.Channels {
			if !declared[c] {
				res.add(file, fmt.Sprintf("%s.channels.%d", field, j), i18n.Sprintf("channel %s isn't declared in the team's channels", c))
			}
		}
	}
	if d := t.Orchestrator.Default; d != "" {
		found := false
		for _, m := range t.Moons {
			if m.Name == d && Role(m.Role) == RoleOrchestrator {
				found = true
			}
		}
		if !found {
			res.add(file, "orchestrator.default", i18n.Sprintf("%s isn't an orchestrator of this team", d))
		}
	} else if orchestrators > 1 {
		res.add(file, "orchestrator.default", i18n.T("name the default orchestrator when the team has more than one"))
	}
}

package moonspec

import (
	"bytes"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec/schema"
)

// CodeGoalInvalid is a goal file that can't be used.
const CodeGoalInvalid = "workspace_goal_invalid"

// WorkspaceGoal is a goal across the repositories of a workspace (US-56, ADR
// 0015), as a person writes it.
type WorkspaceGoal struct {
	APIVersion string              `yaml:"apiVersion"`
	Kind       string              `yaml:"kind"`
	Title      string              `yaml:"title"`
	Budget     any                 `yaml:"budget"` // as /goal --budget takes it: 300k or 300000
	Steps      map[string]GoalStep `yaml:"steps"`
}

// GoalStep is one step: a task of one moon in one project.
type GoalStep struct {
	Moon   string     `yaml:"moon"` // project/moon
	Prompt string     `yaml:"prompt"`
	Needs  []GoalNeed `yaml:"needs"`
}

// GoalNeed is a step that must be merged first and, with Tag, released.
type GoalNeed struct {
	Step string `yaml:"step" json:"step"`
	Tag  string `yaml:"tag" json:"tag,omitempty"`
}

// UnmarshalYAML accepts a step's name alone.
func (n *GoalNeed) UnmarshalYAML(y *yaml.Node) error {
	if y.Kind == yaml.ScalarNode {
		return y.Decode(&n.Step)
	}
	type plain GoalNeed
	return y.Decode((*plain)(n))
}

var workspaceGoalSchema = sync.OnceValues(func() (*jsonschema.Schema, error) {
	c := jsonschema.NewCompiler()
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema.WorkspaceGoal))
	if err != nil {
		return nil, err
	}
	if err := c.AddResource("workspacegoal.schema.json", doc); err != nil {
		return nil, err
	}
	return c.Compile("workspacegoal.schema.json")
})

const (
	maxGoalFile   = 1 << 20
	maxStepPrompt = 16 << 10 // it leaves room for what the steps before it did
)

// LoadWorkspaceGoal reads a goal file and checks what it says about itself.
// order lists the steps so that each comes after those it needs. Whether the
// projects and moons exist is for the caller to check.
func LoadWorkspaceGoal(file string) (g *WorkspaceGoal, order []string, issues []Issue) {
	bad := func(field, msg string) {
		issues = append(issues, Issue{File: file, Field: field, Code: CodeGoalInvalid, Message: msg})
	}
	fi, err := os.Stat(file)
	if err != nil {
		bad("", i18n.Sprintf("can't read: %v", err))
		return nil, nil, issues
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxGoalFile {
		bad("", i18n.T("the goal file must be a plain file of at most 1 MiB"))
		return nil, nil, issues
	}
	sch, err := workspaceGoalSchema()
	if err != nil {
		bad("", err.Error())
		return nil, nil, issues
	}
	res := &Result{}
	g = &WorkspaceGoal{}
	if !decode(file, sch, g, res) {
		for i := range res.Issues {
			res.Issues[i].Code = CodeGoalInvalid
		}
		return nil, nil, res.Issues
	}
	names := slices.Sorted(maps.Keys(g.Steps))
	for _, name := range names {
		s, field := g.Steps[name], "steps."+name
		if strings.TrimSpace(s.Prompt) == "" {
			bad(field+".prompt", i18n.T("the prompt is empty"))
		}
		if len(s.Prompt) > maxStepPrompt {
			bad(field+".prompt", i18n.Sprintf("the prompt is longer than %d KiB", maxStepPrompt>>10))
		}
		seen := map[string]bool{}
		for i, n := range s.Needs {
			at := fmt.Sprintf("%s.needs.%d", field, i)
			if _, ok := g.Steps[n.Step]; !ok {
				bad(at, i18n.Sprintf("there is no step %q in this goal", n.Step))
			}
			if seen[n.Step] {
				bad(at, i18n.Sprintf("it names %s twice", n.Step))
			}
			seen[n.Step] = true
		}
	}
	if len(issues) > 0 {
		return nil, nil, issues
	}
	placed := map[string]bool{}
	for len(order) < len(names) {
		before := len(order)
		for _, name := range names {
			if !placed[name] && !slices.ContainsFunc(g.Steps[name].Needs, func(n GoalNeed) bool { return !placed[n.Step] }) {
				order = append(order, name)
				placed[name] = true
			}
		}
		if len(order) == before {
			var stuck []string
			for _, name := range names {
				if !placed[name] {
					stuck = append(stuck, name)
				}
			}
			bad("steps", i18n.Sprintf("these steps wait for each other in a circle, or for one that does: %s", strings.Join(stuck, ", ")))
			return nil, nil, issues
		}
	}
	return g, order, nil
}

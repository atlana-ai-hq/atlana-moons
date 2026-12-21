package moonspec

// Deterministic-first US-4: a workflow is a small, bounded graph of steps in
// .moons/workflows/<name>.yaml. Operations run without a model, tasks are
// delegated as usual, and gates wait for a person.

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec/schema"
)

// CodeWorkflowInvalid is the code of every issue in a workflow file.
const CodeWorkflowInvalid = "workflow_invalid"

// Workflow is one workflow file.
type Workflow struct {
	APIVersion  string         `yaml:"apiVersion" json:"apiVersion"`
	Kind        string         `yaml:"kind" json:"kind"`
	Name        string         `yaml:"name" json:"name"`
	Description string         `yaml:"description" json:"description,omitempty"`
	MaxParallel int            `yaml:"max_parallel" json:"max_parallel,omitempty"`
	Steps       []WorkflowStep `yaml:"steps" json:"steps"`
}

// WorkflowStep is one step: exactly one of Op, Task and Gate is set.
type WorkflowStep struct {
	ID      string         `yaml:"id" json:"id"`
	Needs   []string       `yaml:"needs" json:"needs,omitempty"`
	Op      string         `yaml:"op" json:"op,omitempty"`
	Input   map[string]any `yaml:"input" json:"input,omitempty"`
	Allow   []string       `yaml:"allow" json:"allow,omitempty"`
	Task    string         `yaml:"task" json:"task,omitempty"`
	Prompt  string         `yaml:"prompt" json:"prompt,omitempty"`
	Budget  int            `yaml:"budget" json:"budget,omitempty"`
	Gate    string         `yaml:"gate" json:"gate,omitempty"`
	Require []string       `yaml:"require" json:"require,omitempty"`
	Retries int            `yaml:"retries" json:"retries,omitempty"`
}

// Kind of a step: "op", "task" or "gate".
func (s WorkflowStep) Kind() string {
	switch {
	case s.Op != "":
		return "op"
	case s.Task != "":
		return "task"
	}
	return "gate"
}

// InputJSON is the step's input as JSON, "{}" when there is none.
func (s WorkflowStep) InputJSON() []byte {
	if len(s.Input) == 0 {
		return []byte("{}")
	}
	b, _ := json.Marshal(s.Input)
	return b
}

// Parallel is how many steps may run at once.
func (w *Workflow) Parallel() int { return max(1, w.MaxParallel) }

// Digest identifies this exact definition: a run keeps the one it started
// with.
func (w *Workflow) Digest() string {
	b, _ := json.Marshal(w)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

var (
	flowOnce sync.Once
	flowSch  *jsonschema.Schema
	flowErr  error
)

func workflowSchema() (*jsonschema.Schema, error) {
	flowOnce.Do(func() {
		c := jsonschema.NewCompiler()
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schema.Workflow))
		if err != nil {
			flowErr = err
			return
		}
		if flowErr = c.AddResource("workflow.schema.json", doc); flowErr != nil {
			return
		}
		flowSch, flowErr = c.Compile("workflow.schema.json")
	})
	return flowSch, flowErr
}

// WorkflowsDir is where a project keeps its workflows.
func WorkflowsDir(projectRoot string) string {
	return filepath.Join(projectRoot, ".moons", "workflows")
}

// LoadWorkflow reads and checks one workflow file.
func LoadWorkflow(file string) (*Workflow, []Issue) {
	sch, err := workflowSchema()
	if err != nil {
		return nil, []Issue{{File: file, Code: CodeWorkflowInvalid, Message: err.Error()}}
	}
	res := &Result{}
	var w Workflow
	if decode(file, sch, &w, res) {
		CheckWorkflow(file, &w, res)
	}
	for i := range res.Issues {
		res.Issues[i].Code = CodeWorkflowInvalid
	}
	if len(res.Issues) > 0 {
		return nil, res.Issues
	}
	return &w, nil
}

// LoadWorkflows reads every .yaml file in the project's workflows folder,
// by name. A file whose name isn't the workflow's is an issue.
func LoadWorkflows(projectRoot string) (map[string]*Workflow, []Issue) {
	dir := WorkflowsDir(projectRoot)
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return map[string]*Workflow{}, nil
	}
	if err != nil {
		return nil, []Issue{{File: dir, Code: CodeWorkflowInvalid, Message: err.Error()}}
	}
	out := map[string]*Workflow{}
	var issues []Issue
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok || !e.Type().IsRegular() {
			continue
		}
		file := filepath.Join(dir, e.Name())
		w, is := LoadWorkflow(file)
		issues = append(issues, is...)
		if w == nil {
			continue
		}
		if w.Name != name {
			issues = append(issues, Issue{File: file, Field: "name", Code: CodeWorkflowInvalid, Message: i18n.Sprintf("the file is %s.yaml but the workflow is %s", name, w.Name)})
			continue
		}
		out[name] = w
	}
	return out, issues
}

// CheckWorkflow is what the schema can't say: one kind per step, unique
// ids, known needs, no cycle, and gates that require earlier operations.
func CheckWorkflow(file string, w *Workflow, res *Result) {
	ids := map[string]int{}
	for i, s := range w.Steps {
		field := fmt.Sprintf("steps.%d", i)
		if _, dup := ids[s.ID]; dup {
			res.add(file, field+".id", i18n.Sprintf("%s appears twice", s.ID))
		}
		ids[s.ID] = i
		n := 0
		for _, set := range []bool{s.Op != "", s.Task != "", s.Gate != ""} {
			if set {
				n++
			}
		}
		if n != 1 {
			res.add(file, field, i18n.T("a step is exactly one of op, task or gate"))
			continue
		}
		kind := s.Kind()
		if kind != "op" && (len(s.Input) > 0 || len(s.Allow) > 0) {
			res.add(file, field, i18n.T("input and allow are only for an op step"))
		}
		if kind == "task" && strings.TrimSpace(s.Prompt) == "" {
			res.add(file, field+".prompt", i18n.T("a task step needs a prompt"))
		}
		if kind != "task" && (s.Prompt != "" || s.Budget > 0) {
			res.add(file, field, i18n.T("prompt and budget are only for a task step"))
		}
		if kind != "gate" && len(s.Require) > 0 {
			res.add(file, field+".require", i18n.T("require is only for a gate"))
		}
		if kind == "gate" && s.Retries > 0 {
			res.add(file, field+".retries", i18n.T("a gate isn't retried: a person answers it"))
		}
	}
	for i, s := range w.Steps {
		for j, n := range s.Needs {
			if _, ok := ids[n]; !ok || n == s.ID {
				res.add(file, fmt.Sprintf("steps.%d.needs.%d", i, j), i18n.Sprintf("%s isn't another step of this workflow", n))
			}
		}
	}
	if len(res.Issues) > 0 {
		return
	}
	if cycle := workflowCycle(w); cycle != nil {
		res.add(file, "steps", i18n.Sprintf("the steps' needs go in a circle: %s", strings.Join(cycle, " → ")))
		return
	}
	for i, s := range w.Steps {
		before := w.Ancestors(s.ID)
		for j, r := range s.Require {
			k, ok := ids[r]
			if !ok || w.Steps[k].Kind() != "op" || !before[r] {
				res.add(file, fmt.Sprintf("steps.%d.require.%d", i, j), i18n.Sprintf("%s isn't an op step this gate needs", r))
			}
		}
	}
}

// Ancestors are the steps id needs, directly or not.
func (w *Workflow) Ancestors(id string) map[string]bool {
	needs := map[string][]string{}
	for _, s := range w.Steps {
		needs[s.ID] = s.Needs
	}
	out := map[string]bool{}
	var walk func(string)
	walk = func(id string) {
		for _, n := range needs[id] {
			if !out[n] {
				out[n] = true
				walk(n)
			}
		}
	}
	walk(id)
	return out
}

// workflowCycle returns the steps of a cycle, nil when there is none.
func workflowCycle(w *Workflow) []string {
	needs := map[string][]string{}
	var ids []string
	for _, s := range w.Steps {
		needs[s.ID] = slices.Clone(s.Needs)
		sort.Strings(needs[s.ID])
		ids = append(ids, s.ID)
	}
	const (
		unseen = iota
		open
		closed
	)
	state := map[string]int{}
	var path []string
	var visit func(string) []string
	visit = func(id string) []string {
		state[id] = open
		path = append(path, id)
		for _, n := range needs[id] {
			switch state[n] {
			case open:
				i := slices.Index(path, n)
				return append(slices.Clone(path[i:]), n)
			case unseen:
				if c := visit(n); c != nil {
					return c
				}
			}
		}
		path = path[:len(path)-1]
		state[id] = closed
		return nil
	}
	for _, id := range ids {
		if state[id] == unseen {
			if c := visit(id); c != nil {
				return c
			}
		}
	}
	return nil
}

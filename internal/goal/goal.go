// Package goal stores the orchestrator's goals (US-42): the user's request
// and the plan the user approved, in .moons/state/goals/<id>/goal.json.
// Only an approved plan is stored.
package goal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

// Status is a goal's status.
type Status string

// Goal statuses.
const (
	Proposed Status = "proposed"
	Running  Status = "running"
	Done     Status = "done"
	Stopped  Status = "stopped"
)

// StepStatus is a step's status.
type StepStatus string

// Step statuses.
const (
	Planned   StepStatus = "planned"
	Delegated StepStatus = "delegated"
	StepDone  StepStatus = "done"
	Skipped   StepStatus = "skipped"
)

// Step is one numbered step of a plan.
type Step struct {
	N        int        `json:"n"`
	Title    string     `json:"title"`
	Template string     `json:"template"`
	Prompt   string     `json:"prompt"`
	Status   StepStatus `json:"status,omitempty"`
	TaskID   string     `json:"task_id,omitempty"`
	GoalID   string     `json:"goal_id,omitempty"`  // its sub-goal, when the template is an orchestrator (US-52)
	Failures int        `json:"failures,omitempty"` // rejected or failed (US-43); 2 stop the goal
}

// Goal is goal.json.
type Goal struct {
	V            int    `json:"v"`
	ID           string `json:"id"`
	Orchestrator string `json:"orchestrator"`
	Request      string `json:"request"`
	Steps        []Step `json:"steps"`
	ApproveRest  bool   `json:"approve_rest,omitempty"`
	Status       Status `json:"status"`
	// Budget is the most tokens the goal's tasks may use together (US-49);
	// 0 means none. Spent is each task's tokens so far.
	Budget     int            `json:"budget,omitempty"`
	Spent      map[string]int `json:"spent,omitempty"`
	StopReason string         `json:"stop_reason,omitempty"` // "budget", "parent", "restart", or "" after failures
	// Parent is the step of another orchestrator's goal this sub-goal is
	// (US-52); nil for the user's goal. Children are its own sub-goals.
	Parent   *Ref     `json:"parent,omitempty"`
	Children []string `json:"children,omitempty"`
}

// Ref is a step of a goal.
type Ref struct {
	Goal string `json:"goal_id"`
	Step int    `json:"step"`
	// Workspace says that Goal is a goal across repositories (US-57). It isn't
	// in this project, and the person confirmed its steps.
	Workspace bool `json:"workspace,omitempty"`
}

// Stop reasons: the goal's budget, its parent goal stopped (US-52), or moons
// stopped while it did a step of a goal across repositories (US-57).
const (
	StopBudget  = "budget"
	StopParent  = "parent"
	StopRestart = "restart"
)

// Used is the tokens the goal's tasks used together.
func (g Goal) Used() int {
	n := 0
	for _, t := range g.Spent {
		n += t
	}
	return n
}

// OverBudget reports whether the goal used all of its budget.
func (g Goal) OverBudget() bool { return g.Budget > 0 && g.Used() >= g.Budget }

// ParseTokens reads a token count as people write it: 200000, 200k, 1.5M.
func ParseTokens(s string) (int, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	mult := 1.0
	switch {
	case strings.HasSuffix(t, "k"):
		mult, t = 1e3, strings.TrimSuffix(t, "k")
	case strings.HasSuffix(t, "m"):
		mult, t = 1e6, strings.TrimSuffix(t, "m")
	}
	f, err := strconv.ParseFloat(t, 64)
	if err != nil || f <= 0 || f*mult < 1000 || f*mult > 1e12 || (mult == 1 && f != float64(int(f))) {
		return 0, i18n.Errorf("%q isn't a token count: write one like 200000, 200k or 1.5M (at least 1000)", s)
	}
	return int(f * mult), nil
}

// FormatTokens writes n as people read it: 1.5M, 200k, 900.
func FormatTokens(n int) string {
	switch {
	case n >= 1e6:
		return strings.TrimSuffix(strings.TrimSuffix(fmt.Sprintf("%.2f", float64(n)/1e6), "0"), ".0") + "M"
	case n >= 1e3:
		return strings.TrimSuffix(fmt.Sprintf("%.1f", float64(n)/1e3), ".0") + "k"
	}
	return strconv.Itoa(n)
}

// MaxRequest bounds the request kept in goal.json.
const MaxRequest = 32 << 10

// MaxSteps is the most steps a plan may have.
const MaxSteps = orchmcp.MaxSteps

// Error codes the model gets back.
const (
	CodeInvalidPlan = "invalid_plan"
	CodeUnknownMoon = "unknown_moon"
)

// Error is a plan the orchestrator must fix.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Check numbers steps from 1 and checks them: 1–30 steps, each with a
// title, a prompt, and a template known says may run it (nil: any).
func Check(steps []Step, known func(name string) error) ([]Step, error) {
	if len(steps) == 0 || len(steps) > MaxSteps {
		return nil, &Error{CodeInvalidPlan, i18n.Sprintf("a plan has 1 to %d steps, not %d", MaxSteps, len(steps))}
	}
	out := make([]Step, len(steps))
	for i, s := range steps {
		s.N, s.Status, s.TaskID, s.Failures = i+1, Planned, "", 0
		s, err := CheckStep(s, known)
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

// CheckStep checks one step, numbered as it is, and trims it.
func CheckStep(s Step, known func(name string) error) (Step, error) {
	s.Title, s.Template, s.Prompt = strings.TrimSpace(s.Title), strings.TrimPrefix(strings.TrimSpace(s.Template), "@"), strings.TrimSpace(s.Prompt)
	switch {
	case s.Title == "":
		return s, &Error{CodeInvalidPlan, i18n.Sprintf("step %d has no title", s.N)}
	case s.Prompt == "":
		return s, &Error{CodeInvalidPlan, i18n.Sprintf("step %d has no prompt", s.N)}
	case s.Template == "":
		return s, &Error{CodeInvalidPlan, i18n.Sprintf("step %d names no template", s.N)}
	}
	if known != nil {
		if err := known(s.Template); err != nil {
			return s, &Error{CodeUnknownMoon, i18n.Sprintf("step %d: %v", s.N, err)}
		}
	}
	return s, nil
}

// Store keeps goals in Dir/goals (Dir is the project's .moons/state).
type Store struct{ Dir string }

var validID = regexp.MustCompile(`^g_[0-9a-f]{12}$`)

// NewID makes a goal id: g_ and 12 hex digits.
func NewID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "g_" + hex.EncodeToString(b[:])
}

func (s Store) path(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", fmt.Errorf("invalid goal id %q", id)
	}
	return filepath.Join(s.Dir, "goals", id, "goal.json"), nil
}

// Save writes g, 0600 in a 0700 folder.
func (s Store) Save(g Goal) error {
	p, err := s.path(g.ID)
	if err != nil {
		return err
	}
	g.V = 1
	if len(g.Request) > MaxRequest {
		g.Request = g.Request[:MaxRequest]
	}
	b, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// Get reads goal id.
func (s Store) Get(id string) (Goal, error) {
	p, err := s.path(id)
	if err != nil {
		return Goal{}, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return Goal{}, err
	}
	var g Goal
	return g, json.Unmarshal(b, &g)
}

// List reads every goal, by id.
func (s Store) List() ([]Goal, error) {
	entries, err := os.ReadDir(filepath.Join(s.Dir, "goals"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Goal
	for _, e := range entries {
		if !e.IsDir() || !validID.MatchString(e.Name()) {
			continue
		}
		g, err := s.Get(e.Name())
		if err != nil {
			return out, err
		}
		out = append(out, g)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

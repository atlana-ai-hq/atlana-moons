package workspace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// GoalStatus is where a goal stands. What a step does is never stored: it is
// read from its task and its repository each time.
type GoalStatus string

// Goal statuses.
const (
	GoalRunning   GoalStatus = "running"
	GoalDone      GoalStatus = "done"
	GoalCancelled GoalStatus = "cancelled"
)

// Goal is one goal across repositories (US-56, ADR 0015): what the person
// confirmed, and which task does each step.
type Goal struct {
	V      int        `json:"v"`
	ID     string     `json:"id"`
	Title  string     `json:"title"`
	Budget int        `json:"budget,omitempty"` // tokens; 0 is none
	Status GoalStatus `json:"status"`
	Steps  []GoalStep `json:"steps"` // each after those it needs
	// Repositories are the repository IDs its projects had at the start.
	Repositories map[string]string `json:"repositories"`
	// Spent is what each of its tasks used, kept when a task is discarded.
	Spent     map[string]int `json:"spent,omitempty"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
}

// GoalStep is one step and the task that does it.
type GoalStep struct {
	Name    string              `json:"name"`
	Project string              `json:"project"`
	Moon    string              `json:"moon"`
	Prompt  string              `json:"prompt"`
	Needs   []moonspec.GoalNeed `json:"needs,omitempty"`
	// Task is written before its project is asked to start it, so a crash
	// can't start the step twice. Started says that the project did.
	Task    string `json:"task,omitempty"`
	Started bool   `json:"started,omitempty"`
	// Lead says that Moon is an orchestrator (US-57): Task is then the ID of a
	// goal in its project, and Merges are all that goal merged.
	Lead   bool        `json:"lead,omitempty"`
	Merges []GoalMerge `json:"merges,omitempty"`
	// Done, Merge and Into are kept from its task once it was approved: the
	// task's folder may be pruned.
	Done  bool   `json:"done,omitempty"`
	Merge string `json:"merge,omitempty"`
	Into  string `json:"into,omitempty"`
	// Held is why the step waits for a person; `goal resume` clears it.
	Held string `json:"held,omitempty"`
	// Before are the tasks that were tried before this one.
	Before []string `json:"before,omitempty"`
}

// GoalMerge is a merge of a task of an orchestrator's step.
type GoalMerge struct {
	Task   string `json:"task"`
	Commit string `json:"commit"`
	Into   string `json:"into"`
}

// Step is the step named name.
func (g *Goal) Step(name string) *GoalStep {
	i := slices.IndexFunc(g.Steps, func(s GoalStep) bool { return s.Name == name })
	if i < 0 {
		return nil
	}
	return &g.Steps[i]
}

// Used is what its tasks used together, each counted once.
func (g *Goal) Used() int {
	n := 0
	for _, t := range g.Spent {
		n += t
	}
	return n
}

// Goals keeps a workspace's goals in moons' private state folder, outside
// every repository.
type Goals struct {
	state string // moons' private state folder
	key   string // which workspace
}

// GoalsOf is the store of the workspace in dir.
func GoalsOf(stateDir, dir string) Goals {
	if p, err := realPath(dir); err == nil {
		dir = p
	}
	sum := sha256.Sum256([]byte("workspace goals\x00" + dir))
	return Goals{state: stateDir, key: hex.EncodeToString(sum[:])}
}

var goalID = regexp.MustCompile(`^g_[0-9a-f]{12}$`)

func (s Goals) folder() string { return "goals/" + s.key[:24] }

// Get reads goal id.
func (s Goals) Get(id string) (Goal, error) {
	var g Goal
	if !goalID.MatchString(id) {
		return g, i18n.Errorf("invalid goal id %q", id)
	}
	b, err := os.ReadFile(filepath.Join(s.state, filepath.FromSlash(s.folder()), id+".json"))
	if errors.Is(err, os.ErrNotExist) {
		return g, i18n.Errorf("there is no goal %s in this workspace", id)
	}
	if err != nil {
		return g, err
	}
	if err := json.Unmarshal(b, &g); err != nil {
		return g, i18n.Errorf("goal %s can't be read: %v", id, err)
	}
	if g.V != 1 || g.ID != id {
		return g, i18n.Errorf("goal %s was written by another version of moons", id)
	}
	return g, nil
}

// List reads every goal, oldest first, and says which can't be read.
func (s Goals) List() (out []Goal, bad []error) {
	ents, err := os.ReadDir(filepath.Join(s.state, filepath.FromSlash(s.folder())))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			bad = append(bad, err)
		}
		return nil, bad
	}
	for _, e := range ents {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !goalID.MatchString(id) {
			continue
		}
		g, err := s.Get(id)
		if err != nil {
			bad = append(bad, err)
			continue
		}
		out = append(out, g)
	}
	slices.SortFunc(out, func(a, b Goal) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out, bad
}

// Save writes g. Hold the lock, except for a new goal.
func (s Goals) Save(g Goal) error {
	if !goalID.MatchString(g.ID) {
		return i18n.Errorf("invalid goal id %q", g.ID)
	}
	b, err := json.MarshalIndent(g, "", "  ")
	if err != nil {
		return err
	}
	return store.ReplaceFile(s.state, s.folder()+"/"+g.ID+".json", append(b, '\n'))
}

// Lock lets one process at a time change this workspace's goals. It waits
// while another has them, until ctx ends. The system ends it with the process.
func (s Goals) Lock(ctx context.Context) (*Lock, error) {
	for {
		l, err := LockAlone(s.state, s.key)
		if !errors.Is(err, ErrBusy) {
			return l, err
		}
		select {
		case <-ctx.Done():
			return nil, i18n.New("another moons is changing this workspace's goals; try again")
		case <-time.After(20 * time.Millisecond):
		}
	}
}

// Package workflow runs the steps of a workflow (deterministic-first US-4):
// operations through the ops dispatcher, tasks through the task supervisor,
// gates through the approval queue. It keeps only where each run is
// (.moons/state/workflows/<run>/run.json); tasks, approvals and evidence stay
// in their own stores, and it calls no model.
package workflow

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// Status of a run.
type Status string

// A run is running while steps can go on, waiting while only gates and
// merges wait for a person, and stopped when a person must decide.
const (
	Running   Status = "running"
	Waiting   Status = "waiting"
	Done      Status = "done"
	Failed    Status = "failed"
	Stopped   Status = "stopped"
	Cancelled Status = "cancelled"
)

// StepStatus of one step.
type StepStatus string

// Step states. Only StepDone counts as done.
const (
	StepPending   StepStatus = "pending"
	StepRunning   StepStatus = "running"
	StepWaiting   StepStatus = "waiting" // a gate, or a task's merge, waits for a person
	StepDone      StepStatus = "done"
	StepFailed    StepStatus = "failed"
	StepBlocked   StepStatus = "blocked" // refused, or a step it needs didn't succeed
	StepUnknown   StepStatus = "unknown" // it may have run: a person decides
	StepCancelled StepStatus = "cancelled"
)

// Codes a step can stop with.
const (
	CodeNeedsFailed  = "needs_failed"
	CodeUncertain    = "uncertain_side_effect"
	CodeStale        = "evidence_stale"
	CodeRejected     = "rejected"
	CodeTaskMissing  = "task_missing"
	CodeStartFailed  = "start_failed"
	CodeUnknownRun   = "unknown_run"
	CodeUnknownStep  = "unknown_step"
	CodeNotWaiting   = "not_waiting"
	CodeUnknownOp    = "unknown_op"
	CodeUnknownMoon  = "unknown_moon"
	CodeRunEnded     = "run_ended"
	CodeNothingToRun = "nothing_to_resume"
)

// Step is where one step is.
type Step struct {
	ID       string     `json:"id"`
	Status   StepStatus `json:"status"`
	Attempts int        `json:"attempts,omitempty"`
	Reruns   int        `json:"reruns,omitempty"` // a gate's required operations run again (once)
	Asked    int        `json:"asked,omitempty"`  // how many times a gate asked before the run was resumed
	TaskID   string     `json:"task_id,omitempty"`
	OpRun    string     `json:"op_run,omitempty"`
	Approval string     `json:"approval,omitempty"`
	Code     string     `json:"code,omitempty"`
	Note     string     `json:"note,omitempty"`
}

// Run is run.json.
type Run struct {
	V        int    `json:"v"`
	ID       string `json:"id"`
	Workflow string `json:"workflow"`
	Digest   string `json:"digest"`         // of the definition it started with (workflow.json)
	Chat     string `json:"chat,omitempty"` // where it was started: its notes go there
	Status   Status `json:"status"`
	// Seq goes up with every saved change: the last write wins, and a
	// reader can tell two states apart.
	Seq       int       `json:"seq"`
	Steps     []Step    `json:"steps"`
	Seen      []string  `json:"seen,omitempty"` // task events already handled, newest last
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Ended reports whether nothing more happens to r without a person.
func (r Run) Ended() bool { return r.Status == Done || r.Status == Failed || r.Status == Cancelled }

func (r *Run) step(id string) *Step {
	for i := range r.Steps {
		if r.Steps[i].ID == id {
			return &r.Steps[i]
		}
	}
	return nil
}

// maxSeen bounds the events a run remembers.
const maxSeen = 256

// seen records event key; it reports whether it was handled already.
func (r *Run) seen(key string) bool {
	for _, k := range r.Seen {
		if k == key {
			return true
		}
	}
	r.Seen = append(r.Seen, key)
	if len(r.Seen) > maxSeen {
		r.Seen = r.Seen[len(r.Seen)-maxSeen:]
	}
	return false
}

// Store keeps runs in Dir/workflows (Dir is the project's .moons/state).
type Store struct{ Dir string }

var validID = regexp.MustCompile(`^w_[0-9a-f]{12}$`)

// NewID makes a run id: w_ and 12 hex digits.
func NewID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "w_" + hex.EncodeToString(b[:])
}

func (s Store) dir(id string) (string, error) {
	if !validID.MatchString(id) {
		return "", fmt.Errorf("invalid run id %q", id)
	}
	return filepath.Join(s.Dir, "workflows", id), nil
}

func write(p string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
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

// Save writes r, 0600 in a 0700 folder, replacing the file at once.
func (s Store) Save(r Run) error {
	d, err := s.dir(r.ID)
	if err != nil {
		return err
	}
	r.V = 1
	return write(filepath.Join(d, "run.json"), r)
}

// SaveSpec keeps the definition run id started with.
func (s Store) SaveSpec(id string, w *moonspec.Workflow) error {
	d, err := s.dir(id)
	if err != nil {
		return err
	}
	return write(filepath.Join(d, "workflow.json"), w)
}

// Get reads run id.
func (s Store) Get(id string) (Run, error) {
	d, err := s.dir(id)
	if err != nil {
		return Run{}, err
	}
	b, err := os.ReadFile(filepath.Join(d, "run.json"))
	if err != nil {
		return Run{}, err
	}
	var r Run
	return r, json.Unmarshal(b, &r)
}

// Spec reads the definition run id started with, and checks it is the one
// its record names.
func (s Store) Spec(id string) (*moonspec.Workflow, error) {
	d, err := s.dir(id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(d, "workflow.json"))
	if err != nil {
		return nil, err
	}
	var w moonspec.Workflow
	if err := json.Unmarshal(b, &w); err != nil {
		return nil, err
	}
	r, err := s.Get(id)
	if err != nil {
		return nil, err
	}
	if w.Digest() != r.Digest {
		return nil, errors.New("workflow.json isn't the definition this run started with")
	}
	return &w, nil
}

// List reads every run, newest first; unreadable ones are skipped.
func (s Store) List() []Run {
	entries, _ := os.ReadDir(filepath.Join(s.Dir, "workflows"))
	var out []Run
	for _, e := range entries {
		if r, err := s.Get(e.Name()); err == nil {
			out = append(out, r)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].CreatedAt.After(out[j].CreatedAt)
		}
		return out[i].ID > out[j].ID
	})
	return out
}

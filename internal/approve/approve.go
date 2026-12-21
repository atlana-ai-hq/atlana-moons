// Package approve is the one queue of approvals the user answers (US-40):
// a finished task's merge now, the orchestrator's plans and steps later.
// Pending approvals live in memory and are rebuilt at start from what
// waits (tasks in reported); every answer is logged to approvals.jsonl.
package approve

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// CodeGone is the error code of an answer to an approval that no longer
// waits (restart, cancel, answered elsewhere).
const CodeGone = "approval_gone"

// Kind is what an approval is about.
type Kind string

// Kinds of approval (the data model's list; US-40 uses merge).
const (
	KindMerge      Kind = "merge"
	KindTemplate   Kind = "template"
	KindDelegate   Kind = "delegate"
	KindPlan       Kind = "plan"
	KindPlanRest   Kind = "plan_rest"
	KindFileChange Kind = "file_change"
	// KindWorkflowGate is a workflow's gate (deterministic-first US-4): only
	// a person answers it, never --auto-approve.
	KindWorkflowGate Kind = "workflow_gate"
	// KindBudget logs a person raising, resetting or resuming the
	// project's budget (deterministic-first US-4).
	KindBudget Kind = "budget"
	// US-35: what remote: in moons.yaml did with approved work. They are
	// logged as they happen, never asked.
	KindPush    Kind = "push"
	KindPR      Kind = "pr"
	KindPRMerge Kind = "pr_merge"
	KindPRStop  Kind = "pr_stop"
)

// Answer is the user's answer.
type Answer string

// Answers.
const (
	Yes  Answer = "yes"
	No   Answer = "no"
	Edit Answer = "edit"
)

// By is who answered.
type By string

// Who answers.
const (
	ByUser By = "user"
	ByAuto By = "auto" // --auto-approve (US-41)
)

// Approval is one waiting approval.
type Approval struct {
	ID      string    `json:"id"`
	Kind    Kind      `json:"kind"`
	TaskID  string    `json:"task_id,omitempty"`
	GoalID  string    `json:"goal_id,omitempty"`
	Run     string    `json:"run,omitempty"` // a workflow run, for a gate
	Summary string    `json:"summary"`
	AskedAt time.Time `json:"asked_at"`
}

// Record is one line of approvals.jsonl.
type Record struct {
	V int `json:"v"`
	Approval
	Answer     Answer    `json:"answer"`
	By         By        `json:"by"`
	AnsweredAt time.Time `json:"answered_at"`
	Note       string    `json:"note,omitempty"`
}

// Error is an approval error with a code.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Queue holds the pending approvals, oldest first.
type Queue struct {
	path string // approvals.jsonl; "" keeps no log
	now  func() time.Time

	mu      sync.Mutex
	pending []Approval
	auto    bool // --auto-approve (US-41)
}

// SetAuto turns automatic answers on or off: the start flag
// --auto-approve, never a file (D6).
func (q *Queue) SetAuto(on bool) {
	q.mu.Lock()
	q.auto = on
	q.mu.Unlock()
}

// Auto reports whether approvals are answered yes at once (US-41). Whoever
// asks does what yes means, then answers with ByAuto.
func (q *Queue) Auto() bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.auto
}

// New returns an empty queue that logs answers to stateDir/approvals.jsonl
// (no log when stateDir is ""). now nil uses time.Now.
func New(stateDir string, now func() time.Time) *Queue {
	if now == nil {
		now = time.Now
	}
	q := &Queue{now: now}
	if stateDir != "" {
		q.path = filepath.Join(stateDir, "approvals.jsonl")
	}
	return q
}

// Ask queues an approval, unless one of the same kind waits for the same
// task already: then it returns that one, and asked is false.
func (q *Queue) Ask(kind Kind, taskID, goalID, summary string) (a Approval, asked bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, a := range q.pending {
		if a.Kind == kind && a.TaskID == taskID && a.GoalID == goalID {
			return a, false
		}
	}
	a = q.newApproval(kind, taskID, goalID, summary)
	q.pending = append(q.pending, a)
	return a, true
}

// Add queues a new approval, even when one of the same kind waits for the
// same goal: the orchestrator may ask for two steps at once (US-43).
func (q *Queue) Add(kind Kind, taskID, goalID, summary string) Approval {
	q.mu.Lock()
	defer q.mu.Unlock()
	a := q.newApproval(kind, taskID, goalID, summary)
	q.pending = append(q.pending, a)
	return a
}

// Record logs an approval answered as soon as it was asked, without
// queuing it: an ask prompt --auto-approve allowed (US-41).
func (q *Queue) Record(kind Kind, taskID, goalID, summary string, ans Answer, by By, note string) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	a := q.newApproval(kind, taskID, goalID, summary)
	return q.log(Record{V: 1, Approval: a, Answer: ans, By: by, AnsweredAt: a.AskedAt, Note: note})
}

func (q *Queue) newApproval(kind Kind, taskID, goalID, summary string) Approval {
	return Approval{ID: newID(), Kind: kind, TaskID: taskID, GoalID: goalID, Summary: summary, AskedAt: q.now().UTC()}
}

// Put queues a (an approval asked before, with its id) unless it waits
// already: a workflow's gate keeps its id across restarts.
func (q *Queue) Put(a Approval) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, p := range q.pending {
		if p.ID == a.ID {
			return
		}
	}
	if a.AskedAt.IsZero() {
		a.AskedAt = q.now().UTC()
	}
	q.pending = append(q.pending, a)
}

// Pending are the waiting approvals, oldest first.
func (q *Queue) Pending() []Approval {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.pending)
}

// ForTask is the approval of kind waiting for task id.
func (q *Queue) ForTask(kind Kind, id string) (Approval, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, a := range q.pending {
		if a.Kind == kind && a.TaskID == id {
			return a, true
		}
	}
	return Approval{}, false
}

// Answer takes approval id off the queue and logs the answer. An approval
// that doesn't wait is approval_gone.
func (q *Queue) Answer(id string, ans Answer, by By, note string) (Approval, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.IndexFunc(q.pending, func(a Approval) bool { return a.ID == id })
	if i < 0 {
		return Approval{}, &Error{CodeGone, i18n.T("nothing to approve")}
	}
	a := q.pending[i]
	q.pending = slices.Delete(q.pending, i, i+1)
	return a, q.log(Record{V: 1, Approval: a, Answer: ans, By: by, AnsweredAt: q.now().UTC(), Note: note})
}

// Note logs something done without asking (US-35: a push, a PR, a merge
// on the host), by auto: the user approved the work, moons.yaml the rest.
func (q *Queue) Note(kind Kind, taskID, goalID, summary, note string) error {
	now := q.now().UTC()
	a := Approval{ID: newID(), Kind: kind, TaskID: taskID, GoalID: goalID, Summary: summary, AskedAt: now}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.log(Record{V: 1, Approval: a, Answer: Yes, By: ByAuto, AnsweredAt: now, Note: note})
}

// NoteUser logs something a person did that the log should keep, such as
// raising the project's budget (deterministic-first US-4).
func (q *Queue) NoteUser(kind Kind, summary, note string) error {
	now := q.now().UTC()
	a := Approval{ID: newID(), Kind: kind, Summary: summary, AskedAt: now}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.log(Record{V: 1, Approval: a, Answer: Yes, By: ByUser, AnsweredAt: now, Note: note})
}

// Drop takes task id's approvals off the queue without an answer (the task
// went on, was cancelled or failed).
func (q *Queue) Drop(taskID string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = slices.DeleteFunc(q.pending, func(a Approval) bool { return a.TaskID == taskID })
}

// Withdraw takes approval id off the queue without an answer (whatever
// asked stopped waiting).
func (q *Queue) Withdraw(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.pending = slices.DeleteFunc(q.pending, func(a Approval) bool { return a.ID == id })
}

func (q *Queue) log(r Record) error {
	if q.path == "" {
		return nil
	}
	line, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(q.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(line, '\n'))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

// Log reads the answers logged in stateDir.
func Log(stateDir string) ([]Record, error) {
	b, err := os.ReadFile(filepath.Join(stateDir, "approvals.jsonl"))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, line := range bytes.Split(b, []byte("\n")) {
		var r Record
		if json.Unmarshal(line, &r) == nil {
			out = append(out, r)
		}
	}
	return out, nil
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "a_" + hex.EncodeToString(b[:])
}

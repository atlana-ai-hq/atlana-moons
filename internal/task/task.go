// Package task keeps delegated tasks (US-38): one running instance of a moon
// template, with its own chat, context, branch and worktree.
//
// A task lives in .moons/state/tasks/<id>/: task.json (this package), and
// log.jsonl and state.json written by its moon through a flat store.Store.
// Files are 0600 in 0700 folders, like every other state file.
package task

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// Status is where a task stands (tech spec: data model § state machines).
type Status string

const (
	Working   Status = "working"
	Reported  Status = "reported"
	Approved  Status = "approved"
	Cancelled Status = "cancelled"
	Failed    Status = "failed"
	Paused    Status = "paused"
)

// Limits from the data model.
const (
	MaxPrompt = 32 << 10
	MaxReport = 8 << 10
)

// Error codes.
const (
	CodeInvalidTransition = "invalid_transition"
	// CodeReportedAgain: the task offers another commit than the one the
	// person approving saw.
	CodeReportedAgain = "reported_again"
	CodeInvalidTask   = "invalid_task"
	CodeUnknownTask   = "unknown_task"
)

// Error is a failure with a stable code.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// IsCode reports whether err is an *Error with code c.
func IsCode(err error, c string) bool {
	var e *Error
	return errors.As(err, &e) && e.Code == c
}

// Parent is who delegated the task: the user, or a goal (US-42).
type Parent struct {
	Kind string `json:"kind"` // "user", "goal", "plan" (ID is the stream, US-47), "fix" (ID is the alerted task, US-36), or KindWorkspaceGoal
	ID   string `json:"id,omitempty"`
	// Chat is the chat /delegate was typed in; the reports go there.
	Chat string `json:"chat,omitempty"`
}

// KindWorkspaceGoal is the parent kind of a step of a goal across repositories
// (US-56): its parent ID is the goal's.
const KindWorkspaceGoal = "workspace_goal"

// User is a task the user delegated with /delegate.
var User = Parent{Kind: "user"}

// FromChat is a task the user delegated from chat.
func FromChat(chat string) Parent { return Parent{Kind: "user", Chat: chat} }

// Task is task.json.
type Task struct {
	V       int      `json:"v"`
	ID      string   `json:"id"`
	Moon    string   `json:"moon"` // the template's name at creation
	Parent  Parent   `json:"parent"`
	Prompt  string   `json:"prompt"`
	Branch  string   `json:"branch"`
	Base    string   `json:"base"` // the commit it started from
	Status  Status   `json:"status"`
	Commits []string `json:"commits"`
	Report  string   `json:"report"`
	// ResumeTo is the status a paused task goes back to.
	ResumeTo Status `json:"resume_to,omitempty"`
	// Conflicts is how many merges in a row conflicted (US-41, US-50).
	Conflicts int `json:"conflicts,omitempty"`
	// Resolves is the task whose conflict this one resolves (US-50);
	// ResolvedBy is the resolver whose merge brought this one in.
	Resolves   string `json:"resolves,omitempty"`
	ResolvedBy string `json:"resolved_by,omitempty"`
	// FixAlert is the alert a fix task answers (US-36); FixedBy lists the
	// fix tasks an alerted task got.
	FixAlert string   `json:"fix_alert,omitempty"`
	FixedBy  []string `json:"fixed_by,omitempty"`
	// Host is the worker the task runs on (US-33), "" for this machine;
	// Repo is the git remote it pushes to, and Pushed the last commit the
	// worker said it pushed there.
	// Merge is the commit approving the task made on the checked-out
	// branch, and Into that branch (US-35: the PR starts there); "" when
	// it changed nothing.
	// Tip is the commit the branch was at when the task last reported: an
	// approval merges that and nothing newer. "" in tasks from before.
	Tip string `json:"tip,omitempty"`
	// Files is how many files the commits up to Tip changed, and File one of
	// them. Unset for remote tasks, whose commits aren't here yet.
	File      string    `json:"file,omitempty"`
	Files     int       `json:"files,omitempty"`
	Merge     string    `json:"merge,omitempty"`
	Into      string    `json:"into,omitempty"`
	Host      string    `json:"host,omitempty"`
	Repo      string    `json:"repo,omitempty"`
	Pushed    string    `json:"pushed,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

var idRe = regexp.MustCompile(`^t_[0-9a-f]{12}$`)

// ValidID reports whether id has the form t_ + 12 hex digits.
func ValidID(id string) bool { return idRe.MatchString(id) }

// NewID returns a new random task id.
func NewID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "t_" + hex.EncodeToString(b[:])
}

// Branch is the git branch of task id.
func Branch(id string) string { return "moons/task-" + id }

// New makes a working task of moon on prompt, with a new id.
func New(moon, prompt string, parent Parent, now time.Time) (Task, error) {
	if strings.TrimSpace(prompt) == "" {
		return Task{}, &Error{CodeInvalidTask, i18n.T("the task needs a prompt")}
	}
	if len(prompt) > MaxPrompt {
		return Task{}, &Error{CodeInvalidTask, i18n.Sprintf("the prompt is longer than %d KiB", MaxPrompt>>10)}
	}
	id := NewID()
	now = now.UTC()
	return Task{V: 1, ID: id, Moon: moon, Parent: parent, Prompt: prompt, Branch: Branch(id),
		Status: Working, Commits: []string{}, CreatedAt: now, UpdatedAt: now}, nil
}

// next lists where each status may go. Approved, cancelled and failed end a
// task. Paused goes back to the status it left (ResumeTo), or is cancelled.
var next = map[Status][]Status{
	Working:  {Reported, Cancelled, Failed, Paused},
	Reported: {Working, Approved, Cancelled, Paused},
	Paused:   {Working, Reported, Cancelled},
}

// To moves t to s, or refuses a transition the state machine doesn't have.
func (t *Task) To(s Status, now time.Time) error {
	ok := slices.Contains(next[t.Status], s)
	if t.Status == Paused && (s == Working || s == Reported) {
		ok = s == t.ResumeTo
	}
	if !ok {
		return &Error{CodeInvalidTransition, i18n.Sprintf("task %s can't go from %s to %s", t.ID, t.Status, s)}
	}
	switch {
	case s == Paused:
		t.ResumeTo = t.Status
	case t.Status == Paused:
		t.ResumeTo = ""
	}
	t.Status, t.UpdatedAt = s, now.UTC()
	return nil
}

// Offered is the commit approving t would merge: the one it reported, or for
// a remote task the one its worker pushed. "" in tasks from before moons
// kept it.
func (t Task) Offered() string {
	if t.Host == "" {
		return t.Tip
	}
	return cmp.Or(t.Pushed, t.Base)
}

// Ended reports whether t can't change any more.
func (t Task) Ended() bool { return len(next[t.Status]) == 0 }

// SetReport keeps the last reply. One over MaxReport bytes loses its middle,
// and says so there: the end often has the decision or the question.
func (t *Task) SetReport(reply string) {
	if len(reply) > MaxReport {
		reply = cutMiddle(reply, MaxReport)
	}
	t.Report = reply
}

// cutMiddle keeps the start and the end of s, with a line between them that
// says how much is missing, in at most limit bytes. It cuts between runes.
func cutMiddle(s string, limit int) string {
	mark := func(n int) string {
		return "\n\n" + i18n.Sprintf("[moons left out %d bytes here; the task's chat has the whole reply]", n) + "\n\n"
	}
	keep := limit - len(mark(len(s))) // the real count is never longer
	head, tail := keep/2, len(s)-(keep-keep/2)
	for head > 0 && !utf8Start(s[head]) {
		head--
	}
	for tail < len(s) && !utf8Start(s[tail]) {
		tail++
	}
	return s[:head] + mark(tail-head) + s[tail:]
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// Store keeps the tasks of one project under Dir, its state folder
// (.moons/state).
type Store struct{ Dir string }

// dir is a task's folder, relative to the state folder.
func dir(id string) string { return path.Join("tasks", id) }

// Path is the absolute folder of task id.
func (s Store) Path(id string) string { return filepath.Join(s.Dir, "tasks", id) }

// Moon is the store the task's moon writes its chat and context to.
func (s Store) Moon(id string) *store.Store { return &store.Store{Dir: s.Path(id), Flat: true} }

// Save writes task.json atomically.
func (s Store) Save(t Task) error {
	if !ValidID(t.ID) {
		return &Error{CodeInvalidTask, i18n.Sprintf("invalid task id %q", t.ID)}
	}
	b, err := json.MarshalIndent(t, "", "  ")
	if err != nil {
		return err
	}
	return store.ReplaceFile(s.Dir, dir(t.ID)+"/task.json", append(b, '\n'))
}

// Load reads task id.
func (s Store) Load(id string) (Task, error) {
	if !ValidID(id) {
		return Task{}, &Error{CodeUnknownTask, i18n.Sprintf("invalid task id %q", id)}
	}
	b, err := store.ReadFile(s.Dir, dir(id)+"/task.json")
	if errors.Is(err, os.ErrNotExist) {
		return Task{}, &Error{CodeUnknownTask, i18n.Sprintf("no task %s", id)}
	}
	if err != nil {
		return Task{}, err
	}
	var t Task
	if err := json.Unmarshal(b, &t); err != nil {
		return Task{}, err
	}
	if t.ID != id { // a copied folder isn't the task it claims to be
		return Task{}, &Error{CodeInvalidTask, i18n.Sprintf("tasks/%s/task.json is for %s", id, t.ID)}
	}
	return t, nil
}

// SaveSpec keeps the template as task id started from it (moon.json), so a
// restored task runs the same moon.
func (s Store) SaveSpec(id string, spec moonspec.Moon) error {
	if !ValidID(id) {
		return &Error{CodeInvalidTask, i18n.Sprintf("invalid task id %q", id)}
	}
	b, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return err
	}
	return store.ReplaceFile(s.Dir, dir(id)+"/moon.json", append(b, '\n'))
}

// LoadSpec reads the template task id started from.
func (s Store) LoadSpec(id string) (moonspec.Moon, error) {
	var m moonspec.Moon
	if !ValidID(id) {
		return m, &Error{CodeUnknownTask, i18n.Sprintf("invalid task id %q", id)}
	}
	b, err := store.ReadFile(s.Dir, dir(id)+"/moon.json")
	if err != nil {
		return m, errors.New(i18n.Sprintf("can't read the moon of task %s: %v", id, err))
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return m, errors.New(i18n.Sprintf("can't read the moon of task %s: %v", id, err))
	}
	return m, nil
}

// Remove deletes task id's folder: its record, chat and template copy.
func (s Store) Remove(id string) error {
	if !ValidID(id) {
		return &Error{CodeInvalidTask, i18n.Sprintf("invalid task id %q", id)}
	}
	return os.RemoveAll(s.Path(id))
}

// List returns every task that can be read, oldest first.
func (s Store) List() []Task {
	ents, err := os.ReadDir(filepath.Join(s.Dir, "tasks"))
	if err != nil {
		return nil
	}
	var out []Task
	for _, e := range ents {
		if !e.IsDir() || !ValidID(e.Name()) {
			continue
		}
		if t, err := s.Load(e.Name()); err == nil {
			out = append(out, t)
		}
	}
	slices.SortFunc(out, func(a, b Task) int {
		if c := a.CreatedAt.Compare(b.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

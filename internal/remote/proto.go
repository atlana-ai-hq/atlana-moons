// Package remote is the protocol between moons and `moons task-run` on a
// worker host (US-33): one task spec goes in, the task's events come out,
// one JSON envelope per line, over the user's ssh.
//
// It imports nothing above the moon runtime, so both the task supervisor
// (the local side) and task-run (the remote side) can use it.
package remote

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Version is the protocol version, the same number as the session
// protocol's: v9 adds remote workers.
const Version = 9

// MaxLine bounds one line in either direction.
const MaxLine = 1 << 20

// Envelope is one line.
type Envelope struct {
	V    int             `json:"v"`
	Type string          `json:"type"`
	Body json.RawMessage `json:"body,omitempty"`
}

// Line types.
const (
	// local → remote
	TypeTask   = "task"   // Spec, first and once
	TypeSend   = "send"   // Send: a follow-up turn
	TypeCancel = "cancel" // stop the task: commit what it changed, push, end
	// remote → local
	TypeEvent     = "event"     // Event: the task's moon
	TypeCommitted = "committed" // Committed
	TypePushed    = "pushed"    // Pushed
	TypePaused    = "paused"    // Paused: a secret in the changes
	TypeReported  = "reported"  // Reported: a turn ended
	TypeFailed    = "failed"    // Failed: task-run stops
)

// Spec is the task a worker host runs.
type Spec struct {
	ID     string `json:"id"`
	Branch string `json:"branch"`
	// RepoURL is the git remote's URL; the worker host's own git
	// credentials reach it.
	RepoURL string `json:"repo_url"`
	// Base is the commit a new task starts from; ResumeFrom, when set, is
	// the task branch's last pushed commit, for a retry.
	Base       string `json:"base"`
	ResumeFrom string `json:"resume_from,omitempty"`
	// Moon names the template; the worker host loads it from the clone or
	// its own global moons, never from the wire.
	Moon   string `json:"moon"`
	Prompt string `json:"prompt"`
}

// Send is a follow-up turn.
type Send struct {
	Text string `json:"text"`
}

// Event is a moon event on the wire; permission requests never cross it.
type Event struct {
	Kind  moon.EventKind     `json:"kind"`
	State moon.State         `json:"state,omitempty"`
	Text  string             `json:"text,omitempty"`
	Turns int                `json:"turns,omitempty"`
	Usage *provider.Usage    `json:"usage,omitempty"`
	Err   string             `json:"err,omitempty"`
	Tool  *provider.ToolInfo `json:"tool,omitempty"`
}

// FromMoon converts e.
func FromMoon(e moon.Event) Event {
	w := Event{Kind: e.Kind, State: e.State, Text: e.Text, Turns: e.Turns, Usage: e.Usage, Tool: e.Tool}
	if e.Err != nil {
		w.Err = e.Err.Error()
	}
	return w
}

// Moon converts w back, as task id's event.
func (w Event) Moon(id string) moon.Event {
	e := moon.Event{Moon: id, Kind: w.Kind, State: w.State, Text: w.Text, Turns: w.Turns, Usage: w.Usage, Tool: w.Tool}
	if w.Err != "" {
		e.Err = errors.New(w.Err)
	}
	return e
}

// Committed is a turn's commit, after the secret check.
type Committed struct {
	SHA   string   `json:"sha"`
	Files []string `json:"files,omitempty"`
}

// Pushed says the task branch on the remote is at SHA.
type Pushed struct {
	SHA string `json:"sha"`
}

// Paused is a task stopped for a secret in its changes.
type Paused struct {
	Reason string `json:"reason"`
}

// Reported is a turn that ended; SHA is the branch tip, "" when nothing was
// ever committed.
type Reported struct {
	Report string `json:"report"`
	SHA    string `json:"sha,omitempty"`
}

// Failed ends task-run.
type Failed struct {
	Code  string `json:"code,omitempty"`
	Error string `json:"error"`
}

// Error codes (tech spec: remote-workers § Errors).
const (
	CodeRefused        = "remote_refused"
	CodeConnectionLost = "connection_lost"
	CodeFetchMismatch  = "fetch_mismatch"
)

var (
	idRe   = regexp.MustCompile(`^t_[0-9a-f]{12}$`)
	shaRe  = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)
	nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
)

// Branch is the only branch a task may push.
func Branch(id string) string { return "moons/task-" + id }

// Check refuses a spec task-run must not run: a bad id, any branch but the
// task's own, a URL or commit that could be read as an option.
func (s Spec) Check() error {
	switch {
	case !idRe.MatchString(s.ID):
		return i18n.Errorf("invalid task id %q", s.ID)
	case s.Branch != Branch(s.ID):
		return i18n.Errorf("a remote task may only push %s, not %q", Branch(s.ID), s.Branch)
	case s.RepoURL == "" || strings.HasPrefix(s.RepoURL, "-") || strings.ContainsAny(s.RepoURL, "\n\r"):
		return i18n.Errorf("invalid repository URL %q", s.RepoURL)
	case !shaRe.MatchString(s.Base):
		return i18n.Errorf("invalid base commit %q", s.Base)
	case s.ResumeFrom != "" && !shaRe.MatchString(s.ResumeFrom):
		return i18n.Errorf("invalid commit to resume from %q", s.ResumeFrom)
	case !nameRe.MatchString(s.Moon):
		return i18n.Errorf("invalid moon name %q", s.Moon)
	case strings.TrimSpace(s.Prompt) == "":
		return errors.New(i18n.T("the task needs a prompt"))
	}
	return nil
}

// Conn reads and writes envelopes.
type Conn struct {
	sc *bufio.Scanner
	mu sync.Mutex
	w  io.Writer
}

// NewConn speaks the protocol on r and w.
func NewConn(r io.Reader, w io.Writer) *Conn {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64*1024), MaxLine)
	return &Conn{sc: sc, w: w}
}

// Send writes one envelope.
func (c *Conn) Send(typ string, body any) error {
	e := Envelope{V: Version, Type: typ}
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		e.Body = b
	}
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, err = c.w.Write(append(b, '\n'))
	return err
}

// Read returns the next envelope; io.EOF at the end. Another version is an
// error that names the side to upgrade.
func (c *Conn) Read() (Envelope, error) {
	if !c.sc.Scan() {
		if err := c.sc.Err(); err != nil {
			return Envelope{}, err
		}
		return Envelope{}, io.EOF
	}
	var e Envelope
	if err := json.Unmarshal(c.sc.Bytes(), &e); err != nil {
		return Envelope{}, i18n.Errorf("unexpected line from the other side: %v", err)
	}
	switch {
	case e.V < Version:
		return e, i18n.Errorf("protocol mismatch: this side speaks v%d, the other v%d; upgrade moons on the other side", Version, e.V)
	case e.V > Version:
		return e, i18n.Errorf("protocol mismatch: this side speaks v%d, the other v%d; upgrade moons on this side", Version, e.V)
	}
	return e, nil
}

// Decode reads e's body into v.
func Decode(e Envelope, v any) error {
	if err := json.Unmarshal(e.Body, v); err != nil {
		return i18n.Errorf("unexpected %s message: %v", e.Type, err)
	}
	return nil
}

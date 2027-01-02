package session

import (
	"bufio"
	"encoding/json"
	"io"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Version is the wire protocol version. Both sides must speak the same one.
// v2 (US-39) adds tasks; v3 (US-40) approving and rejecting them; v4
// (US-42) the orchestrator's plans; v5 (US-43) its delegations and goal
// resume; v6 (US-44) proposed moons; v7 (US-47) distributing a plan's
// streams as tasks; v8 (US-49, US-50) goal budgets and /resolve; v9
// (US-33) remote workers; v10 (US-35) /remote; v11 (US-52) more than one
// orchestrator: ReqOrchestrator takes to and open and may answer choose,
// and goal_budget names its orchestrator; v12 (deterministic-first US-4)
// workflows and budgets; v13 (mission-control US-2, ADR 0010) the mission
// overview, a task's facts, when events happened, and the turn a moon is on.
const Version = 13

// Envelope is one JSON line. Requests carry an ID that their result echoes.
type Envelope struct {
	V    int             `json:"v"`
	ID   string          `json:"id,omitempty"`
	Type string          `json:"type"`
	Body json.RawMessage `json:"body,omitempty"`
	Err  string          `json:"err,omitempty"`
}

// Message types.
const (
	// client → server
	TypeHello = "hello"
	// server → client
	TypeWelcome  = "welcome"
	TypeResult   = "result"
	TypeMoon     = "moon"
	TypeChannel  = "channel"
	TypeChannels = "channels"
	TypeGroup    = "group"
	TypeApproval = "approval"
	TypeDecided  = "decided"
	TypeRefused  = "refused"
	TypeTask     = "task"
	TypeGoalAsk  = "plan"
	TypeOverview = "overview" // mission-control US-2, v13

	// requests (client → server, answered with a result)
	ReqSend            = "send"
	ReqCancel          = "cancel"
	ReqPost            = "post"
	ReqInvite          = "invite"
	ReqHistory         = "history"
	ReqGroupOpen       = "group_open"
	ReqGroupClose      = "group_close"
	ReqGroupExtend     = "group_extend"
	ReqGroupResume     = "group_resume"
	ReqGroupTranscript = "group_transcript"
	ReqGroupSummarize  = "group_summarize"
	ReqUsage           = "usage"
	ReqAnswer          = "answer"
	ReqDelegate        = "delegate"
	ReqTaskCancel      = "task_cancel"
	ReqTaskDiscard     = "task_discard"
	ReqTaskResume      = "task_resume"
	ReqTaskApprove     = "task_approve"
	ReqTaskReject      = "task_reject"
	ReqTaskReview      = "task_review" // mission-control US-3, v13
	ReqActivity        = "activity"    // mission-control US-4, v13
	ReqTaskReport      = "task_report" // mission-control US-4, v13
	ReqGit             = "git"         // mission-control US-4, v13
	ReqEvidence        = "evidence"    // mission-control US-4, v13
	ReqOrchestrator    = "orchestrator"
	ReqGoalAnswer      = "plan_answer"
	ReqGoalResume      = "goal_resume"  // US-43
	ReqDistribute      = "distribute"   // US-47
	ReqRemote          = "remote"       // US-35, v10
	ReqTaskResolve     = "task_resolve" // US-50
	ReqGoalBudget      = "goal_budget"  // US-49
	ReqWorkflow        = "workflow"     // deterministic-first US-4, v12
	ReqBudget          = "budget"       // deterministic-first US-4, v12
	// ReqTaskStart is a step of a goal across repositories (US-56). It is new
	// since v13 and changes nothing else, so the version stays: an older server
	// refuses it as unknown, and nothing starts.
	ReqTaskStart = "task_start"
	// ReqGoalStep starts, stops or resumes a step that an orchestrator does
	// (US-57); new since v13 like ReqTaskStart.
	ReqGoalStep = "goal_step"
)

// Hello opens a connection.
type Hello struct {
	Client string `json:"client"`
}

// MoonUpdate is a moon event with the moon's state and total usage after it.
type MoonUpdate struct {
	Event MoonEvent      `json:"event"`
	State moon.State     `json:"state"`
	Total provider.Usage `json:"total"`
	Seq   uint64         `json:"seq,omitempty"` // counts the moon's events, from 1 (v13)
}

// conn reads and writes envelopes on a stream.
type conn struct {
	rw  io.ReadWriteCloser
	dec *bufio.Scanner
	mu  sync.Mutex
	enc *json.Encoder
}

// Line caps: a server reads small requests from clients, a client reads
// snapshots that can be large.
const (
	maxClientLine = 1 << 20
	maxServerLine = 64 << 20
)

func newConn(rw io.ReadWriteCloser, maxLine int) *conn {
	sc := bufio.NewScanner(rw)
	sc.Buffer(make([]byte, 0, min(64*1024, maxLine)), maxLine)
	return &conn{rw: rw, dec: sc, enc: json.NewEncoder(rw)}
}

func (c *conn) send(id, typ string, body any, errText string) error {
	e := Envelope{V: Version, ID: id, Type: typ, Err: errText}
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		e.Body = b
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.enc.Encode(e)
}

func (c *conn) read() (Envelope, error) {
	if !c.dec.Scan() {
		if err := c.dec.Err(); err != nil {
			return Envelope{}, err
		}
		return Envelope{}, io.EOF
	}
	var e Envelope
	if err := json.Unmarshal(c.dec.Bytes(), &e); err != nil {
		return Envelope{}, i18n.Errorf("unexpected message from the other side: %v", err)
	}
	return e, nil
}

// versionError says which side to upgrade, for a reader on the side that
// speaks ours.
func versionError(ours, theirs int) error {
	if theirs < ours {
		return i18n.Errorf("protocol mismatch: this side speaks v%d, the other v%d; upgrade moons on the other side", ours, theirs)
	}
	return i18n.Errorf("protocol mismatch: this side speaks v%d, the other v%d; upgrade moons on this side", ours, theirs)
}

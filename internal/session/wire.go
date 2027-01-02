package session

import (
	"errors"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

// The structs below are every message a client and server exchange. Each
// is plain data that marshals to JSON; functions (permission replies) and
// errors become ids and strings.

// MoonInfo is a moon in a snapshot.
type MoonInfo struct {
	Spec  moonspec.Moon  `json:"spec"`
	State moon.State     `json:"state"`
	Usage provider.Usage `json:"usage"`
	Last  *moon.Last     `json:"last,omitempty"` // its newest event (v13)
	// Turn is the turn it is on, as the events that made it, and Seq the
	// number of its newest event. Only a snapshot has them (v13).
	Turn []MoonEvent `json:"turn,omitempty"`
	Seq  uint64      `json:"seq,omitempty"`
}

// MoonEvent is a moon.Event on the wire.
type MoonEvent struct {
	Moon  string             `json:"moon"`
	Kind  moon.EventKind     `json:"kind"`
	State moon.State         `json:"state,omitempty"`
	Text  string             `json:"text,omitempty"`
	Turns int                `json:"turns,omitempty"`
	Usage *provider.Usage    `json:"usage,omitempty"`
	Err   string             `json:"err,omitempty"`
	Tool  *provider.ToolInfo `json:"tool,omitempty"`
	At    time.Time          `json:"at,omitzero"` // on the server's clock (v13)
	// PermID names a tool permission request; it is answered with Answer.
	PermID      string `json:"perm_id,omitempty"`
	PermTool    string `json:"perm_tool,omitempty"`
	PermSummary string `json:"perm_summary,omitempty"`
}

// FromMoonEvent converts e; permID is "" unless e carries a permission.
func FromMoonEvent(e moon.Event, permID string) MoonEvent {
	w := MoonEvent{Moon: e.Moon, Kind: e.Kind, State: e.State, Text: e.Text, Turns: e.Turns, Usage: e.Usage, Tool: e.Tool, At: e.At}
	if e.Err != nil {
		w.Err = e.Err.Error()
	}
	if e.Perm != nil {
		w.PermID, w.PermTool, w.PermSummary = permID, e.Perm.Tool, e.Perm.Summary
	}
	return w
}

// Event converts w back; reply answers its permission request, if any.
func (w MoonEvent) Event(reply func(allow bool)) moon.Event {
	e := moon.Event{Moon: w.Moon, Kind: w.Kind, State: w.State, Text: w.Text, Turns: w.Turns, Usage: w.Usage, Tool: w.Tool, At: w.At}
	if w.Err != "" {
		e.Err = errors.New(w.Err)
	}
	if w.PermID != "" {
		e.Perm = &provider.Permission{Tool: w.PermTool, Summary: w.PermSummary, Reply: reply}
	}
	return e
}

// ChannelInfo is a channel in a snapshot.
type ChannelInfo struct {
	Channel moonspec.Channel `json:"channel"`
	Members []string         `json:"members"`
}

// ChannelPost is a message posted to a channel.
type ChannelPost struct {
	Channel string         `json:"channel"`
	Msg     bus.ChannelMsg `json:"msg"`
}

// GroupEvent is a group.Event on the wire.
type GroupEvent struct {
	Group string          `json:"group"`
	Kind  group.EventKind `json:"kind"`
	From  string          `json:"from,omitempty"`
	Text  string          `json:"text,omitempty"`
	Turn  *group.Turn     `json:"turn,omitempty"`
	Info  group.Info      `json:"info"`
}

// FromGroupEvent converts e.
func FromGroupEvent(e group.Event) GroupEvent {
	return GroupEvent{Group: e.Group, Kind: e.Kind, From: e.From, Text: e.Text, Turn: e.Turn, Info: e.Info}
}

// Event converts w back.
func (w GroupEvent) Event() group.Event {
	return group.Event{Group: w.Group, Kind: w.Kind, From: w.From, Text: w.Text, Turn: w.Turn, Info: w.Info}
}

// Approval kinds. Group proposals are channel posts, decided by posting
// their new status.
const (
	ApprovalScript     = "script"
	ApprovalPermission = "permission"
)

// Approval asks every client for a decision.
type Approval struct {
	ID     string           `json:"id"`
	Kind   string           `json:"kind"`
	Script *scripts.Request `json:"script,omitempty"`
	// A permission travels as a MoonEvent with PermID = ID.
	Perm *MoonEvent `json:"perm,omitempty"`
}

// Answer decides an approval.
type Answer struct {
	RequestID string `json:"request_id"`
	Allow     bool   `json:"allow"`
}

// Decided tells every client an approval was answered (the first answer wins).
type Decided struct {
	RequestID string `json:"request_id"`
	Allow     bool   `json:"allow"`
	// Expired is set when nobody answered and the call that asked ended.
	Expired bool `json:"expired,omitempty"`
}

// Snapshot is the whole current state, sent to each new client.
type Snapshot struct {
	Moons     []MoonInfo    `json:"moons"`
	Channels  []ChannelInfo `json:"channels"`
	Groups    []group.Info  `json:"groups"`
	Limits    group.Limits  `json:"limits"`
	Approvals []Approval    `json:"approvals"`
	Tasks     []TaskInfo    `json:"tasks"`                  // US-39
	Auto      bool          `json:"auto_approve,omitempty"` // the server runs with --auto-approve (US-41)
	Goals     bool          `json:"goals,omitempty"`        // /goal works (US-42)
	Plans     []tui.GoalAsk `json:"plans,omitempty"`        // plans waiting for an answer
	Now       time.Time     `json:"now"`                    // the server's clock (v13)
	// Overview is nil when the server has none (v13).
	Overview *mission.Overview `json:"overview,omitempty"`
}

// Requests from clients.

// SendReq starts a turn.
type SendReq struct {
	Moon string `json:"moon"`
	Text string `json:"text"`
}

// MoonReq names a moon (cancel).
type MoonReq struct {
	Moon string `json:"moon"`
}

// ChannelReq names a channel (history).
type ChannelReq struct {
	Channel string `json:"channel"`
}

// InviteReq invites a moon to a channel.
type InviteReq struct {
	Moon    string `json:"moon"`
	Channel string `json:"channel"`
}

// GroupOpenReq opens a group.
type GroupOpenReq struct {
	Spec group.Spec `json:"spec"`
}

// GroupReq acts on one group (resume, transcript, summarize, get).
type GroupReq struct {
	ID string `json:"id"`
}

// GroupCloseReq closes a group.
type GroupCloseReq struct {
	ID     string            `json:"id"`
	Reason group.CloseReason `json:"reason"`
}

// GroupExtendReq extends a group's limits.
type GroupExtendReq struct {
	ID     string `json:"id"`
	Turns  int    `json:"turns"`
	Tokens int    `json:"tokens"`
}

// UsageReq asks for the usage report.
type UsageReq struct {
	By usage.By `json:"by"`
}

// Tasks (US-39): delegated tasks travel as moons named by their id, plus
// what makes them tasks.

// TaskInfo is a task in a snapshot or a task message.
type TaskInfo struct {
	ID      string            `json:"id"`
	Of      string            `json:"of"` // the template's name
	Status  string            `json:"status"`
	Chat    string            `json:"chat,omitempty"`
	Pending bool              `json:"pending,omitempty"` // its merge waits (US-40)
	Host    string            `json:"host,omitempty"`    // the worker it runs on (US-33, v9)
	Facts   mission.TaskFacts `json:"facts"`             // v13
	MoonInfo
}

// TaskMsg is a change to a task (TypeTask).
type TaskMsg struct {
	ID      string            `json:"id"`
	Moon    string            `json:"moon"`
	Status  string            `json:"status"`
	Chat    string            `json:"chat,omitempty"`
	Info    *TaskInfo         `json:"info,omitempty"` // set when the task is new to the client
	Note    string            `json:"note,omitempty"` // what --auto-approve did
	Report  *tui.TaskReport   `json:"report,omitempty"`
	Removed bool              `json:"removed,omitempty"`
	Pending bool              `json:"pending,omitempty"`
	Facts   mission.TaskFacts `json:"facts"` // as of this change (v13)
}

// DelegateReq starts a task (ReqDelegate); the result is a Delegated.
type DelegateReq struct {
	Moon   string `json:"moon"`
	Prompt string `json:"prompt"`
	Chat   string `json:"chat"`
	On     string `json:"on,omitempty"` // a worker's host (US-33, v9)
}

// TaskStartReq starts a task with an ID the client chose and wrote down first
// (ReqTaskStart); the result is a Delegated. An ID is never started twice.
type TaskStartReq struct {
	ID     string `json:"id"`
	Moon   string `json:"moon"`
	Prompt string `json:"prompt"`
	Goal   string `json:"goal"`
}

// GoalStepReq starts, stops or resumes goal ID, a step of a goal across
// repositories that an orchestrator does (US-57). Moon, Prompt and Goal are for
// "start".
type GoalStepReq struct {
	Do     string `json:"do"` // "start", "stop" or "resume"
	ID     string `json:"id"`
	Moon   string `json:"moon,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	Goal   string `json:"goal,omitempty"`
	Budget int    `json:"budget,omitempty"` // tokens; 0 is none
}

// Delegated is the task a DelegateReq started.
type Delegated struct {
	Task TaskInfo `json:"task"`
	Note string   `json:"note,omitempty"`
}

// TaskReq names a task (ReqTaskCancel, ReqTaskDiscard, ReqTaskResume,
// ReqTaskApprove with a note, ReqTaskReject with what to change).
type TaskReq struct {
	Task string `json:"task"`
	Text string `json:"text,omitempty"`
	// Commit is what the person saw reported; an approval or a rejection that
	// doesn't name the commit the task offers is refused (v13).
	Commit string `json:"commit,omitempty"`
	// Into is where the person saw that the merge would go, when they
	// reviewed it: into anything else, the approval is refused (v13).
	Into *mission.Target `json:"into,omitempty"`
}

// DistributeReq starts the plan's ready streams as tasks (ReqDistribute,
// US-47); Dry only says who would get what.
type DistributeReq struct {
	Dry bool `json:"dry,omitempty"`
}

// RemoteReq is /remote (ReqRemote, US-35): Arg is "", "on" or "off"; the
// result is a Distributed with the status.
// BudgetReq is /budget project (deterministic-first US-4).
type BudgetReq struct {
	Args []string `json:"args,omitempty"`
}

// WorkflowReq is /workflow typed in chat (deterministic-first US-4).
type WorkflowReq struct {
	Chat string   `json:"chat,omitempty"`
	Args []string `json:"args,omitempty"`
	// Gate, when set, answers that gate only; Args is empty then (v13).
	Gate *GateAnswer `json:"gate,omitempty"`
}

// GateAnswer answers the gate that asked as Approval.
type GateAnswer struct {
	Approval string `json:"approval"`
	Run      string `json:"run"`
	Step     string `json:"step"`
	Yes      bool   `json:"yes"`
	Note     string `json:"note,omitempty"`
}

type RemoteReq struct {
	Arg string `json:"arg,omitempty"`
}

// Distributed is what ReqDistribute returns.
type Distributed struct {
	Text string `json:"text"`
}

// Goals (US-42): a plan that starts or stops waiting travels as a
// tui.GoalAsk (TypeGoalAsk).

// OrchestratorReq picks the orchestrator a goal goes to (US-52): to, else
// open (the chat's moon), else the default, else the only one.
type OrchestratorReq struct {
	To   string `json:"to,omitempty"`
	Open string `json:"open,omitempty"`
}

// Orchestrator is what ReqOrchestrator returns; Choose lists the
// orchestrators when the user has to pick one (US-52).
type Orchestrator struct {
	Choose []string `json:"choose,omitempty"`
	Name   string   `json:"name"`
}

// GoalAnswerReq answers a plan (ReqGoalAnswer).
type GoalAnswerReq struct {
	ID     string         `json:"id"`
	Answer string         `json:"answer"`
	Note   string         `json:"note,omitempty"`
	Steps  []tui.PlanStep `json:"steps,omitempty"`
}

// GoalResumeReq lets a stopped goal go on (US-43).
// TaskResolveReq is /resolve: a task of Moon ("" for the task's own) that
// resolves Task's conflict (US-50).
type TaskResolveReq struct {
	Task string `json:"task"`
	Moon string `json:"moon,omitempty"`
}

type GoalResumeReq struct {
	ID     string `json:"id"`
	Budget int    `json:"budget,omitempty"` // US-49: the new token budget
}

// GoalBudgetReq is /goal --budget: the next goal's token budget (US-49).
type GoalBudgetReq struct {
	Moon   string `json:"moon"` // the orchestrator (US-52)
	Tokens int    `json:"tokens"`
}

// taskInfo describes the task t.
func taskInfo(t tui.Moon) TaskInfo {
	ti := TaskInfo{ID: t.Name(), MoonInfo: MoonInfo{Spec: t.Spec(), State: t.State(), Usage: t.Usage()}}
	if tr, ok := t.(interface {
		TaskOf() string
		TaskStatus() string
	}); ok {
		ti.Of, ti.Status = tr.TaskOf(), tr.TaskStatus()
	}
	if c, ok := t.(interface{ TaskChat() string }); ok {
		ti.Chat = c.TaskChat()
	}
	if p, ok := t.(interface{ TaskPending() bool }); ok {
		ti.Pending = p.TaskPending()
	}
	if h, ok := t.(interface{ TaskHost() string }); ok {
		ti.Host = h.TaskHost()
	}
	ti.Facts = tui.FactsOf(t)
	return ti
}

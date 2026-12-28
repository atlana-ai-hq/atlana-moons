// Package moon runs one moon: it keeps the moon's context window (goals,
// rolling summary, recent turns), compacts it when it grows past compact_at,
// streams turns through a provider Driver and records them in the store.
//
// A Moon handles one turn at a time. Events are sent on a single channel that
// the owner (the TUI) must keep reading.
package moon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/budget"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/role"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// State of a moon.
type State string

const (
	Idle            State = "idle"
	Running         State = "running"
	WaitingApproval State = "waiting_approval" // US-5
	BudgetExceeded  State = "budget_exceeded"  // US-6
	Error           State = "error"
)

// EventKind tells what an Event carries.
type EventKind int

const (
	EventState      EventKind = iota + 1 // State changed
	EventTurnStart                       // Text is the user input
	EventDelta                           // Text is a piece of the reply
	EventTurnDone                        // Text is the whole reply; Usage set
	EventCancelled                       // the turn was cancelled
	EventCompacted                       // Text is the new rolling summary; Turns is how many were folded
	EventWarning                         // Text explains something that didn't stop the turn
	EventError                           // Err is set; the turn ended
	EventToolCall                        // Tool is set: the model called a tool (US-5)
	EventToolResult                      // Tool is set: the tool's output (US-5)
	EventPermission                      // Perm is set: answer it with Perm.Reply; no timeout (US-5)
	EventScript                          // Text describes a script run before the model call (US-6)
)

// Event is something the moon reports.
type Event struct {
	Moon  string
	Kind  EventKind
	State State
	Text  string
	Turns int
	Usage *provider.Usage
	Err   error
	Tool  *provider.ToolInfo   // EventToolCall, EventToolResult; EventState when Answered allowed it
	Perm  *provider.Permission // EventPermission
	At    time.Time            // when it happened
}

// Config builds a Moon.
type Config struct {
	Spec   moonspec.Moon
	Driver provider.Driver
	Store  *store.Store
	Now    func() time.Time
	// Scripts runs the moon's declared scripts before each model call; nil
	// runs none.
	Scripts *scripts.Gate
	// MCP decides which of the moon's MCP servers may start on a turn
	// (US-19); nil starts none.
	MCP *scripts.MCPGate
	// Worktree returns where a worker works (US-26); asked on each turn. nil
	// means nowhere.
	Worktree func(ctx context.Context) (Worktree, error)

	// Alerts is the state folder the watcher's alerts go to (US-28); "" when
	// nothing watches this moon.
	Alerts string
	// OnAlert hears each alert once it is saved (US-45); nil for none.
	OnAlert func(watch.Alert)

	// Context, when set, adds to each turn: System is appended to the system
	// prompt, Messages go right before the user input, and Usage (for
	// example a channel summary refresh) is charged to this moon. An error
	// is shown as a warning; what was returned is still used.
	Context func(ctx context.Context, moon string) (TurnContext, error)
	// Task marks the instance of a delegated task (US-38): it works in the
	// folder Worktree returns whatever its role, and a role that changes
	// nothing still only reads.
	Task bool
	// Label is what messages call the moon, for example in `moons resume
	// <label>`; "" is the spec's name. A task is called by its id.
	Label string

	// AfterTurn, when set, gets each completed reply (for example to post
	// to channels). An error is shown as a warning.
	AfterTurn func(moon, reply string) error
	// AutoAllow, when set (--auto-approve, US-41), answers a permission
	// prompt at once when it returns true. It is asked only while the moon
	// works in a worktree, isn't paused, and the watcher found nothing in
	// the request; it logs the answer.
	AutoAllow func(summary string) bool
	// Tools, when set, adds app-owned MCP tools to each turn whose model can
	// call tools: the orchestrator's (US-42). It gets the turn's input.
	Tools func(input string) Tools
	// TotalBudget caps the tokens of every session together: a task's
	// budget, moons.yaml tasks.task_budget (deterministic-first US-4). 0 is
	// none. A person's raise, kept in state.json, replaces it.
	TotalBudget int
}

// Tools are MCP servers the app adds to a turn, allowed without asking,
// and what the system prompt says about them.
type Tools struct {
	Servers []provider.MCPServer
	Allowed []string
	System  string
}

// Worktree is a worker's place of work. Without a Dir it has none.
type Worktree struct {
	Dir, Branch string
	Brief       string // what the plan says about its stream (US-27), if anything
}

// TurnContext is extra context for one turn (see Config.Context).
type TurnContext struct {
	System   string
	Messages []provider.Message
	Usage    provider.Usage
	// Replace (deterministic-first US-6): System and Messages stand in for
	// the moon's earlier replies. The summary, every earlier input and the
	// last reply are still sent, so no instruction is dropped. It applies
	// only when there is history and the shortened request fits the
	// context; otherwise System and Messages are dropped and the turn sends
	// its whole history, as if no context were set.
	Replace bool
}

// ErrBusy means a turn is already running.
var ErrBusy = i18n.Sentinel("the moon is busy with another turn")

// Moon is a running moon.
type Moon struct {
	spec   moonspec.Moon
	drv    provider.Driver
	st     *store.Store
	now    func() time.Time
	events chan Event
	gate   *scripts.Gate
	mcp    *scripts.MCPGate
	meter  *budget.Meter
	// totalRaise is a person's raise of the total budget (state.json).
	totalRaise int
	role       role.Gate // what the moon's role allows (US-25); changed only by a turn
	tree       func(ctx context.Context) (Worktree, error)
	task       bool   // see Config.Task
	label      string // see Config.Label

	mu      sync.Mutex
	state   State
	cancel  context.CancelFunc
	session string
	summary string
	turns   []provider.Message // since the last summary
	usage   provider.Usage
	blocked string // input blocked by the budget, sent again when it is raised

	extra     func(ctx context.Context, moon string) (TurnContext, error)
	afterTurn func(moon, reply string) error
	autoAllow func(summary string) bool
	tools     func(input string) Tools
	pending   int // permission requests not answered yet

	alerts     string // see Config.Alerts
	onAlert    func(watch.Alert)
	seen       map[watch.Hit]bool
	turnTokens int
	burned     int    // the budget limit token_burn was reported for
	held       string // why the moon is paused, when pause.json couldn't be written
	guards     map[int]context.CancelFunc
	guardID    int

	brief        string // the session's brief (US-9), built once per session
	briefSession string
	noTools      bool // the model rejected tool calls: recall instead (basalto US-13)
}

// New creates a moon and restores its context from the store.
func New(cfg Config) (*Moon, error) {
	m := &Moon{
		spec: cfg.Spec, drv: cfg.Driver, st: cfg.Store, now: cfg.Now,
		events: make(chan Event, 256), state: Idle, gate: cfg.Scripts, mcp: cfg.MCP,
		extra: cfg.Context, afterTurn: cfg.AfterTurn, autoAllow: cfg.AutoAllow, tools: cfg.Tools,
		role: role.For(cfg.Spec, ""), tree: cfg.Worktree, alerts: cfg.Alerts,
		task: cfg.Task, label: cfg.Label, onAlert: cfg.OnAlert,
	}
	if m.label == "" {
		m.label = cfg.Spec.Name
	}
	if m.gate != nil {
		m.role.Root = m.gate.Runner.Root
		m.gate.Check = func(s scripts.Script) error { return m.role.CheckScript(s) }
	}
	if m.now == nil {
		m.now = time.Now
	}
	if err := m.restore(); err != nil {
		return nil, err
	}
	m.meter = budget.New(m.spec.Budget.MaxTokensPerSession, budget.Totals{In: m.usage.In, Out: m.usage.Out})
	switch {
	case cfg.TotalBudget > 0 && m.totalRaise < 0: // a person lifted it
	case cfg.TotalBudget > 0 && m.totalRaise > cfg.TotalBudget:
		m.meter.SetTotal(m.totalRaise)
	default:
		m.meter.SetTotal(cfg.TotalBudget)
	}
	return m, nil
}

// restore loads the rolling summary and the turns after it.
func (m *Moon) restore() error {
	st, err := m.st.LoadState(m.spec.Name)
	if err != nil {
		return err
	}
	m.session = st.SessionID
	if m.session == "" {
		m.session = fmt.Sprintf("%s-%d", m.spec.Name, m.now().UnixNano())
	}
	m.summary = st.RollingSummary
	m.usage = provider.Usage{In: st.TokensIn, Out: st.TokensOut}
	m.totalRaise = st.TotalLimit
	recs, err := m.st.Log(m.spec.Name)
	if err != nil {
		return err
	}
	for _, r := range recs {
		switch r.Role {
		case store.RoleSummary:
			m.summary, m.turns = r.Text, nil
		case store.RoleUser, store.RoleAssistant:
			m.turns = append(m.turns, provider.Message{Role: string(r.Role), Text: r.Text})
		}
	}
	return nil
}

// Name returns the moon's name.
func (m *Moon) Name() string { return m.spec.Name }

// Spec returns the moon's definition.
func (m *Moon) Spec() moonspec.Moon { return m.spec }

// Events returns the moon's event stream.
func (m *Moon) Events() <-chan Event { return m.events }

// State returns the current state.
func (m *Moon) State() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// Usage returns the tokens used so far.
func (m *Moon) Usage() provider.Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usage
}

// Turns returns the turns since the last summary and the summary itself.
func (m *Moon) Turns() ([]provider.Message, string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]provider.Message(nil), m.turns...), m.summary
}

func (m *Moon) emit(e Event) {
	e.Moon, e.At = m.spec.Name, m.now()
	m.events <- e
}

// Send starts a turn with the user's text. It returns ErrBusy while a turn
// runs, and an error while the moon is paused (US-28).
func (m *Moon) Send(ctx context.Context, text string) error {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	if err := m.paused(); err != nil {
		return err
	}
	m.mu.Lock()
	if m.state == Running || m.state == WaitingApproval {
		m.mu.Unlock()
		return ErrBusy
	}
	if err := m.meter.Check(); err != nil || m.state == BudgetExceeded {
		m.mu.Unlock()
		m.blockOnBudget(text, err)
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	m.cancel = cancel
	m.state = Running
	m.mu.Unlock()
	m.emit(Event{Kind: EventState, State: Running})
	go m.turn(ctx, cancel, text)
	return nil
}

// Cancel stops the running turn, if any.
func (m *Moon) Cancel() {
	m.mu.Lock()
	c := m.cancel
	m.mu.Unlock()
	if c != nil {
		c()
	}
}

// SystemPrompt is the moon's system context: who it is and why it exists.
func SystemPrompt(s moonspec.Moon) string {
	var b strings.Builder
	fmt.Fprintf(&b, "You are %s, one of the moons: an AI agent in a team of agents working for the user.\n\n", s.Name)
	fmt.Fprintf(&b, "## Purpose\n%s\n\n", s.Goals.Purpose)
	if s.Custom != nil && s.Custom.Purpose != "" {
		fmt.Fprintf(&b, "## Role: %s\n%s\n\n", s.Role, s.Custom.Purpose)
	}
	b.WriteString("## Tasks\n")
	for _, t := range s.Goals.Tasks {
		fmt.Fprintf(&b, "- %s\n", t)
	}
	b.WriteString("\nStay within this purpose and these tasks. Be concise: every token counts.\n")
	return b.String()
}

// estimate approximates tokens as one per four characters.
func estimate(parts ...string) int {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	return n/4 + 1
}

func (m *Moon) contextTokens(system string) int {
	parts := []string{system, m.summary}
	for _, t := range m.turns {
		parts = append(parts, t.Text)
	}
	return estimate(parts...)
}

func (m *Moon) messages(input string) []provider.Message {
	var msgs []provider.Message
	if m.summary != "" {
		msgs = append(msgs,
			provider.Message{Role: "user", Text: "Summary of our earlier conversation:\n" + m.summary},
			provider.Message{Role: "assistant", Text: "Understood."})
	}
	msgs = append(msgs, m.turns...)
	return append(msgs, provider.Message{Role: "user", Text: input})
}

// shortened is the history of a turn whose context replaces the earlier
// turns (TurnContext.Replace): the summary, if any, every earlier input in
// full (they are the instructions), the last reply, then extra and input.
// The other earlier replies are left out. The last reply goes back as the
// moon's own turn, never inside a user message: text it quoted from a file
// or a tool must not come back with a person's weight. nil when there is no history to
// shorten or extra is empty. Call with m.mu held.
func (m *Moon) shortened(extra []provider.Message, input string) []provider.Message {
	if len(extra) == 0 || (len(m.turns) == 0 && m.summary == "") {
		return nil
	}
	var msgs []provider.Message
	if m.summary != "" {
		msgs = append(msgs,
			provider.Message{Role: "user", Text: "Summary of our earlier conversation:\n" + m.summary},
			provider.Message{Role: "assistant", Text: "Understood."})
	}
	var b strings.Builder
	last := ""
	n := 0
	for _, t := range m.turns {
		switch t.Role {
		case "user":
			n++
			fmt.Fprintf(&b, "<earlier_message n=\"%d\">\n%s\n</earlier_message>\n", n, t.Text)
		case "assistant":
			last = t.Text
		}
	}
	if n > 0 || last != "" {
		text := "Your earlier turns are shortened: the messages you were sent, oldest first. Your last reply follows as your own turn; your other replies are left out.\n\n" + b.String()
		if last == "" {
			last = "Understood."
		}
		msgs = append(msgs, provider.Message{Role: "user", Text: text}, provider.Message{Role: "assistant", Text: last})
	}
	msgs = append(msgs, extra...)
	return append(msgs, provider.Message{Role: "user", Text: input})
}

func texts(msgs []provider.Message) []string {
	out := make([]string, len(msgs))
	for i, m := range msgs {
		out[i] = m.Text
	}
	return out
}

func (m *Moon) turn(ctx context.Context, cancel context.CancelFunc, input string) {
	defer cancel()
	ctx, unguard := m.Guard(ctx)
	defer unguard()
	m.newWatch()
	input = m.watch(watch.Message, i18n.T("your message"), input)
	m.emit(Event{Kind: EventTurnStart, Text: input})
	m.record(store.RoleUser, input, nil)
	reply, usage, err := m.ask(ctx, input)
	reply = m.watch(watch.Reply, i18n.T("its reply"), reply)
	m.finish(ctx, input, reply, usage, err)
}

// access is the moon's access and the folder it applies to (US-37): the
// worker's worktree, or the project. A moon its role keeps from changing
// anything (US-25) only reads. write works only in a worktree; outside one
// every change is asked, as with ask. Call with m.mu held.
func (m *Moon) access() (string, string) {
	access, dir := m.spec.Access, m.role.Worktree
	if access == "" {
		return "", dir
	}
	if m.role.Limited() {
		access = provider.AccessRead
	}
	if dir == "" {
		dir = m.role.Root
		if access == provider.AccessWrite {
			access = provider.AccessAsk
		}
	}
	return access, dir
}

// ask builds the request for input and runs it.
func (m *Moon) ask(ctx context.Context, input string) (string, *provider.Usage, error) {
	if ctx.Err() != nil { // a secret in the message: nothing is sent
		return "", nil, ctx.Err()
	}
	system := SystemPrompt(m.spec)
	treeNote := m.useWorktree(ctx)
	prompt := m.runScripts(ctx, input)
	if ctx.Err() != nil {
		return "", nil, ctx.Err()
	}
	tc := m.turnContext(ctx)
	limit := int(m.spec.Context.CompactAt * float64(m.spec.Context.MaxTokens))
	// The full history compacts when it is over the limit, also when a
	// shortened turn would fit: it is what a turn falls back to when the
	// manifest fails, so it must never grow past the window.
	m.mu.Lock()
	over := m.contextTokens(system)+estimate(input) > limit
	m.mu.Unlock()
	if over {
		m.compact(ctx, system)
	}
	m.mu.Lock()
	var msgs []provider.Message
	if tc.Replace { // deterministic-first US-6: the shortened history, if it fits
		msgs = m.shortened(tc.Messages, prompt)
		if msgs != nil && estimate(append([]string{system, tc.System}, texts(msgs)...)...) > limit {
			msgs = nil
		}
	}
	if tc.Replace && msgs == nil { // what was meant to replace isn't added
		tc.System, tc.Messages = "", nil
	}
	if msgs == nil {
		msgs = m.messages(prompt)
		if len(tc.Messages) > 0 {
			last := msgs[len(msgs)-1]
			msgs = append(append(msgs[:len(msgs)-1], tc.Messages...), last)
		}
	}
	req := provider.Request{Model: m.spec.Model, System: system + treeNote + tc.System, Messages: msgs, Dir: m.role.Worktree}
	req.Access, req.Dir = m.access()
	m.mu.Unlock()
	var mcpNote string
	req.MCP, req.AllowedTools, mcpNote = m.toolSet(ctx)
	req.System += mcpNote
	req.System += m.sessionBrief(ctx, req.MCP)
	m.mu.Lock()
	noTools := m.noTools
	m.mu.Unlock()
	if !provider.PassesMCP(m.drv) || noTools {
		var recalled string
		req.MCP, req.AllowedTools, recalled = m.recallMemory(ctx, req.MCP, req.AllowedTools, input)
		req.System += recalled
	} else if m.tools != nil {
		t := m.tools(input)
		req.MCP = append(req.MCP, t.Servers...)
		req.AllowedTools = append(req.AllowedTools, t.Allowed...)
		req.System += t.System
	}
	reply, usage, err := m.stream(ctx, req, true)
	if len(req.MCP) > 0 && provider.IsCode(err, provider.CodeToolsUnsupported) {
		// A local model without tool calling: from now on this moon gets its
		// memory by recall, like a chat-only provider (basalto US-13).
		m.mu.Lock()
		m.noTools = true
		m.mu.Unlock()
		m.emit(Event{Kind: EventWarning, Text: i18n.Sprintf("%s can't call tools; memory comes by recall and other MCP servers are off", m.spec.Model)})
		var recalled string
		req.MCP, req.AllowedTools, recalled = m.recallMemory(ctx, req.MCP, req.AllowedTools, input)
		req.MCP, req.AllowedTools = nil, nil
		req.System += recalled
		reply, usage, err = m.stream(ctx, req, true)
	}
	return reply, usage, err
}

// finish records the turn and reports how it ended.
func (m *Moon) finish(ctx context.Context, input, reply string, usage *provider.Usage, err error) {
	// Write everything first, then report: once a moon says it is idle or in
	// error, nothing of this turn is still being written.
	var final Event
	next := Idle
	m.mu.Lock()
	m.turns = append(m.turns, provider.Message{Role: "user", Text: input})
	switch {
	case ctx.Err() != nil:
		m.mu.Unlock()
		m.record(store.RoleSystem, "turn cancelled", nil)
		final = Event{Kind: EventCancelled, Text: reply}
	case err != nil:
		m.mu.Unlock()
		final, next = Event{Kind: EventError, Err: err}, Error
		// Only the moon's own budget stops it until it is raised; the
		// project's or a goal's refuses each call on its own
		// (deterministic-first US-4), and raising the moon wouldn't help.
		if isBudget(err) && m.meter.Check() != nil {
			next = BudgetExceeded
		}
	default:
		m.turns = append(m.turns, provider.Message{Role: "assistant", Text: reply})
		m.mu.Unlock()
		m.record(store.RoleAssistant, reply, usage)
		final = Event{Kind: EventTurnDone, Text: reply, Usage: usage}
		if m.afterTurn != nil {
			if err := m.afterTurn(m.spec.Name, reply); err != nil {
				m.emit(Event{Kind: EventWarning, Text: err.Error()})
			}
		}
	}
	m.saveState()
	m.mu.Lock()
	m.cancel = nil
	m.pending = 0
	// Leave Running before reporting, so a Send that follows the end event
	// starts the next turn; the state event still comes after it.
	m.state = next
	m.mu.Unlock()
	m.emit(final)
	m.emit(Event{Kind: EventState, State: next})
}

// turnContext asks Config.Context for this turn's extra context and charges
// its usage to the moon.
func (m *Moon) turnContext(ctx context.Context) TurnContext {
	if m.extra == nil {
		return TurnContext{}
	}
	tc, err := m.extra(ctx, m.spec.Name)
	if err != nil {
		m.emit(Event{Kind: EventWarning, Text: err.Error()})
		if tc.Replace { // a failed context never stands in for the history
			tc = TurnContext{Usage: tc.Usage}
		}
	}
	m.mu.Lock()
	m.usage.In += tc.Usage.In
	m.usage.Out += tc.Usage.Out
	m.usage.CostUSD += tc.Usage.CostUSD
	m.mu.Unlock()
	m.meter.Add(tc.Usage) // a channel summary refresh counts against the budget (US-13)
	return tc
}

// stream runs one provider call. With live set, deltas are emitted.
func (m *Moon) stream(ctx context.Context, req provider.Request, live bool) (string, *provider.Usage, error) {
	if err := m.meter.Preflight(budget.Estimate(req)); err != nil {
		return "", nil, err
	}
	req.Budget = m.meter.Check
	ch, err := m.drv.Stream(ctx, req)
	if err != nil {
		return "", nil, err
	}
	var b strings.Builder
	var usage *provider.Usage
	var perr error
	for e := range ch {
		switch e.Kind {
		case provider.EventTextDelta:
			b.WriteString(e.Text)
			if live {
				m.emit(Event{Kind: EventDelta, Text: e.Text})
			}
		case provider.EventUsage:
			// With backup models (US-22) a turn has one usage per model
			// tried: the turn's usage is their sum, named after the last.
			usage = addUsage(usage, *e.Usage)
			m.mu.Lock()
			m.usage.In += e.Usage.In
			m.usage.Out += e.Usage.Out
			m.usage.CostUSD += e.Usage.CostUSD
			m.mu.Unlock()
			m.meter.Add(*e.Usage)
			m.watchTokens(e.Usage.In + e.Usage.Out)
		case provider.EventToolCall, provider.EventToolResult, provider.EventPermissionRequest, provider.EventWarning:
			m.onToolEvent(e)
		case provider.EventError:
			if e.Err.Code == provider.CodeStreamParse {
				m.emit(Event{Kind: EventWarning, Text: e.Err.Message})
				continue
			}
			perr = e.Err
		}
	}
	if usage == nil && ctx.Err() != nil && (b.Len() > 0 || len(req.Messages) > 0) {
		// Cancelled before the provider reported usage: the call still
		// cost tokens, so count an estimate (chars/4, like the context
		// estimate) rather than nothing, for the totals and the budget.
		in := len(req.System)
		for _, msg := range req.Messages {
			in += len(msg.Text)
		}
		est := provider.Usage{In: in/4 + 1, Out: b.Len()/4 + 1}
		usage = &est
		m.mu.Lock()
		m.usage.In += est.In
		m.usage.Out += est.Out
		m.mu.Unlock()
		m.meter.Add(est)
	}
	if perr == nil && ctx.Err() == nil && b.Len() == 0 {
		perr = &provider.Error{Code: provider.CodeUnavailable, Message: i18n.T("the provider returned an empty reply")}
	}
	return b.String(), usage, perr
}

// compact folds the oldest turns into the rolling summary, keeping the last
// keep_recent_turns turns. A failure is a warning: the turn goes on.
func (m *Moon) compact(ctx context.Context, system string) {
	m.mu.Lock()
	keep := m.spec.Context.KeepRecentTurns
	if keep < 1 {
		keep = 1
	}
	if len(m.turns) <= keep {
		m.mu.Unlock()
		return
	}
	old := append([]provider.Message(nil), m.turns[:len(m.turns)-keep]...)
	recent := append([]provider.Message(nil), m.turns[len(m.turns)-keep:]...)
	prev := m.summary
	m.mu.Unlock()

	var b strings.Builder
	b.WriteString("Summarize this conversation so you can continue it later. Keep decisions, facts, open questions and names of files. Be brief.\n\n")
	if prev != "" {
		fmt.Fprintf(&b, "Earlier summary:\n%s\n\n", prev)
	}
	for _, t := range old {
		fmt.Fprintf(&b, "%s: %s\n\n", t.Role, t.Text)
	}
	summary, _, err := m.stream(ctx, provider.Request{
		Model: m.spec.Model, System: system,
		Messages: []provider.Message{{Role: "user", Text: b.String()}},
	}, false)
	if err != nil || ctx.Err() != nil {
		msg := i18n.T("compaction failed; the turn goes on with the full context")
		if err != nil {
			msg = i18n.Sprintf("compaction failed; the turn goes on with the full context: %v", err)
		}
		m.emit(Event{Kind: EventWarning, Text: msg})
		return
	}
	m.mu.Lock()
	m.summary = summary
	m.turns = recent
	m.mu.Unlock()
	m.record(store.RoleSummary, summary, nil)
	// Turns after the summary are logged again so a restart rebuilds the same window.
	for _, t := range recent {
		m.record(store.Role(t.Role), t.Text, nil)
	}
	m.emit(Event{Kind: EventCompacted, Text: summary, Turns: len(old)})
}

func (m *Moon) record(role store.Role, text string, u *provider.Usage) {
	r := store.Record{TS: m.now().UTC(), SessionID: m.session, Role: role, Text: text}
	if u != nil {
		r.Usage = &store.Usage{In: u.In, Out: u.Out, Cached: u.Cached, CostUSD: u.CostUSD, Estimated: u.Estimated, Model: u.Model}
		for _, t := range u.Tried {
			r.Usage.Tried = append(r.Usage.Tried, store.Usage{In: t.In, Out: t.Out, Cached: t.Cached, CostUSD: t.CostUSD, Estimated: t.Estimated, Model: t.Model})
		}
	}
	if err := m.st.Append(m.spec.Name, r); err != nil {
		m.emit(Event{Kind: EventWarning, Text: i18n.Sprintf("can't write the moon log: %v", err)})
	}
}

func (m *Moon) saveState() {
	m.mu.Lock()
	st := store.State{SessionID: m.session, RollingSummary: m.summary, TokensIn: m.usage.In, TokensOut: m.usage.Out, TotalLimit: m.totalRaise}
	m.mu.Unlock()
	if err := m.st.SaveState(m.spec.Name, st); err != nil {
		m.emit(Event{Kind: EventWarning, Text: i18n.Sprintf("can't save the moon state: %v", err)})
	}
}

// IsBusy reports whether err is ErrBusy.
func IsBusy(err error) bool { return errors.Is(err, ErrBusy) }

// useWorktree looks up the worker's worktree for this turn (US-26): its scripts
// and MCP servers run there. It returns a note for the system prompt. Without a
// worktree the worker keeps to what is marked read_only, in the project.
func (m *Moon) useWorktree(ctx context.Context) string {
	worker := m.role.Enforced && m.role.Role == moonspec.RoleWorker
	if m.tree == nil || !(worker || m.task) {
		return ""
	}
	w, err := m.tree(ctx)
	if err != nil {
		w = Worktree{}
		m.emit(Event{Kind: EventWarning, Text: err.Error()})
	}
	m.role.Worktree = w.Dir
	if m.gate != nil {
		m.gate.Runner.Root = m.role.Root
		if wd, err := m.role.WorkingDir(); err == nil {
			m.gate.Runner.Root = wd
		}
	}
	if w.Dir == "" {
		return ""
	}
	note := fmt.Sprintf("\n## Worktree\nYour scripts and MCP servers run in your own git worktree, %s, on branch %s. Change files only there.\n", w.Dir, w.Branch)
	if w.Brief != "" {
		note += "\n## Your stream\nYou are assigned this part of the project's plan. Work only on its tasks. The plan folder isn't in your worktree.\n\n" + w.Brief
	}
	return note
}

// runScripts runs the matching declared scripts and returns the prompt for
// this call: their trimmed output, then the user's input. Only this call sees
// the output; the turn history keeps the input alone.
func (m *Moon) runScripts(ctx context.Context, input string) string {
	if m.gate == nil {
		return input
	}
	rans := m.gate.Run(ctx, input)
	if len(rans) == 0 {
		return input
	}
	block := m.watch(watch.Result, i18n.T("a script's output"), scripts.Block(rans))
	m.record(store.RoleScript, block, nil)
	for _, r := range rans {
		m.emit(Event{Kind: EventScript, Text: scriptNote(r)})
	}
	return block + "\n## Message\n" + input
}

func scriptNote(r scripts.Ran) string {
	switch {
	case r.Declined:
		return i18n.Sprintf("script %s not run: %s", r.Script.Name, r.Note)
	case r.Result.TimedOut:
		return i18n.Sprintf("script %s timed out after %s", r.Script.Name, r.Result.Duration.Round(time.Millisecond))
	case r.Result.ExitCode != 0:
		return i18n.Sprintf("script %s failed with exit %d", r.Script.Name, r.Result.ExitCode)
	}
	return i18n.Sprintf("script %s ran in %s", r.Script.Name, r.Result.Duration.Round(time.Millisecond))
}

// addUsage adds u to the turn's usage so far. When a backup model ran, the
// models that failed before it are kept in Tried.
func addUsage(sum *provider.Usage, u provider.Usage) *provider.Usage {
	if sum == nil {
		return &u
	}
	out := *sum
	if out.Model != u.Model {
		own := *sum // the previous model's part alone
		own.Tried = nil
		for _, t := range sum.Tried {
			own.In, own.Out, own.Cached, own.CostUSD = own.In-t.In, own.Out-t.Out, own.Cached-t.Cached, own.CostUSD-t.CostUSD
		}
		out.Tried = append(append([]provider.Usage(nil), sum.Tried...), own)
	}
	out.In += u.In
	out.Out += u.Out
	out.Cached += u.Cached
	out.CostUSD += u.CostUSD
	out.Estimated = out.Estimated || u.Estimated
	out.Model, out.Backup = u.Model, u.Backup
	return &out
}

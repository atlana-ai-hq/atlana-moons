package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

// CallTimeout bounds one request to the server.
const CallTimeout = 60 * time.Second

// ErrDetached means the connection to the server is gone.
var ErrDetached = i18n.Sentinel("the connection to the server closed")

// Remote is a session served by `moons serve`, over any stream (a Unix
// socket, or ssh running `moons attach --stdio`).
type Remote struct {
	host string
	c    *conn

	mu       sync.Mutex
	calls    map[string]chan Envelope
	seq      int
	moons    []*remoteMoon
	chans    []ChannelInfo
	subs     map[string]map[int]chan bus.ChannelMsg
	subSeq   int
	groups   map[string]group.Info
	order    []string
	limits   group.Limits
	scripts  map[string]context.CancelFunc
	answered map[string]bool
	perms    map[string]openPerm // permissions this client was asked for, by request; only the reader uses it

	auto     bool                   // the server runs with --auto-approve (US-41)
	tmu      sync.Mutex             // guards tasks and torder
	tasks    map[string]*remoteTask // delegated tasks by id (US-39)
	torder   []string
	tupdates chan tui.TaskUpdate

	goals    bool          // the server has /goal (US-42)
	pmu      sync.Mutex    // guards plans
	plans    []tui.GoalAsk // waiting, oldest first
	pupdates chan tui.GoalAsk

	clock       time.Duration    // this machine's clock minus the server's
	hasOverview bool             // the server has an overview (v13)
	overview    mission.Overview // guarded by mu

	approvals *tui.ScriptApprovals
	gevents   chan group.Event
	done      chan struct{}
	closeOnce sync.Once
	err       error
	waiting   int // approvals that waited when this client connected
}

// Dial says hello on rw and waits for the server's snapshot.
func Dial(rw io.ReadWriteCloser, client, host string) (*Remote, error) {
	r := &Remote{host: host, c: newConn(rw, maxServerLine), calls: map[string]chan Envelope{},
		subs: map[string]map[int]chan bus.ChannelMsg{}, groups: map[string]group.Info{},
		scripts: map[string]context.CancelFunc{}, answered: map[string]bool{}, perms: map[string]openPerm{},
		approvals: tui.NewScriptApprovals(), gevents: make(chan group.Event, 256), done: make(chan struct{}),
		tasks: map[string]*remoteTask{}, tupdates: make(chan tui.TaskUpdate, 1024), pupdates: make(chan tui.GoalAsk, 256)}
	if err := r.c.send("", TypeHello, Hello{Client: client}, ""); err != nil {
		rw.Close()
		return nil, err
	}
	w, err := r.c.read()
	// The server registers a client before it takes the snapshot, so an
	// event may come before the welcome. The snapshot has it, or not yet if it
	// is a moon's: those wait until the snapshot is loaded.
	var early []Envelope
	for skipped := 0; err == nil && w.V == Version && w.Type != TypeWelcome && w.Type != TypeRefused && w.ID == "" && skipped < 4096; skipped++ {
		if w.Type == TypeMoon || w.Type == TypeDecided {
			early = append(early, w)
		}
		w, err = r.c.read()
	}
	if err != nil {
		rw.Close()
		if errors.Is(err, io.EOF) {
			return nil, i18n.New("the server closed the connection before answering")
		}
		return nil, err
	}
	if w.Type == TypeRefused {
		rw.Close()
		if w.V != Version { // an older server words it from its own side
			return nil, versionError(Version, w.V)
		}
		return nil, errors.New(w.Err)
	}
	if w.V != Version {
		rw.Close()
		return nil, versionError(Version, w.V)
	}
	if w.Type != TypeWelcome {
		rw.Close()
		return nil, i18n.Errorf("unexpected %q from the server", w.Type)
	}
	var snap Snapshot
	if err := json.Unmarshal(w.Body, &snap); err != nil {
		rw.Close()
		return nil, err
	}
	r.load(snap)
	go func() {
		for _, e := range early {
			if e.Type == TypeDecided && !r.asks(e) {
				continue // of a question this client never had
			}
			r.dispatch(e)
		}
		r.readLoop()
	}()
	return r, nil
}

func (r *Remote) load(s Snapshot) {
	r.clock = time.Since(s.Now)
	if s.Overview != nil {
		r.hasOverview = true
		r.onOverview(OverviewMsg{Overview: s.Overview})
	}
	r.limits = s.Limits
	r.auto = s.Auto
	r.goals, r.plans = s.Goals, s.Plans
	r.chans = s.Channels
	for _, mi := range s.Moons {
		r.moons = append(r.moons, r.newMoon(mi.Spec.Name, mi))
	}
	for _, ti := range s.Tasks {
		r.task(ti)
	}
	for _, g := range s.Groups {
		r.setGroup(g)
	}
	r.waiting = len(s.Approvals)
	for _, a := range s.Approvals {
		r.onApproval(a)
	}
}

func (r *Remote) setGroup(g group.Info) {
	if _, ok := r.groups[g.ID]; !ok {
		r.order = append(r.order, g.ID)
	}
	r.groups[g.ID] = g
}

// Done is closed when the connection ends; Err says why.
func (r *Remote) Done() <-chan struct{} { return r.done }

// ErrClosed is Err when the connection just ended: the server stopped, or
// ssh or the network went away. Close, a detach, isn't an error.
var ErrClosed = errors.New("the connection closed")

// Err is why the connection ended (nil for a clean detach).
func (r *Remote) Err() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.err
}

func (r *Remote) finish(err error) {
	r.closeOnce.Do(func() {
		r.mu.Lock()
		r.err = err
		for _, ch := range r.calls {
			close(ch)
		}
		r.calls = map[string]chan Envelope{}
		for _, cancel := range r.scripts {
			cancel()
		}
		r.mu.Unlock()
		r.c.rw.Close()
		close(r.done)
	})
}

func (r *Remote) readLoop() {
	for {
		e, err := r.c.read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = ErrClosed
			}
			r.finish(err)
			return
		}
		r.dispatch(e)
	}
}

func (r *Remote) dispatch(e Envelope) {
	switch e.Type {
	case TypeResult:
		r.mu.Lock()
		ch, ok := r.calls[e.ID]
		delete(r.calls, e.ID)
		r.mu.Unlock()
		if ok {
			ch <- e
		}
	case TypeMoon:
		var u MoonUpdate
		if json.Unmarshal(e.Body, &u) != nil {
			return
		}
		if m := r.anyMoon(u.Event.Moon); m != nil {
			if u.Seq != 0 && u.Seq <= m.seen {
				return // the snapshot had it
			}
			m.seen = max(m.seen, u.Seq)
			u.Event.At = r.here(u.Event.At)
			m.mu.Lock()
			m.state, m.usage = u.State, u.Total
			m.mu.Unlock()
			if _, dup := r.perms[u.Event.PermID]; dup {
				return // the snapshot asked already
			}
			m.events <- r.event(u.Event, u.Event.PermID)
		}
	case TypeTask:
		var t TaskMsg
		if json.Unmarshal(e.Body, &t) == nil {
			r.onTask(t)
		}
	case TypeGoalAsk:
		var a tui.GoalAsk
		if json.Unmarshal(e.Body, &a) == nil {
			r.onPlan(a)
		}
	case TypeOverview:
		var o OverviewMsg
		if json.Unmarshal(e.Body, &o) == nil {
			r.onOverview(o)
		}
	case TypeChannel:
		var p ChannelPost
		if json.Unmarshal(e.Body, &p) != nil {
			return
		}
		r.mu.Lock()
		subs := make([]chan bus.ChannelMsg, 0, len(r.subs[p.Channel]))
		for _, s := range r.subs[p.Channel] {
			subs = append(subs, s)
		}
		r.mu.Unlock()
		for _, s := range subs {
			select {
			case s <- p.Msg:
			default: // a stuck subscriber drops messages rather than stall the session
			}
		}
	case TypeChannels:
		var cs []ChannelInfo
		if json.Unmarshal(e.Body, &cs) == nil {
			r.mu.Lock()
			r.chans = cs
			r.mu.Unlock()
		}
	case TypeGroup:
		var g GroupEvent
		if json.Unmarshal(e.Body, &g) != nil {
			return
		}
		if g.Info.ID != "" {
			r.mu.Lock()
			r.setGroup(g.Info)
			r.mu.Unlock()
		}
		r.gevents <- g.Event()
	case TypeApproval:
		var a Approval
		if json.Unmarshal(e.Body, &a) == nil {
			r.mu.Lock()
			r.onApproval(a)
			r.mu.Unlock()
		}
	case TypeDecided:
		var d Decided
		if json.Unmarshal(e.Body, &d) != nil {
			return
		}
		r.mu.Lock()
		cancel, ok := r.scripts[d.RequestID]
		delete(r.scripts, d.RequestID)
		mine := r.answered[d.RequestID]
		perm, asked := r.perms[d.RequestID]
		delete(r.perms, d.RequestID)
		r.mu.Unlock()
		if asked {
			close(perm.done) // the view drops the question
		}
		if ok {
			cancel()
		}
		if !mine && !d.Expired {
			r.noteDecided(d, perm.moon)
		}
	}
}

// asks reports whether e decides a permission question this client has.
func (r *Remote) asks(e Envelope) bool {
	var d Decided
	if json.Unmarshal(e.Body, &d) != nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.perms[d.RequestID]
	return ok
}

// openPerm is a permission that waits: whose, and what tells that it's over.
type openPerm struct {
	moon *remoteMoon
	done chan struct{}
}

// event is a moon's event for this TUI; a permission in it ends when the
// server says it is decided.
func (r *Remote) event(w MoonEvent, id string) moon.Event {
	e := w.Event(r.replier(id))
	if e.Perm != nil {
		done := make(chan struct{})
		e.Perm.Done = done
		r.perms[id] = openPerm{moon: r.anyMoon(w.Moon), done: done}
	}
	return e
}

// noteDecided tells this TUI that another client answered first: in the chat
// of the moon that asked, when it is known.
func (r *Remote) noteDecided(d Decided, m *remoteMoon) {
	if m == nil {
		if len(r.moons) == 0 {
			return
		}
		m = r.moons[0]
	}
	text := i18n.T("another attached terminal denied an approval request")
	if d.Allow {
		text = i18n.T("another attached terminal allowed an approval request")
	}
	m.events <- moon.Event{Moon: m.name, Kind: moon.EventWarning, Text: text, At: time.Now()}
}

// onApproval asks this TUI; called with r.mu held.
func (r *Remote) onApproval(a Approval) {
	switch a.Kind {
	case ApprovalScript:
		if a.Script == nil {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		r.scripts[a.ID] = cancel
		req := *a.Script
		go func() {
			ok, err := r.approvals.Approve(ctx, req)
			if err != nil {
				return // decided elsewhere, or detached
			}
			r.answer(a.ID, ok)
		}()
	case ApprovalPermission:
		// Live permissions arrive as moon events; this is one waiting from
		// before this client attached.
		if a.Perm == nil {
			return
		}
		if m := r.anyMoon(a.Perm.Moon); m != nil {
			ev := r.event(*a.Perm, a.ID)
			ev.At = r.here(ev.At)
			m.events <- ev
		}
	}
}

func (r *Remote) replier(id string) func(bool) {
	if id == "" {
		return nil
	}
	return func(allow bool) { r.answer(id, allow) }
}

func (r *Remote) answer(id string, allow bool) {
	r.mu.Lock()
	r.answered[id] = true
	r.mu.Unlock()
	go func() { _ = r.call(ReqAnswer, Answer{RequestID: id, Allow: allow}, nil) }()
}

// refusal is the server's own answer that a request failed.
type refusal string

func (r refusal) Error() string { return string(r) }

// Refused reports whether err is the server's answer. Any other error leaves
// open whether the server did what was asked.
func Refused(err error) bool {
	var r refusal
	return errors.As(err, &r)
}

// call sends a request and waits for its result.
func (r *Remote) call(typ string, req, out any) error {
	r.mu.Lock()
	select {
	case <-r.done:
		r.mu.Unlock()
		return ErrDetached
	default:
	}
	r.seq++
	id := strconv.Itoa(r.seq)
	ch := make(chan Envelope, 1)
	r.calls[id] = ch
	r.mu.Unlock()
	if err := r.c.send(id, typ, req, ""); err != nil {
		r.finish(err)
		return ErrDetached
	}
	select {
	case e, ok := <-ch:
		if !ok {
			return ErrDetached
		}
		if e.Err != "" {
			return refusal(e.Err)
		}
		if out != nil && len(e.Body) > 0 {
			return json.Unmarshal(e.Body, out)
		}
		return nil
	case <-time.After(CallTimeout):
		r.mu.Lock()
		delete(r.calls, id)
		r.mu.Unlock()
		return i18n.New("the server didn't answer in time")
	}
}

func (r *Remote) moon(name string) *remoteMoon {
	for _, m := range r.moons {
		if m.name == name {
			return m
		}
	}
	return nil
}

// anyMoon is the moon or task named name.
func (r *Remote) anyMoon(name string) *remoteMoon {
	if m := r.moon(name); m != nil {
		return m
	}
	r.tmu.Lock()
	defer r.tmu.Unlock()
	if t, ok := r.tasks[name]; ok {
		return t.remoteMoon
	}
	return nil
}

func (r *Remote) newMoon(name string, mi MoonInfo) *remoteMoon {
	m := &remoteMoon{r: r, name: name, spec: mi.Spec, state: mi.State, usage: mi.Usage, last: r.lastHere(mi.Last), seen: mi.Seq, events: make(chan moon.Event, 1024)}
	for _, w := range mi.Turn[:min(len(mi.Turn), cap(m.events)/2)] { // the server sends fewer
		w.At = r.here(w.At)
		m.events <- w.Event(nil)
	}
	return m
}

// task returns the task ti describes, made if this client didn't have it,
// and reports whether it is new.
func (r *Remote) task(ti TaskInfo) (*remoteTask, bool) {
	r.tmu.Lock()
	defer r.tmu.Unlock()
	if t, ok := r.tasks[ti.ID]; ok {
		return t, false
	}
	t := &remoteTask{remoteMoon: r.newMoon(ti.ID, ti.MoonInfo), of: ti.Of, chat: ti.Chat, status: ti.Status, pending: ti.Pending, host: ti.Host, facts: ti.Facts}
	r.tasks[ti.ID] = t
	r.torder = append(r.torder, ti.ID)
	return t, true
}

// onTask follows a change the server sent.
func (r *Remote) onTask(msg TaskMsg) {
	var t *remoteTask
	if msg.Info != nil {
		t, _ = r.task(*msg.Info)
	} else {
		r.tmu.Lock()
		t = r.tasks[msg.ID]
		r.tmu.Unlock()
	}
	if t != nil {
		t.mu.Lock()
		t.status, t.pending, t.facts = msg.Status, msg.Pending, msg.Facts
		t.mu.Unlock()
	}
	if msg.Removed {
		r.tmu.Lock()
		delete(r.tasks, msg.ID)
		r.torder = slices.DeleteFunc(r.torder, func(id string) bool { return id == msg.ID })
		r.tmu.Unlock()
	}
	u := tui.TaskUpdate{ID: msg.ID, Moon: msg.Moon, Status: msg.Status, Chat: msg.Chat, Report: msg.Report, Removed: msg.Removed, Pending: msg.Pending, Note: msg.Note, Facts: msg.Facts}
	if t != nil && !msg.Removed {
		u.Task = t
	}
	select {
	case r.tupdates <- u:
	default: // the TUI isn't reading
	}
}

// Waiting is how many permissions waited for an answer when this client
// connected.
func (r *Remote) Waiting() int { return r.waiting }

// AutoApproving reports whether the server answers approvals at once; an
// attached TUI can't change it.
func (r *Remote) AutoApproving() bool { return r.auto }

// GoalState lets an attached TUI give the orchestrator goals and answer
// its plans (US-42); nil when the server has no /goal.
func (r *Remote) GoalState() tui.Goals {
	if !r.goals {
		return nil
	}
	return remoteGoals{r}
}

func (r *Remote) onPlan(a tui.GoalAsk) {
	r.pmu.Lock()
	r.plans = slices.DeleteFunc(r.plans, func(p tui.GoalAsk) bool { return p.ID == a.ID })
	if !a.Done {
		r.plans = append(r.plans, a)
	}
	r.pmu.Unlock()
	select {
	case r.pupdates <- a:
	default: // the TUI isn't reading
	}
}

type remoteGoals struct{ r *Remote }

func (g remoteGoals) Orchestrator(to, open string) (string, []string, error) {
	var o Orchestrator
	err := g.r.call(ReqOrchestrator, OrchestratorReq{To: to, Open: open}, &o)
	return o.Name, o.Choose, err
}

func (g remoteGoals) Asks() []tui.GoalAsk {
	g.r.pmu.Lock()
	defer g.r.pmu.Unlock()
	return slices.Clone(g.r.plans)
}

func (g remoteGoals) AskUpdates() <-chan tui.GoalAsk { return g.r.pupdates }

func (g remoteGoals) Resume(id string, budget int) error {
	return g.r.call(ReqGoalResume, GoalResumeReq{ID: id, Budget: budget}, nil)
}

func (g remoteGoals) SetBudget(orch string, tokens int) error {
	return g.r.call(ReqGoalBudget, GoalBudgetReq{Moon: orch, Tokens: tokens}, nil)
}

// StartGoal, StopGoal and ResumeStep implement tui.GoalStepper (US-57).
func (g remoteGoals) StartGoal(id, moon, prompt, parent string, budget int) error {
	return g.r.call(ReqGoalStep, GoalStepReq{Do: "start", ID: id, Moon: moon, Prompt: prompt, Goal: parent, Budget: budget}, nil)
}

func (g remoteGoals) StopGoal(id string) error {
	return g.r.call(ReqGoalStep, GoalStepReq{Do: "stop", ID: id}, nil)
}

func (g remoteGoals) ResumeStep(id string, budget int) error {
	return g.r.call(ReqGoalStep, GoalStepReq{Do: "resume", ID: id, Budget: budget}, nil)
}

func (g remoteGoals) Answer(_ context.Context, id, answer, note string, steps []tui.PlanStep) error {
	return g.r.call(ReqGoalAnswer, GoalAnswerReq{ID: id, Answer: answer, Note: note, Steps: steps}, nil)
}

// Delegator lets an attached TUI delegate and follow tasks (US-39).
func (r *Remote) Delegator() tui.Delegator { return remoteTasks{r} }

type remoteTasks struct{ r *Remote }

func (d remoteTasks) Delegate(_ context.Context, name, prompt, chat string) (tui.Moon, string, error) {
	var res Delegated
	if err := d.r.call(ReqDelegate, DelegateReq{Moon: name, Prompt: prompt, Chat: chat}, &res); err != nil {
		return nil, "", err
	}
	t, _ := d.r.task(res.Task)
	return t, res.Note, nil
}

// StartStep implements tui.StepStarter (US-56).
func (d remoteTasks) StartStep(_ context.Context, id, moon, prompt, goal string) (tui.Moon, string, error) {
	var res Delegated
	if err := d.r.call(ReqTaskStart, TaskStartReq{ID: id, Moon: moon, Prompt: prompt, Goal: goal}, &res); err != nil {
		return nil, "", err
	}
	t, _ := d.r.task(res.Task)
	return t, res.Note, nil
}

// DelegateOn starts the task on a worker of the server's project (US-33).
func (d remoteTasks) DelegateOn(_ context.Context, name, prompt, chat, host string) (tui.Moon, string, error) {
	var res Delegated
	if err := d.r.call(ReqDelegate, DelegateReq{Moon: name, Prompt: prompt, Chat: chat, On: host}, &res); err != nil {
		return nil, "", err
	}
	t, _ := d.r.task(res.Task)
	return t, res.Note, nil
}

func (d remoteTasks) Resolve(_ context.Context, id, name string) (tui.Moon, string, error) {
	var res Delegated
	if err := d.r.call(ReqTaskResolve, TaskResolveReq{Task: id, Moon: name}, &res); err != nil {
		return nil, "", err
	}
	t, _ := d.r.task(res.Task)
	return t, res.Note, nil
}

func (d remoteTasks) Tasks() []tui.Moon {
	d.r.tmu.Lock()
	defer d.r.tmu.Unlock()
	out := make([]tui.Moon, 0, len(d.r.torder))
	for _, id := range d.r.torder {
		out = append(out, d.r.tasks[id])
	}
	return out
}

func (d remoteTasks) Updates() <-chan tui.TaskUpdate { return d.r.tupdates }

func (d remoteTasks) Cancel(_ context.Context, id string) error {
	return d.r.call(ReqTaskCancel, TaskReq{Task: id}, nil)
}

func (d remoteTasks) Discard(_ context.Context, id string) error {
	return d.r.call(ReqTaskDiscard, TaskReq{Task: id}, nil)
}

func (d remoteTasks) Resume(_ context.Context, id string) error {
	return d.r.call(ReqTaskResume, TaskReq{Task: id}, nil)
}

func (d remoteTasks) Approve(_ context.Context, id, commit, note string) (tui.TaskMerge, error) {
	var m tui.TaskMerge
	err := d.r.call(ReqTaskApprove, TaskReq{Task: id, Text: note, Commit: commit}, &m)
	return m, err
}

// Distribute implements tui.Distributor (US-47).
func (d remoteTasks) Distribute(_ context.Context, dry bool) (string, error) {
	var res Distributed
	err := d.r.call(ReqDistribute, DistributeReq{Dry: dry}, &res)
	return res.Text, err
}

// Budget implements tui.Budgeter (deterministic-first US-4).
func (d remoteTasks) Budget(_ context.Context, args []string) (string, error) {
	var res Distributed
	err := d.r.call(ReqBudget, BudgetReq{Args: args}, &res)
	return res.Text, err
}

// Workflow implements tui.Workflower (deterministic-first US-4).
func (d remoteTasks) Workflow(_ context.Context, chat string, args []string) (string, error) {
	var res Distributed
	err := d.r.call(ReqWorkflow, WorkflowReq{Chat: chat, Args: args}, &res)
	return res.Text, err
}

// AnswerGate implements tui.GateAnswerer (mission-control US-3).
func (d remoteTasks) AnswerGate(_ context.Context, approval, run, step string, yes bool, note string) (string, error) {
	var res Distributed
	err := d.r.call(ReqWorkflow, WorkflowReq{Gate: &GateAnswer{Approval: approval, Run: run, Step: step, Yes: yes, Note: note}}, &res)
	return res.Text, err
}

// Remote implements tui.Remoter (US-35).
func (d remoteTasks) Remote(arg string) (string, error) {
	var res Distributed
	err := d.r.call(ReqRemote, RemoteReq{Arg: arg}, &res)
	return res.Text, err
}

func (d remoteTasks) Reject(_ context.Context, id, commit, text string) error {
	return d.r.call(ReqTaskReject, TaskReq{Task: id, Text: text, Commit: commit}, nil)
}

// ReviewTask implements tui.Reviewer (mission-control US-3).
func (d remoteTasks) ReviewTask(_ context.Context, q mission.ReviewRequest) (mission.TaskReview, error) {
	var v mission.TaskReview
	err := d.r.call(ReqTaskReview, q, &v)
	return v, err
}

// TaskReport implements tui.Reporter, with times on this machine's clock.
func (d remoteTasks) TaskReport(_ context.Context, q mission.ReportRequest) (mission.ReportPage, error) {
	var p mission.ReportPage
	err := d.r.call(ReqTaskReport, q, &p)
	p.At = d.r.here(p.At)
	return p, err
}

// Git implements tui.GitReader. Its times are the commits' own.
func (d remoteTasks) Git(_ context.Context, q mission.GitRequest) (mission.GitPage, error) {
	var p mission.GitPage
	err := d.r.call(ReqGit, q, &p)
	return p, err
}

// Evidence implements tui.EvidenceReader, with times on this machine's clock.
func (d remoteTasks) Evidence(_ context.Context, q mission.EvidenceRequest) (mission.EvidencePage, error) {
	var p mission.EvidencePage
	err := d.r.call(ReqEvidence, q, &p)
	for i := range p.Runs {
		p.Runs[i].At = d.r.here(p.Runs[i].At)
	}
	for i := range p.Alerts {
		p.Alerts[i].At = d.r.here(p.Alerts[i].At)
	}
	return p, err
}

// ApproveInto implements tui.Reviewer.
func (d remoteTasks) ApproveInto(_ context.Context, id, commit string, into mission.Target, note string) (tui.TaskMerge, error) {
	var m tui.TaskMerge
	err := d.r.call(ReqTaskApprove, TaskReq{Task: id, Text: note, Commit: commit, Into: &into}, &m)
	return m, err
}

// remoteTask is a task on the server.
type remoteTask struct {
	*remoteMoon
	of, chat string
	host     string            // the worker it runs on (US-33)
	status   string            // guarded by remoteMoon.mu
	pending  bool              // guarded by remoteMoon.mu
	facts    mission.TaskFacts // guarded by remoteMoon.mu
}

// TaskFacts is what the server's record says about the task.
func (t *remoteTask) TaskFacts() mission.TaskFacts {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.facts
}

// TaskHost is the worker the task runs on.
func (t *remoteTask) TaskHost() string { return t.host }

func (t *remoteTask) TaskPending() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.pending
}

func (t *remoteTask) TaskOf() string   { return t.of }
func (t *remoteTask) TaskChat() string { return t.chat }
func (t *remoteTask) TaskStatus() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

// Moons implements Session.
func (r *Remote) Moons() []tui.Moon {
	out := make([]tui.Moon, len(r.moons))
	for i, m := range r.moons {
		out[i] = m
	}
	return out
}

// Channels implements Session.
func (r *Remote) Channels() tui.Channels {
	if len(r.chans) == 0 {
		return nil
	}
	return remoteChannels{r}
}

// Groups implements Session.
func (r *Remote) Groups() tui.Groups { return remoteGroups{r} }

// Limits implements Session.
func (r *Remote) Limits() group.Limits { return r.limits }

// Approvals implements Session.
func (r *Remote) Approvals() *tui.ScriptApprovals { return r.approvals }

// Usage implements Session.
func (r *Remote) Usage() tui.UsageReport {
	return func(by usage.By) ([]usage.Row, error) {
		var rows []usage.Row
		err := r.call(ReqUsage, UsageReq{By: by}, &rows)
		return rows, err
	}
}

// Attached implements Session.
func (r *Remote) Attached() string { return r.host }

// Close detaches; the server keeps running.
func (r *Remote) Close() error {
	r.finish(nil)
	return nil
}

type remoteMoon struct {
	r      *Remote
	name   string // the spec's name, or a task's id
	spec   moonspec.Moon
	mu     sync.Mutex
	state  moon.State
	usage  provider.Usage
	last   moon.Last // its newest event when this client heard of it
	seen   uint64    // the newest event's number; only the read loop uses it
	events chan moon.Event
}

// LastEvent is the moon's newest event from before this client attached;
// later ones arrive through Events.
func (m *remoteMoon) LastEvent() moon.Last { return m.last }

func (m *remoteMoon) Name() string        { return m.name }
func (m *remoteMoon) Spec() moonspec.Moon { return m.spec }
func (m *remoteMoon) State() moon.State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}
func (m *remoteMoon) Usage() provider.Usage {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.usage
}
func (m *remoteMoon) Send(_ context.Context, text string) error {
	return m.r.call(ReqSend, SendReq{Moon: m.name, Text: text}, nil)
}
func (m *remoteMoon) Cancel() {
	go func() { _ = m.r.call(ReqCancel, MoonReq{Moon: m.name}, nil) }()
}
func (m *remoteMoon) Events() <-chan moon.Event { return m.events }

type remoteChannels struct{ r *Remote }

func (c remoteChannels) Channels() []moonspec.Channel {
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	out := make([]moonspec.Channel, len(c.r.chans))
	for i, ch := range c.r.chans {
		out[i] = ch.Channel
	}
	return out
}

func (c remoteChannels) Members(name string) []string {
	c.r.mu.Lock()
	defer c.r.mu.Unlock()
	for _, ch := range c.r.chans {
		if ch.Channel.Name == name {
			return append([]string(nil), ch.Members...)
		}
	}
	return nil
}

func (c remoteChannels) History(name string) ([]bus.ChannelMsg, error) {
	var out []bus.ChannelMsg
	err := c.r.call(ReqHistory, ChannelReq{Channel: name}, &out)
	return out, err
}

func (c remoteChannels) Invite(moonName, ch string) error {
	return c.r.call(ReqInvite, InviteReq{Moon: moonName, Channel: ch}, nil)
}

func (c remoteChannels) Post(ch string, m bus.ChannelMsg) error {
	return c.r.call(ReqPost, ChannelPost{Channel: ch, Msg: m}, nil)
}

func (c remoteChannels) Subscribe(ch string) (<-chan bus.ChannelMsg, func()) {
	out := make(chan bus.ChannelMsg, 256)
	c.r.mu.Lock()
	c.r.subSeq++
	id := c.r.subSeq
	if c.r.subs[ch] == nil {
		c.r.subs[ch] = map[int]chan bus.ChannelMsg{}
	}
	c.r.subs[ch][id] = out
	c.r.mu.Unlock()
	var once sync.Once
	return out, func() {
		once.Do(func() {
			c.r.mu.Lock()
			delete(c.r.subs[ch], id)
			c.r.mu.Unlock()
			close(out)
		})
	}
}

type remoteGroups struct{ r *Remote }

func (g remoteGroups) Open(_ context.Context, s group.Spec) (group.Info, error) {
	var info group.Info
	err := g.r.call(ReqGroupOpen, GroupOpenReq{Spec: s}, &info)
	if err == nil {
		g.r.mu.Lock()
		g.r.setGroup(info)
		g.r.mu.Unlock()
	}
	return info, err
}

func (g remoteGroups) Close(id string, reason group.CloseReason) error {
	return g.r.call(ReqGroupClose, GroupCloseReq{ID: id, Reason: reason}, nil)
}

func (g remoteGroups) Extend(_ context.Context, id string, turns, tokens int) error {
	return g.r.call(ReqGroupExtend, GroupExtendReq{ID: id, Turns: turns, Tokens: tokens}, nil)
}

func (g remoteGroups) Resume(_ context.Context, id string) error {
	return g.r.call(ReqGroupResume, GroupReq{ID: id}, nil)
}

func (g remoteGroups) List() []group.Info {
	g.r.mu.Lock()
	defer g.r.mu.Unlock()
	out := make([]group.Info, 0, len(g.r.order))
	for _, id := range g.r.order {
		out = append(out, g.r.groups[id])
	}
	return out
}

func (g remoteGroups) Get(id string) (group.Info, bool) {
	g.r.mu.Lock()
	defer g.r.mu.Unlock()
	info, ok := g.r.groups[id]
	return info, ok
}

func (g remoteGroups) Transcript(id string) []group.Turn {
	var out []group.Turn
	_ = g.r.call(ReqGroupTranscript, GroupReq{ID: id}, &out)
	return out
}

func (g remoteGroups) Events() <-chan group.Event { return g.r.gevents }

func (g remoteGroups) SummarizeGroup(_ context.Context, id string) error {
	return g.r.call(ReqGroupSummarize, GroupReq{ID: id}, nil)
}

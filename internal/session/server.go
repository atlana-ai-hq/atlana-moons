package session

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// Server shares one Local session with any number of clients (US-16). It
// is the only reader of the session's event streams and fans every event
// out to every client. Approvals go to all clients; the first answer wins.
// With no client attached they wait: nothing is approved by default.
type Server struct {
	Sess *Local
	Log  *slog.Logger

	mu      sync.Mutex
	clients map[*conn]bool
	tasks   map[string]tui.Moon // delegated tasks by id (US-39)
	piped   map[string]bool     // the tasks whose events go out
	pending map[string]*pending // approvals not answered yet, by id
	seq     int
	last    map[string]moon.Last // the newest event of each moon and task
	turns   map[string]*turnLog  // the turn each moon and task is on

	omu           sync.Mutex    // guards overview and resend
	overview      []byte        // the last reading, without its time
	resend        bool          // the next reading goes out whole
	overviewEvery time.Duration // 0: OverviewEvery
}

type pending struct {
	approval Approval
	decide   func(allow bool)
}

// Start reads the session's events until ctx ends.
func (s *Server) Start(ctx context.Context) {
	s.mu.Lock()
	s.clients = map[*conn]bool{}
	s.pending = map[string]*pending{}
	s.tasks = map[string]tui.Moon{}
	s.piped = map[string]bool{}
	s.last = map[string]moon.Last{}
	s.turns = map[string]*turnLog{}
	s.mu.Unlock()
	s.Sess.activity() // kept from now on
	if s.Sess.Overview != nil {
		go s.pumpOverview(ctx)
	}
	for _, m := range s.Sess.MoonList {
		go s.pumpMoon(ctx, m)
	}
	if d := s.Sess.Tasks; d != nil {
		for _, t := range d.Tasks() {
			s.addTask(t)
			s.pipeTask(ctx, t)
		}
		go s.pumpTasks(ctx, d)
	}
	if g := s.Sess.Goals; g != nil {
		go s.pumpPlans(ctx, g)
	}
	if g := s.Sess.GroupManager; g != nil {
		go func() {
			for {
				select {
				case e, ok := <-g.Events():
					if !ok {
						return
					}
					if info, ok := g.Get(e.Group); ok {
						e.Info = info // clients cache group state from events
					}
					s.broadcast(TypeGroup, FromGroupEvent(e))
				case <-ctx.Done():
					return
				}
			}
		}()
	}
	if b := s.Sess.Bus; b != nil {
		for _, c := range b.Channels() {
			msgs, stop := b.Subscribe(c.Name)
			go func(name string) {
				defer stop()
				for {
					select {
					case m, ok := <-msgs:
						if !ok {
							return
						}
						s.broadcast(TypeChannel, ChannelPost{Channel: name, Msg: m})
					case <-ctx.Done():
						return
					}
				}
			}(c.Name)
		}
	}
	if a := s.Sess.ScriptAsk; a != nil {
		go func() {
			for {
				select {
				case req := <-a.Requests():
					r := req
					s.ask(Approval{Kind: ApprovalScript, Script: &r.Request}, func(allow bool) { r.Reply <- allow })
				case <-ctx.Done():
					return
				}
			}
		}()
	}
}

func (s *Server) nextID(prefix string) string {
	s.seq++
	return prefix + strconv.Itoa(s.seq)
}

func (s *Server) pumpMoon(ctx context.Context, m tui.Moon) {
	// An answer changes the moon's state with no event of its own. It's sent
	// from here, in line with the events, so an old state never comes last.
	answered := make(chan moon.Event, 16)
	for {
		select {
		case e := <-answered:
			e.State = m.State()
			s.follow(m.Name(), e)
			s.sendMoon(m.Name(), FromMoonEvent(e, ""), e.State, m.Usage())
		case e, ok := <-m.Events():
			if !ok {
				return
			}
			s.follow(m.Name(), e)
			s.Sess.activity().Follow(e)
			permID := ""
			if e.Perm != nil {
				s.mu.Lock()
				permID = s.nextID("perm-")
				s.mu.Unlock()
				w := FromMoonEvent(e, permID)
				reply, tool := e.Perm.Reply, e.Perm.Tool
				s.register(Approval{ID: permID, Kind: ApprovalPermission, Perm: &w}, func(allow bool) {
					reply(allow)
					select {
					case answered <- moon.Answered(m.Name(), "", tool, allow, time.Now()):
					default: // those on their way read the state when they go
					}
				})
				if done := e.Perm.Done; done != nil {
					go s.expireOn(ctx, permID, done)
				}
			}
			s.sendMoon(m.Name(), FromMoonEvent(e, permID), m.State(), m.Usage())
		case <-ctx.Done():
			return
		}
	}
}

// addTask lets clients name task t in their requests.
func (s *Server) addTask(t tui.Moon) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks[t.Name()] = t
}

// pipeTask sends task t's events to every client, from now on. The clients
// must know t by then: they drop the events of a task they don't know, and a
// permission it asked for would wait with nobody seeing it.
func (s *Server) pipeTask(ctx context.Context, t tui.Moon) {
	s.mu.Lock()
	piped := s.piped[t.Name()]
	s.piped[t.Name()] = true
	s.mu.Unlock()
	if !piped {
		go s.pumpMoon(ctx, t)
	}
}

// pumpTasks sends every task change to every client.
func (s *Server) pumpTasks(ctx context.Context, d tui.Delegator) {
	for {
		select {
		case u, ok := <-d.Updates():
			if !ok {
				return
			}
			msg := TaskMsg{ID: u.ID, Moon: u.Moon, Status: u.Status, Chat: u.Chat, Report: u.Report, Removed: u.Removed, Pending: u.Pending, Note: u.Note, Facts: u.Facts}
			if u.Task != nil {
				s.addTask(u.Task)
				info := s.taskInfo(u.Task)
				msg.Info = &info
			}
			if u.Removed {
				s.mu.Lock()
				delete(s.tasks, u.ID)
				delete(s.piped, u.ID)
				delete(s.last, u.ID)
				delete(s.turns, u.ID)
				s.mu.Unlock()
				s.Sess.activity().Drop(u.ID)
			}
			s.broadcast(TypeTask, msg)
			if u.Task != nil && !u.Removed {
				s.pipeTask(ctx, u.Task)
			}
		case <-ctx.Done():
			return
		}
	}
}

// pumpPlans sends every plan that starts or stops waiting to every client.
func (s *Server) pumpPlans(ctx context.Context, g tui.Goals) {
	for {
		select {
		case a, ok := <-g.AskUpdates():
			if !ok {
				return
			}
			s.broadcast(TypeGoalAsk, a)
		case <-ctx.Done():
			return
		}
	}
}

func (s *Server) goals() (tui.Goals, error) {
	if s.Sess.Goals == nil {
		return nil, i18n.New("goals aren't available in this session")
	}
	return s.Sess.Goals, nil
}

func (s *Server) delegator() (tui.Delegator, error) {
	if s.Sess.Tasks == nil {
		return nil, i18n.New("tasks aren't available in this session")
	}
	return s.Sess.Tasks, nil
}

func (s *Server) register(a Approval, decide func(bool)) {
	s.mu.Lock()
	s.pending[a.ID] = &pending{approval: a, decide: decide}
	s.mu.Unlock()
}

// ask registers a script approval and sends it to every client.
func (s *Server) ask(a Approval, decide func(bool)) {
	s.mu.Lock()
	a.ID = s.nextID("script-")
	s.mu.Unlock()
	s.register(a, decide)
	s.broadcast(TypeApproval, a)
}

// expireOn drops a permission prompt once the call that asked has ended, so
// no client sees or answers a question nobody waits for.
func (s *Server) expireOn(ctx context.Context, id string, done <-chan struct{}) {
	select {
	case <-done:
	case <-ctx.Done():
		return
	}
	s.mu.Lock()
	_, ok := s.pending[id]
	delete(s.pending, id)
	s.mu.Unlock()
	if ok {
		s.broadcast(TypeDecided, Decided{RequestID: id, Expired: true})
	}
}

// answer decides an approval; a late answer (already decided) is ignored.
func (s *Server) answer(a Answer) bool {
	s.mu.Lock()
	p, ok := s.pending[a.RequestID]
	delete(s.pending, a.RequestID)
	s.mu.Unlock()
	if !ok {
		return false
	}
	p.decide(a.Allow)
	s.broadcast(TypeDecided, Decided{RequestID: a.RequestID, Allow: a.Allow})
	return true
}

func (s *Server) broadcast(typ string, body any) {
	s.mu.Lock()
	clients := make([]*conn, 0, len(s.clients))
	for c := range s.clients {
		clients = append(clients, c)
	}
	s.mu.Unlock()
	for _, c := range clients {
		if err := c.send("", typ, body, ""); err != nil {
			s.drop(c)
		}
	}
}

func (s *Server) drop(c *conn) {
	s.mu.Lock()
	delete(s.clients, c)
	s.mu.Unlock()
	c.rw.Close()
}

// Clients is how many clients are attached.
func (s *Server) Clients() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.clients)
}

func (s *Server) snapshot() Snapshot {
	snap := Snapshot{Limits: s.Sess.GroupLimits, Moons: []MoonInfo{}, Channels: []ChannelInfo{}, Groups: []group.Info{}, Approvals: []Approval{}, Overview: s.welcomeOverview()}
	for _, m := range s.Sess.MoonList {
		snap.Moons = append(snap.Moons, s.withTurn(m.Name(), s.moonInfo(m)))
	}
	snap.Channels = s.channels()
	if g := s.Sess.GroupManager; g != nil {
		snap.Groups = append(snap.Groups, g.List()...)
	}
	snap.Auto = s.Sess.AutoApprove
	if g := s.Sess.Goals; g != nil {
		snap.Goals, snap.Plans = true, g.Asks()
	}
	snap.Tasks = []TaskInfo{}
	if d := s.Sess.Tasks; d != nil {
		for _, t := range d.Tasks() {
			ti := s.taskInfo(t)
			ti.MoonInfo = s.withTurn(t.Name(), ti.MoonInfo)
			snap.Tasks = append(snap.Tasks, ti)
		}
	}
	s.mu.Lock()
	for _, p := range s.pending {
		snap.Approvals = append(snap.Approvals, p.approval)
	}
	s.mu.Unlock()
	snap.Now = time.Now()
	return snap
}

func (s *Server) channels() []ChannelInfo {
	out := []ChannelInfo{}
	if b := s.Sess.Bus; b != nil {
		for _, c := range b.Channels() {
			out = append(out, ChannelInfo{Channel: c, Members: b.Members(c.Name)})
		}
	}
	return out
}

// Serve talks to one client until it disconnects. Detaching never stops
// the session.
func (s *Server) Serve(ctx context.Context, rw io.ReadWriteCloser) error {
	c := newConn(rw, maxClientLine)
	defer rw.Close()
	hello, err := c.read()
	if err != nil {
		return err
	}
	if hello.Type != TypeHello {
		_ = c.send("", TypeRefused, nil, i18n.T("expected hello"))
		return i18n.New("expected hello")
	}
	if hello.V != Version {
		// An older client shows this text as it is, so it is worded for that side.
		_ = c.send("", TypeRefused, nil, versionError(hello.V, Version).Error())
		return versionError(Version, hello.V)
	}
	// Register before taking the snapshot, so no event falls between them.
	// The client drops those the snapshot already has, by their number.
	s.mu.Lock()
	s.clients[c] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.clients, c)
		s.mu.Unlock()
	}()
	if s.Log != nil {
		h, _ := decode[Hello](hello)
		s.Log.Info("client attached", "client", h.Client)
	}
	if err := c.send("", TypeWelcome, s.snapshot(), ""); err != nil {
		return err
	}
	answer := func(ctx context.Context, e Envelope) error {
		body, err := s.handle(ctx, e)
		errText := ""
		if err != nil {
			errText = err.Error()
		}
		return c.send(e.ID, TypeResult, body, errText)
	}
	// Reviews only read and can take a while, so one at a time runs beside
	// the other requests: an answer to a question mustn't wait for a diff.
	reviews := make(chan Envelope, 8)
	reading, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		for {
			select {
			case <-reading.Done():
				return
			case e := <-reviews:
				_ = answer(reading, e) // a dead connection ends the loop below
			}
		}
	}()
	for {
		e, err := c.read()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		if slices.Contains(slowReads, e.Type) {
			select {
			case reviews <- e:
			default:
				if err := c.send(e.ID, TypeResult, nil, i18n.T("too many reviews at once; try again")); err != nil {
					return err
				}
			}
			continue
		}
		if err := answer(ctx, e); err != nil {
			return err
		}
	}
}

// slowReads are the requests that only read, and can take a while.
var slowReads = []string{ReqTaskReview, ReqTaskReport, ReqGit, ReqEvidence}

func decode[T any](e Envelope) (T, error) {
	var v T
	if err := json.Unmarshal(e.Body, &v); err != nil {
		return v, i18n.Errorf("bad %s request: %v", e.Type, err)
	}
	return v, nil
}

func (s *Server) moon(name string) (tui.Moon, error) {
	for _, m := range s.Sess.MoonList {
		if m.Name() == name {
			return m, nil
		}
	}
	s.mu.Lock()
	t, ok := s.tasks[name]
	s.mu.Unlock()
	if ok {
		return t, nil
	}
	return nil, i18n.Errorf("there is no moon %q", name)
}

func (s *Server) groups() (tui.Groups, error) {
	if s.Sess.GroupManager == nil {
		return nil, i18n.New("groups aren't available")
	}
	return s.Sess.GroupManager, nil
}

func (s *Server) handle(ctx context.Context, e Envelope) (any, error) {
	switch e.Type {
	case ReqSend:
		r, err := decode[SendReq](e)
		if err != nil {
			return nil, err
		}
		m, err := s.moon(r.Moon)
		if err != nil {
			return nil, err
		}
		return nil, m.Send(ctx, r.Text)
	case ReqCancel:
		r, err := decode[MoonReq](e)
		if err != nil {
			return nil, err
		}
		m, err := s.moon(r.Moon)
		if err != nil {
			return nil, err
		}
		m.Cancel()
		return nil, nil
	case ReqAnswer:
		r, err := decode[Answer](e)
		if err != nil {
			return nil, err
		}
		return s.answer(r), nil
	case ReqDelegate:
		r, err := decode[DelegateReq](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		var t tui.Moon
		var note string
		if r.On != "" { // US-33
			rd, ok := d.(tui.RemoteDelegator)
			if !ok {
				return nil, errors.New(i18n.T("remote workers aren't available in this session"))
			}
			t, note, err = rd.DelegateOn(ctx, r.Moon, r.Prompt, r.Chat, r.On)
		} else {
			t, note, err = d.Delegate(ctx, r.Moon, r.Prompt, r.Chat)
		}
		if err != nil {
			return nil, err
		}
		s.addTask(t) // its events go out once pumpTasks announced it
		return Delegated{Task: s.taskInfo(t), Note: note}, nil
	case ReqTaskStart:
		r, err := decode[TaskStartReq](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		st, ok := d.(tui.StepStarter)
		if !ok {
			return nil, i18n.Errorf("unknown request %q", e.Type)
		}
		t, note, err := st.StartStep(ctx, r.ID, r.Moon, r.Prompt, r.Goal)
		if err != nil {
			return nil, err
		}
		s.addTask(t)
		return Delegated{Task: s.taskInfo(t), Note: note}, nil
	case ReqTaskResolve:
		r, err := decode[TaskResolveReq](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		t, note, err := d.Resolve(ctx, r.Task, r.Moon)
		if err != nil {
			return nil, err
		}
		s.addTask(t) // its events go out once pumpTasks announced it
		return Delegated{Task: s.taskInfo(t), Note: note}, nil
	case ReqOrchestrator:
		r, err := decode[OrchestratorReq](e)
		if err != nil {
			return nil, err
		}
		g, err := s.goals()
		if err != nil {
			return nil, err
		}
		name, choose, err := g.Orchestrator(r.To, r.Open)
		return Orchestrator{Name: name, Choose: choose}, err
	case ReqGoalAnswer:
		r, err := decode[GoalAnswerReq](e)
		if err != nil {
			return nil, err
		}
		g, err := s.goals()
		if err != nil {
			return nil, err
		}
		return nil, g.Answer(ctx, r.ID, r.Answer, r.Note, r.Steps)
	case ReqGoalResume:
		r, err := decode[GoalResumeReq](e)
		if err != nil {
			return nil, err
		}
		g, err := s.goals()
		if err != nil {
			return nil, err
		}
		return nil, g.Resume(r.ID, r.Budget)
	case ReqGoalStep:
		r, err := decode[GoalStepReq](e)
		if err != nil {
			return nil, err
		}
		g, err := s.goals()
		if err != nil {
			return nil, err
		}
		st, ok := g.(tui.GoalStepper)
		if !ok {
			return nil, i18n.Errorf("unknown request %q", e.Type)
		}
		switch r.Do {
		case "start":
			return nil, st.StartGoal(r.ID, r.Moon, r.Prompt, r.Goal, r.Budget)
		case "stop":
			return nil, st.StopGoal(r.ID)
		case "resume":
			return nil, st.ResumeStep(r.ID, r.Budget)
		}
		return nil, i18n.Errorf("unknown request %q", e.Type)
	case ReqGoalBudget:
		r, err := decode[GoalBudgetReq](e)
		if err != nil {
			return nil, err
		}
		g, err := s.goals()
		if err != nil {
			return nil, err
		}
		return nil, g.SetBudget(r.Moon, r.Tokens)
	case ReqTaskCancel, ReqTaskDiscard, ReqTaskResume, ReqTaskApprove, ReqTaskReject:
		r, err := decode[TaskReq](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		switch e.Type {
		case ReqTaskCancel:
			return nil, d.Cancel(ctx, r.Task)
		case ReqTaskDiscard:
			return nil, d.Discard(ctx, r.Task)
		case ReqTaskApprove:
			if r.Into != nil {
				v, ok := d.(tui.Reviewer)
				if !ok {
					return nil, i18n.New("this session can't review tasks")
				}
				return v.ApproveInto(ctx, r.Task, r.Commit, *r.Into, r.Text)
			}
			return d.Approve(ctx, r.Task, r.Commit, r.Text)
		case ReqTaskReject:
			return nil, d.Reject(ctx, r.Task, r.Commit, r.Text)
		}
		return nil, d.Resume(ctx, r.Task)
	case ReqTaskReview:
		r, err := decode[mission.ReviewRequest](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		v, ok := d.(tui.Reviewer)
		if !ok {
			return nil, i18n.New("this session can't review tasks")
		}
		return v.ReviewTask(ctx, r)
	case ReqTaskReport:
		r, err := decode[mission.ReportRequest](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		v, ok := d.(tui.Reporter)
		if !ok {
			return nil, i18n.New("this session can't read task reports")
		}
		return v.TaskReport(ctx, r)
	case ReqGit:
		r, err := decode[mission.GitRequest](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		v, ok := d.(tui.GitReader)
		if !ok {
			return nil, i18n.New("this session can't read Git")
		}
		return v.Git(ctx, r)
	case ReqEvidence:
		r, err := decode[mission.EvidenceRequest](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		v, ok := d.(tui.EvidenceReader)
		if !ok {
			return nil, i18n.New("this session can't read saved runs and alerts")
		}
		return v.Evidence(ctx, r)
	case ReqActivity:
		r, err := decode[mission.ActivityRequest](e)
		if err != nil {
			return nil, err
		}
		return s.Sess.activity().Activity(ctx, r)
	case ReqRemote:
		r, err := decode[RemoteReq](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		rd, ok := d.(tui.Remoter)
		if !ok {
			return nil, i18n.New("remote PRs aren't available in this session")
		}
		text, err := rd.Remote(r.Arg)
		if err != nil {
			return nil, err
		}
		return Distributed{Text: text}, nil
	case ReqBudget:
		r, err := decode[BudgetReq](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		bd, ok := d.(tui.Budgeter)
		if !ok {
			return nil, i18n.New("budgets aren't available in this session")
		}
		text, err := bd.Budget(ctx, r.Args)
		if err != nil {
			return nil, err
		}
		return Distributed{Text: text}, nil
	case ReqWorkflow:
		r, err := decode[WorkflowReq](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		if g := r.Gate; g != nil {
			ga, ok := d.(tui.GateAnswerer)
			if !ok || g.Approval == "" {
				return nil, i18n.New("workflows aren't available in this session")
			}
			text, err := ga.AnswerGate(ctx, g.Approval, g.Run, g.Step, g.Yes, g.Note)
			if err != nil {
				return nil, err
			}
			return Distributed{Text: text}, nil
		}
		wd, ok := d.(tui.Workflower)
		if !ok {
			return nil, i18n.New("workflows aren't available in this session")
		}
		text, err := wd.Workflow(ctx, r.Chat, r.Args)
		if err != nil {
			return nil, err
		}
		return Distributed{Text: text}, nil
	case ReqDistribute:
		r, err := decode[DistributeReq](e)
		if err != nil {
			return nil, err
		}
		d, err := s.delegator()
		if err != nil {
			return nil, err
		}
		dd, ok := d.(tui.Distributor)
		if !ok {
			return nil, i18n.New("this server can't distribute streams")
		}
		text, err := dd.Distribute(ctx, r.Dry)
		if err != nil {
			// The text says what started before the error.
			return nil, errors.New(strings.TrimSpace(text + "\n" + err.Error()))
		}
		return Distributed{Text: text}, nil
	case ReqUsage:
		r, err := decode[UsageReq](e)
		if err != nil {
			return nil, err
		}
		if s.Sess.Report == nil {
			return nil, i18n.New("usage isn't available")
		}
		return s.Sess.Report(r.By)
	}
	if b := s.Sess.Bus; b != nil {
		switch e.Type {
		case ReqHistory:
			r, err := decode[ChannelReq](e)
			if err != nil {
				return nil, err
			}
			return b.History(r.Channel)
		case ReqInvite:
			r, err := decode[InviteReq](e)
			if err != nil {
				return nil, err
			}
			if err := b.Invite(r.Moon, r.Channel); err != nil {
				return nil, err
			}
			s.broadcast(TypeChannels, s.channels())
			return nil, nil
		case ReqPost:
			r, err := decode[ChannelPost](e)
			if err != nil {
				return nil, err
			}
			if err := s.decidedProposal(b, r); err != nil {
				return nil, err
			}
			return nil, b.Post(r.Channel, r.Msg)
		}
	}
	g, err := s.groups()
	if err != nil {
		return nil, err
	}
	switch e.Type {
	case ReqGroupOpen:
		r, err := decode[GroupOpenReq](e)
		if err != nil {
			return nil, err
		}
		return g.Open(ctx, r.Spec)
	case ReqGroupClose:
		r, err := decode[GroupCloseReq](e)
		if err != nil {
			return nil, err
		}
		return nil, g.Close(r.ID, r.Reason)
	case ReqGroupExtend:
		r, err := decode[GroupExtendReq](e)
		if err != nil {
			return nil, err
		}
		return nil, g.Extend(ctx, r.ID, r.Turns, r.Tokens)
	case ReqGroupResume:
		r, err := decode[GroupReq](e)
		if err != nil {
			return nil, err
		}
		return nil, g.Resume(ctx, r.ID)
	case ReqGroupTranscript:
		r, err := decode[GroupReq](e)
		if err != nil {
			return nil, err
		}
		return g.Transcript(r.ID), nil
	case ReqGroupSummarize:
		r, err := decode[GroupReq](e)
		if err != nil {
			return nil, err
		}
		return nil, g.SummarizeGroup(ctx, r.ID)
	}
	return nil, i18n.Errorf("unknown request %q", e.Type)
}

// decidedProposal refuses a second decision on a group proposal: the first
// client to answer wins.
func (s *Server) decidedProposal(b tui.Channels, r ChannelPost) error {
	p := r.Msg.Proposal
	if p == nil || p.Status == bus.ProposalPending || r.Msg.From != bus.User {
		return nil
	}
	hist, err := b.History(r.Channel)
	if err != nil {
		return nil
	}
	status := bus.ProposalStatus("")
	for _, m := range hist {
		if m.Proposal != nil && m.Proposal.ID == p.ID {
			status = m.Proposal.Status
		}
	}
	if status != "" && status != bus.ProposalPending {
		return i18n.Errorf("that group proposal was already %s", status)
	}
	return nil
}

package cli

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// Codes /goal answers with when there is no orchestrator to give it to.
const (
	CodeOrchestratorMissing     = "orchestrator_missing"
	CodeOrchestratorToolsNeeded = moonspec.CodeOrchestratorToolsNeeded
)

// orchCommand is how a model's CLI starts the orchestrator's MCP server:
// this same binary. nil when the path is unknown. A var for the live test,
// which runs a built moons.
var orchCommand = func() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return []string{exe, "orchestrator-mcp"}
}

// orchestratorMCP runs `moons orchestrator-mcp --socket <path>`, the MCP
// server of the orchestrator's tools. It is internal: the model's CLI
// starts it.
func (a *App) orchestratorMCP(args []string) int {
	fs := flag.NewFlagSet("orchestrator-mcp", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	socket := fs.String("socket", "", "")
	if fs.Parse(args) != nil || *socket == "" {
		a.errorf(i18n.T("orchestrator-mcp needs --socket"))
		return ExitError
	}
	call := func(r orchmcp.Request) orchmcp.Result { return orchmcp.Forward(*socket, r) }
	if err := orchmcp.Serve(a.Stdin, a.Stdout, call); err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	return ExitOK
}

// goalsDir is where the project's goals live.
func (a *App) goalsDir() goal.Store {
	return goal.Store{Dir: filepath.Join(a.Env.Cwd, ".moons", "state")}
}

// appGoals is the project's orchestrators for the TUI and `moons serve`
// (US-42): one goals runtime each, by name (US-52), and the plans they
// wait on, in one stream.
type appGoals struct {
	a       *App
	log     *slog.Logger
	updates chan tui.GoalAsk
	tasks   *appTasks // set once, before the first turn
	orchs   map[string]*orchGoals
	names   []string       // orchs' names, sorted
	def     string         // moons.yaml orchestrator.default, valid or ""
	why     error          // why there is none, when names is empty
	bg      sync.WaitGroup // alerts being handed to a planner
	lock    *goalsLock     // says that this session's goals may wait; see restore
}

// orchGoals is one orchestrator (US-42): its planner, the socket its tools
// reach, and its turns.
type orchGoals struct {
	g       *appGoals
	planner *goal.Planner
	ln      *orchmcp.Listener
	turns   chan orchTurn // the orchestrator's turns from moons, in order (US-43)
	stop    chan struct{}
	done    chan struct{} // closed when deliver has returned
	name    string        // the orchestrator's moon file, valid

	mu      sync.Mutex
	running bool       // its moon runs in this session
	why     error      // why it doesn't
	orch    *moon.Moon // its moon, once running
}

// orchTurn is a turn for an orchestrator: its text or, with ask set, what ask
// returns once the orchestrator is free ("" for none).
type orchTurn struct {
	text string
	ask  func() (text string, ready bool)
}

// notifyPoll is how often a turn for the orchestrator checks it is free.
var notifyPoll = 100 * time.Millisecond

// Codes of choosing an orchestrator (US-52).
const (
	CodeUnknownOrchestrator = moonspec.CodeUnknownOrchestrator
	CodeOrchestratorChoose  = "orchestrator_choose"
)

// newGoals finds the project's orchestrators in res and opens the socket
// each one's tools reach. Their moons still have to start: see tools and
// started.
func (a *App) newGoals(log *slog.Logger, res *moonspec.Result, queue *approve.Queue) *appGoals {
	g := &appGoals{a: a, log: log, updates: make(chan tui.GoalAsk, 256), orchs: map[string]*orchGoals{}}
	g.why = errors.New(CodeOrchestratorMissing + ": " + i18n.T("this project has no orchestrator; create one with `moons new` (role orchestrator, on a claude or openai subscription)"))
	for _, l := range res.Moons {
		if !l.Moon.RoleEnforced() || l.Moon.EffectiveRole() != moonspec.RoleOrchestrator {
			continue
		}
		if !l.Valid {
			if len(g.names) == 0 && hasCode(res, l, CodeOrchestratorToolsNeeded) {
				g.why = errors.New(CodeOrchestratorToolsNeeded + ": " + moonspec.OrchestratorToolsNeeded(l.Moon))
			}
			continue
		}
		o, err := g.open(l.Moon.Name, queue, res.Settings.Tasks.GoalBudget)
		if err != nil {
			log.Warn("orchestrator tools", "moon", l.Moon.Name, "err", err.Error())
			if len(g.names) == 0 {
				g.why = errors.New(CodeOrchestratorMissing + ": " + i18n.Sprintf("can't open the orchestrator's tools: %v", err))
			}
			continue
		}
		g.orchs[o.name] = o
		g.names = append(g.names, o.name)
	}
	if len(g.names) > 0 {
		g.why = nil
	}
	sort.Strings(g.names)
	if _, ok := g.orchs[res.Settings.Orchestrator.Default]; ok {
		g.def = res.Settings.Orchestrator.Default
	}
	return g
}

// open starts the goals runtime of the orchestrator named name.
func (g *appGoals) open(name string, queue *approve.Queue, budget int) (*orchGoals, error) {
	o := &orchGoals{g: g, name: name, turns: make(chan orchTurn, 64), stop: make(chan struct{}), done: make(chan struct{})}
	o.planner = goal.NewPlanner()
	o.planner.Store, o.planner.Queue, o.planner.Moon = g.a.goalsDir(), queue, name
	o.planner.Templates, o.planner.Known = o.templates, o.known
	o.planner.Start, o.planner.Task, o.planner.Notify = o.startTask, g.taskInfo, o.notify
	o.planner.Exists, o.planner.WriteMoon, o.planner.AddWatcher = g.exists, g.writeMoon, o.addWatcher
	o.planner.DefaultBudget, o.planner.Tree = budget, tree{g}
	o.planner.Later, o.planner.Closed = o.later, g.closed
	ln, err := orchmcp.Listen("", o.planner.Handle)
	if err != nil {
		return nil, err
	}
	o.ln = ln
	go o.pump()
	go o.deliver()
	return o, nil
}

// each runs f on every orchestrator, in name order.
func (g *appGoals) each(f func(*orchGoals)) {
	if g == nil {
		return
	}
	for _, n := range g.names {
		f(g.orchs[n])
	}
}

// hasCode reports whether res has an issue with code for l's file.
func hasCode(res *moonspec.Result, l moonspec.Loaded, code string) bool {
	file := filepath.Join(l.Dir, "moon.yaml")
	for _, is := range res.Issues {
		if is.Code == code && is.File == file {
			return true
		}
	}
	return false
}

// orch is the orchestrator named name, or nil.
func (g *appGoals) orch(name string) *orchGoals {
	if g == nil {
		return nil
	}
	return g.orchs[name]
}

// tools is what the moon named name gets on each turn: its orchestrator's
// tools, or nil for a moon that isn't an orchestrator.
func (g *appGoals) tools(name string) func(string) moon.Tools {
	o := g.orch(name)
	if o == nil {
		return nil
	}
	return func(input string) moon.Tools {
		if !strings.HasPrefix(input, "moons: ") { // a turn from moons isn't the user's request
			o.planner.SetRequest(input)
		}
		return moon.Tools{Servers: orchmcp.Servers(orchCommand(), o.ln.Socket()), Allowed: orchmcp.Allowed(), System: orchmcp.Brief}
	}
}

// started records that an orchestrator's moon runs, or why it doesn't.
func (g *appGoals) started(name string, m *moon.Moon, err error) {
	o := g.orch(name)
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.running, o.orch = err == nil, m
	if err != nil {
		o.why = errors.New(CodeOrchestratorMissing + ": " + i18n.Sprintf("the orchestrator %s isn't running: %v", name, err))
	}
}

// close ends waiting plans, removes the sockets and waits until no turn
// from moons can start: shutdown settles the moons after this.
func (g *appGoals) close() {
	g.each(func(o *orchGoals) {
		_ = o.ln.Close()
		close(o.stop)
		<-o.done
	})
	if g != nil {
		g.lock.close()
	}
}

// notify queues a turn for the orchestrator.
func (o *orchGoals) notify(text string) {
	select {
	case o.turns <- orchTurn{text: text}:
	default:
		o.g.log.Warn("orchestrator turn dropped", "moon", o.name)
	}
}

// later queues ask for when the orchestrator is free. Unlike a text it is
// never dropped: a goal waits for it.
func (o *orchGoals) later(ask func() (string, bool)) {
	t := orchTurn{ask: ask}
	select {
	case o.turns <- t:
	default:
		go func() {
			select {
			case o.turns <- t:
			case <-o.stop:
			}
		}()
	}
}

// restore closes the goals the last run left waiting, unless another moons
// runs on the project: the goal may wait there. Call it once tasks and moons
// are there, and before the first turn.
func (g *appGoals) restore() {
	if g == nil || len(g.names) == 0 {
		return
	}
	lock, alone, err := lockGoals(g.a.goalsDir().Dir)
	if err != nil { // can't tell, so nothing is closed
		g.log.Warn("goals lock", "err", err.Error())
		return
	}
	g.lock = lock
	if !alone {
		g.a.goalsShared = true
		return
	}
	g.each(func(o *orchGoals) {
		if err := o.planner.Restore(); err != nil {
			g.log.Warn("goals left waiting", "moon", o.name, "err", err.Error())
		}
	})
	if err := lock.share(); err != nil {
		g.log.Warn("goals lock", "err", err.Error())
	}
}

// closed opens the PR of a goal that closed after its last approval, when
// the project has PRs on: publish found the goal still open then.
func (g *appGoals) closed(goalID, taskID string) {
	if g.tasks == nil {
		return
	}
	for range goal.MaxDepth { // the last step is a sub-goal: its last task
		if taskID != "" {
			break
		}
		gl, err := g.a.goalsDir().Get(goalID)
		if err != nil || len(gl.Steps) == 0 {
			return
		}
		last := gl.Steps[len(gl.Steps)-1]
		goalID, taskID = last.GoalID, last.TaskID
	}
	if t, err := g.a.tasksDir().Load(taskID); err == nil {
		g.tasks.publish(t)
	}
}

// deliver gives the orchestrator its turns from moons, one at a time, each
// once it is free: a turn of its own, or one waiting for the user, comes
// first.
func (o *orchGoals) deliver() {
	defer close(o.done)
	for {
		select {
		case <-o.stop:
			return
		case t := <-o.turns:
			select {
			case <-o.stop: // both were ready: quitting wins
				return
			default:
			}
			for !o.send(&t) {
				select {
				case <-o.stop:
					return
				case <-time.After(notifyPoll):
				}
			}
		}
	}
}

// send tries one turn; false means try again later.
func (o *orchGoals) send(t *orchTurn) bool {
	o.mu.Lock()
	m := o.orch
	o.mu.Unlock()
	if m == nil {
		if t.ask != nil { // it may close a goal all the same
			_, ready := t.ask()
			return ready
		}
		o.g.log.Warn("orchestrator turn dropped: it isn't running", "moon", o.name)
		return true
	}
	if s := m.State(); s == moon.Running || s == moon.WaitingApproval {
		return false
	}
	if t.ask != nil {
		text, ready := t.ask()
		if !ready || text == "" {
			return ready
		}
		t.text, t.ask = text, nil // asked once, even if the turn has to wait
	}
	err := m.Send(context.Background(), t.text)
	if errors.Is(err, moon.ErrBusy) {
		return false
	}
	if err != nil {
		o.g.log.Warn("orchestrator turn", "moon", o.name, "err", err.Error())
	}
	return true
}

// startTask starts a step's task: an instance of template, whose reports
// go to the orchestrator's chat.
func (o *orchGoals) startTask(ctx context.Context, goalID, template, prompt string) (string, error) {
	if o.g.tasks == nil {
		return "", errors.New(i18n.T("tasks aren't available in this session"))
	}
	run, _, err := o.g.tasks.start(ctx, template, prompt, task.Parent{Kind: "goal", ID: goalID, Chat: o.name})
	if err != nil {
		return "", err
	}
	return run.Name(), nil
}

// taskInfo is task_status's answer.
func (g *appGoals) taskInfo(id string) (goal.TaskInfo, error) {
	t, err := g.a.tasksDir().Load(id)
	if err != nil {
		return goal.TaskInfo{}, err
	}
	info := goal.TaskInfo{Status: string(t.Status), Report: t.Report, Commits: t.Commits}
	if t.Parent.Kind == "goal" {
		info.Goal = t.Parent.ID
	}
	return info, nil
}

// goalOrch is the orchestrator of goal id, from its goal.json.
func (g *appGoals) goalOrch(id string) *orchGoals {
	if g == nil || id == "" {
		return nil
	}
	gl, err := g.a.goalsDir().Get(id)
	if err != nil {
		return nil
	}
	return g.orch(gl.Orchestrator)
}

// onTask passes a step's task update to its goal's orchestrator, with the
// tokens the task used so far (US-49).
func (g *appGoals) onTask(t task.Task, why string, rejected bool, tokens int) {
	if t.Parent.Kind != "goal" {
		return
	}
	if o := g.goalOrch(t.Parent.ID); o != nil {
		o.planner.OnTask(t.Parent.ID, stepEvent(t, why, rejected, tokens))
	}
}

// stepEvent is t's update for the goal it is a step of. A task resolved by
// another has no merge of its own, but its work is in.
func stepEvent(t task.Task, why string, rejected bool, tokens int) goal.TaskEvent {
	return goal.TaskEvent{Task: t.ID, Moon: t.Moon, Status: string(t.Status), Report: t.Report, Err: why, Rejected: rejected, Tokens: tokens,
		NoMerge: t.Status == task.Approved && t.Merge == "" && t.ResolvedBy == ""}
}

// Resume implements tui.Goals.
func (g *appGoals) Resume(id string, budget int) error {
	o := g.goalOrch(id)
	if o == nil {
		return i18n.Errorf("there is no goal %s", id)
	}
	return o.planner.Resume(id, budget)
}

// StartGoal implements tui.GoalStepper (US-57).
func (g *appGoals) StartGoal(id, moon, prompt, parent string, budget int) error {
	name, _, err := g.Orchestrator(moon, "")
	if err != nil {
		return err
	}
	o := g.orch(name)
	if d := o.planner.DefaultBudget; budget == 0 || d > 0 && d < budget {
		budget = d
	}
	return o.planner.StartForWorkspace(goal.Goal{ID: id, Request: prompt, Budget: budget, Parent: &goal.Ref{Goal: parent, Workspace: true}})
}

// StopGoal implements tui.GoalStepper: no new task of it starts.
func (g *appGoals) StopGoal(id string) error {
	o := g.goalOrch(id)
	if o == nil {
		return i18n.Errorf("there is no goal %s", id)
	}
	o.planner.StopByParent(id)
	return nil
}

// ResumeStep implements tui.GoalStepper.
func (g *appGoals) ResumeStep(id string, budget int) error {
	o := g.goalOrch(id)
	if o == nil {
		return i18n.Errorf("there is no goal %s", id)
	}
	return o.planner.ResumeForWorkspace(id, budget)
}

// SetBudget implements tui.Goals.
func (g *appGoals) SetBudget(orch string, tokens int) error {
	o := g.orch(orch)
	if o == nil {
		return errors.New(i18n.T("goals aren't available in this session"))
	}
	o.planner.SetBudget(tokens)
	return nil
}

func (o *orchGoals) pump() {
	for a := range o.planner.Updates() {
		select {
		case o.g.updates <- planAsk(a):
		default:
			o.g.log.Warn("plan update dropped", "plan", a.ID)
		}
	}
}

// Orchestrator implements tui.Goals: to, else the open chat's
// orchestrator, else orchestrator.default, else the only one; with more
// than one, choose lists them (US-52).
func (g *appGoals) Orchestrator(to, open string) (string, []string, error) {
	to = strings.TrimPrefix(strings.TrimSpace(to), "@")
	var o *orchGoals
	switch {
	case to != "":
		if o = g.orch(to); o == nil {
			return "", nil, errors.New(CodeUnknownOrchestrator + ": " + i18n.Sprintf("%s isn't an orchestrator; the orchestrators are: %s", to, g.list()))
		}
	case g.orch(open) != nil:
		o = g.orch(open)
	case g.def != "":
		o = g.orch(g.def)
	case len(g.names) == 1:
		o = g.orch(g.names[0])
	case len(g.names) == 0:
		return "", nil, g.why
	default:
		return "", slices.Clone(g.names), nil
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.running {
		if o.why != nil {
			return "", nil, o.why
		}
		return "", nil, errors.New(CodeOrchestratorMissing + ": " + i18n.Sprintf("the orchestrator %s isn't running", o.name))
	}
	return o.name, nil, nil
}

// list is the orchestrators' names for a message.
func (g *appGoals) list() string {
	if len(g.names) == 0 {
		return i18n.T("none")
	}
	return strings.Join(g.names, ", ")
}

// Asks implements tui.Goals.
func (g *appGoals) Asks() []tui.GoalAsk {
	var out []tui.GoalAsk
	g.each(func(o *orchGoals) {
		for _, a := range o.planner.Waiting() {
			out = append(out, planAsk(a))
		}
	})
	return out
}

// AskUpdates implements tui.Goals.
func (g *appGoals) AskUpdates() <-chan tui.GoalAsk { return g.updates }

// Answer implements tui.Goals: the orchestrator waiting on id answers it.
func (g *appGoals) Answer(ctx context.Context, id, answer, note string, steps []tui.PlanStep) error {
	var gs []goal.Step
	for _, s := range steps {
		gs = append(gs, goal.Step{N: s.N, Title: s.Title, Template: s.Template, Prompt: s.Prompt})
	}
	for _, n := range g.names {
		o := g.orchs[n]
		if slices.ContainsFunc(o.planner.Waiting(), func(a goal.Ask) bool { return a.ID == id }) {
			return o.planner.Answer(ctx, id, approve.Answer(answer), note, gs)
		}
	}
	return &approve.Error{Code: approve.CodeGone, Message: i18n.T("nothing to approve")}
}

func planAsk(a goal.Ask) tui.GoalAsk {
	out := tui.GoalAsk{ID: a.ID, Kind: a.Kind, Goal: a.Goal, Moon: a.Moon, Changed: a.Changed, Clash: a.Clash, Done: a.Done, Note: a.Note, Parent: a.Parent}
	if p := a.Proposal; p != nil {
		out.Proposal = &tui.MoonProposal{Name: p.Name, Provider: p.Provider, Purpose: p.Purpose, Tasks: p.Tasks, Access: p.Access, Role: p.Role}
	}
	for _, s := range a.Steps {
		out.Steps = append(out.Steps, tui.PlanStep{N: s.N, Title: s.Title, Template: s.Template, Prompt: s.Prompt})
	}
	return out
}

// templates lists the moons a step can use, as their files are now: every
// valid moon but this orchestrator; another one takes a sub-goal.
func (o *orchGoals) templates() ([]goal.Template, error) {
	res, err := moonspec.Load(o.g.a.roots(""))
	if err != nil {
		return nil, err
	}
	var out []goal.Template
	for _, l := range res.Moons {
		kind := goal.KindWorker
		if l.Moon.EffectiveRole() == moonspec.RoleOrchestrator {
			// Another orchestrator takes a step as a sub-goal (US-52).
			if l.Moon.Name == o.name || o.g.orch(l.Moon.Name) == nil {
				continue
			}
			kind = goal.KindOrchestrator
		}
		if !l.Valid {
			continue
		}
		access := l.Moon.Access
		if access == "" {
			access = "none"
		}
		out = append(out, goal.Template{Name: l.Moon.Name, Role: string(l.Moon.RoleName()), Access: access, Provider: l.Moon.Provider, Purpose: l.Moon.Goals.Purpose, Kind: kind})
	}
	return out, nil
}

// onAlert passes an alert about a task of a goal to the planner (US-45),
// on its own goroutine: the task's run may be holding its lock.
func (g *appGoals) onAlert(taskID string, a watch.Alert) {
	if g == nil || len(g.names) == 0 || taskID == "" {
		return
	}
	g.bg.Go(func() {
		t, err := g.a.tasksDir().Load(taskID)
		if err != nil || t.Parent.Kind != "goal" {
			return
		}
		if o := g.goalOrch(t.Parent.ID); o != nil {
			o.planner.OnAlert(t.Parent.ID, goal.Alert{Task: taskID, Rule: string(a.Rule), Severity: string(a.Severity), Paused: a.Action == watch.Paused})
		}
	})
}

// wait waits for the alerts being handed to a planner, when the app quits.
func (g *appGoals) wait() {
	if g != nil {
		g.bg.Wait()
	}
}

// addWatcher writes a read-only watcher on the orchestrator's provider,
// unless the project has a watcher or the name is taken (US-45).
func (o *orchGoals) addWatcher(name string) error {
	g := o.g
	res, err := moonspec.Load(g.a.roots(""))
	if err != nil {
		return err
	}
	if _, taken := res.Find(name); taken {
		return goal.ErrExists
	}
	for _, l := range res.Moons {
		if l.Moon.EffectiveRole() == moonspec.RoleWatcher && l.Moon.RoleEnforced() {
			return goal.ErrExists
		}
	}
	orch, ok := res.Find(o.name)
	if !ok {
		return i18n.Errorf("the orchestrator %s has no moon file", o.name)
	}
	cfg, ok := g.a.newMoonConfig(false)
	if !ok {
		return errors.New(i18n.T("the moon files don't load; run `moons validate`"))
	}
	m := tui.BuildMoon(tui.Answers{Name: name, Provider: orch.Moon.Provider, Auth: orch.Moon.Auth, Model: orch.Moon.Model, Endpoint: orch.Moon.Endpoint,
		Purpose: "watches the other moons and their tasks for leaked secrets, dangerous commands and failing tests",
		Tasks:   []string{"raise an alert on what the rules find", "pause a moon or a task that leaks a secret"},
		Role:    string(moonspec.RoleWatcher), Access: "read"})
	_, err = moonspec.Write(cfg.Root, m, cfg.Channels, false)
	if errors.Is(err, moonspec.ErrExists) {
		return goal.ErrExists
	}
	return err
}

// exists says whether a moon named name is in the project or global roots.
func (g *appGoals) exists(name string) bool {
	res, err := moonspec.Load(g.a.roots(""))
	if err != nil {
		return false
	}
	_, ok := res.Find(name)
	return ok
}

// writeMoon writes a proposed moon as it is, in the project (US-44), the
// way the /new wizard does.
func (g *appGoals) writeMoon(p goal.MoonProposal) (string, error) {
	if g.exists(p.Name) {
		return "", i18n.Errorf("a moon named %s exists already; /edit to pick another name", p.Name)
	}
	cfg, ok := g.a.newMoonConfig(false)
	if !ok {
		return "", errors.New(i18n.T("the moon files don't load; run `moons validate`"))
	}
	a := tui.Answers{Name: p.Name, Provider: p.Provider, Purpose: p.Purpose, Tasks: p.Tasks, Role: p.Role, Access: p.Access}
	for _, c := range cfg.Providers() { // its auth: the connected choice first
		if c.Provider == p.Provider && (a.Auth == "" || c.Connected) {
			a.Auth = c.Auth
		}
	}
	return moonspec.Write(cfg.Root, tui.BuildMoon(a), cfg.Channels, false)
}

// known says whether a step may use the moon named name.
func (o *orchGoals) known(name string) error {
	res, err := moonspec.Load(o.g.a.roots(""))
	if err != nil {
		return err
	}
	l, ok := res.Find(name)
	switch {
	case !ok:
		return i18n.Errorf("there is no moon named %s", name)
	case !l.Valid:
		return i18n.Errorf("%s has an invalid moon file (run `moons validate`)", name)
	case name == o.name:
		return i18n.Errorf("%s is you; a step needs another moon", name)
	case l.Moon.EffectiveRole() == moonspec.RoleOrchestrator && o.g.orch(name) == nil:
		return i18n.Errorf("%s is an orchestrator that isn't running in this session", name)
	}
	return nil
}

// tree is goal.Tree over the project's orchestrators (US-52): each call
// goes to the orchestrator of the goal it names.
type tree struct{ g *appGoals }

func (t tree) IsOrchestrator(name string) bool { return t.g.orch(name) != nil }

func (t tree) StartGoal(_ context.Context, parent goal.Goal, step goal.Step) (string, error) {
	o := t.g.orch(step.Template)
	if o == nil {
		return "", i18n.Errorf("%s is an orchestrator that isn't running in this session", step.Template)
	}
	child := goal.Goal{ID: goal.NewID(), Orchestrator: o.name, Request: step.Prompt, Status: goal.Proposed,
		Parent: &goal.Ref{Goal: parent.ID, Step: step.N}}
	if err := t.g.a.goalsDir().Save(child); err != nil {
		return "", err
	}
	o.planner.Given(child, parent.Orchestrator)
	return child.ID, nil
}

func (t tree) ChildOver(child goal.Goal) {
	if child.Parent == nil {
		return
	}
	if o := t.g.goalOrch(child.Parent.Goal); o != nil {
		o.planner.OnSubGoal(child)
	}
}

func (t tree) Spend(id, task string, tokens int) {
	if o := t.g.goalOrch(id); o != nil {
		o.planner.SpendFrom(id, task, tokens)
	}
}

func (t tree) Stop(id string) {
	if o := t.g.goalOrch(id); o != nil {
		o.planner.StopByParent(id)
	}
}

func (t tree) Resume(id string) {
	if o := t.g.goalOrch(id); o != nil {
		o.planner.ResumeByParent(id)
	}
}

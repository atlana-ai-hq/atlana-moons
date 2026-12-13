package cli

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"path/filepath"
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

// appGoals is the project's orchestrator for the TUI and `moons serve`
// (US-42): its planner, and the socket its tools reach.
type appGoals struct {
	a       *App
	log     *slog.Logger
	planner *goal.Planner
	ln      *orchmcp.Listener
	updates chan tui.GoalAsk
	tasks   *appTasks   // set once, before the first turn
	turns   chan string // the orchestrator's turns from moons, in order (US-43)
	stop    chan struct{}

	mu      sync.Mutex
	name    string     // the orchestrator's moon file, valid
	running bool       // its moon runs in this session
	why     error      // why there is none
	orch    *moon.Moon // its moon, once running
}

// notifyPoll is how often a turn for the orchestrator checks it is free.
var notifyPoll = 100 * time.Millisecond

// newGoals finds the project's orchestrator in res and opens the socket its
// tools reach. Its moon still has to start: see tools and started.
func (a *App) newGoals(log *slog.Logger, res *moonspec.Result, queue *approve.Queue) *appGoals {
	g := &appGoals{a: a, log: log, updates: make(chan tui.GoalAsk, 256), turns: make(chan string, 64), stop: make(chan struct{})}
	g.why = errors.New(CodeOrchestratorMissing + ": " + i18n.T("this project has no orchestrator; create one with `moons new` (role orchestrator, on a claude or openai subscription)"))
	for _, l := range res.Moons {
		if !l.Moon.RoleEnforced() || l.Moon.EffectiveRole() != moonspec.RoleOrchestrator {
			continue
		}
		if l.Valid {
			g.name, g.why = l.Moon.Name, nil
			break
		}
		if g.why != nil && hasCode(res, l, CodeOrchestratorToolsNeeded) {
			g.why = errors.New(CodeOrchestratorToolsNeeded + ": " + moonspec.OrchestratorToolsNeeded(l.Moon))
		}
	}
	if g.name == "" {
		return g
	}
	g.planner = goal.NewPlanner()
	g.planner.Store, g.planner.Queue, g.planner.Moon = a.goalsDir(), queue, g.name
	g.planner.Templates, g.planner.Known = g.templates, g.known
	g.planner.Start, g.planner.Task, g.planner.Notify = g.startTask, g.taskInfo, g.notify
	g.planner.Exists, g.planner.WriteMoon, g.planner.AddWatcher = g.exists, g.writeMoon, g.addWatcher
	g.planner.DefaultBudget = res.Settings.Tasks.GoalBudget
	ln, err := orchmcp.Listen("", g.planner.Handle)
	if err != nil {
		log.Warn("orchestrator tools", "err", err.Error())
		g.why = errors.New(CodeOrchestratorMissing + ": " + i18n.Sprintf("can't open the orchestrator's tools: %v", err))
		g.name, g.planner = "", nil
		return g
	}
	g.ln = ln
	go g.pump()
	go g.deliver()
	return g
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

// tools is what the moon named name gets on each turn: the orchestrator's
// tools, or nil for any other moon.
func (g *appGoals) tools(name string) func(string) moon.Tools {
	if g == nil || g.planner == nil || name != g.name {
		return nil
	}
	return func(input string) moon.Tools {
		if !strings.HasPrefix(input, "moons: ") { // a turn from moons isn't the user's request
			g.planner.SetRequest(input)
		}
		return moon.Tools{Servers: orchmcp.Servers(orchCommand(), g.ln.Socket()), Allowed: orchmcp.Allowed(), System: orchmcp.Brief}
	}
}

// started records that the orchestrator's moon runs, or why it doesn't.
func (g *appGoals) started(name string, m *moon.Moon, err error) {
	if g == nil || name != g.name {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running, g.orch = err == nil, m
	if err != nil {
		g.why = errors.New(CodeOrchestratorMissing + ": " + i18n.Sprintf("the orchestrator %s isn't running: %v", name, err))
	}
}

// close ends waiting plans and removes the socket.
func (g *appGoals) close() {
	if g != nil && g.ln != nil {
		_ = g.ln.Close()
		close(g.stop)
	}
}

// notify queues a turn for the orchestrator.
func (g *appGoals) notify(text string) {
	select {
	case g.turns <- text:
	default:
		g.log.Warn("orchestrator turn dropped")
	}
}

// deliver gives the orchestrator its turns from moons, one at a time, each
// once it is free: a turn of its own, or one waiting for the user, comes
// first.
func (g *appGoals) deliver() {
	for {
		select {
		case <-g.stop:
			return
		case text := <-g.turns:
			for !g.send(text) {
				select {
				case <-g.stop:
					return
				case <-time.After(notifyPoll):
				}
			}
		}
	}
}

// send tries one turn; false means try again later.
func (g *appGoals) send(text string) bool {
	g.mu.Lock()
	m := g.orch
	g.mu.Unlock()
	if m == nil {
		g.log.Warn("orchestrator turn dropped: it isn't running")
		return true
	}
	if s := m.State(); s == moon.Running || s == moon.WaitingApproval {
		return false
	}
	err := m.Send(context.Background(), text)
	if errors.Is(err, moon.ErrBusy) {
		return false
	}
	if err != nil {
		g.log.Warn("orchestrator turn", "err", err.Error())
	}
	return true
}

// startTask starts a step's task: an instance of template, whose reports
// go to the orchestrator's chat.
func (g *appGoals) startTask(ctx context.Context, goalID, template, prompt string) (string, error) {
	if g.tasks == nil {
		return "", errors.New(i18n.T("tasks aren't available in this session"))
	}
	run, _, err := g.tasks.start(ctx, template, prompt, task.Parent{Kind: "goal", ID: goalID, Chat: g.name})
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

// onTask passes a step's task update to the planner, with the tokens the
// task used so far (US-49).
func (g *appGoals) onTask(t task.Task, why string, rejected bool, tokens int) {
	if g == nil || g.planner == nil || t.Parent.Kind != "goal" {
		return
	}
	g.planner.OnTask(t.Parent.ID, goal.TaskEvent{Task: t.ID, Moon: t.Moon, Status: string(t.Status), Report: t.Report, Err: why, Rejected: rejected, Tokens: tokens})
}

// Resume implements tui.Goals.
func (g *appGoals) Resume(id string, budget int) error {
	if g.planner == nil {
		return i18n.Errorf("there is no goal %s", id)
	}
	return g.planner.Resume(id, budget)
}

// SetBudget implements tui.Goals.
func (g *appGoals) SetBudget(tokens int) error {
	if g.planner == nil {
		return errors.New(i18n.T("goals aren't available in this session"))
	}
	g.planner.SetBudget(tokens)
	return nil
}

func (g *appGoals) pump() {
	for a := range g.planner.Updates() {
		select {
		case g.updates <- planAsk(a):
		default:
			g.log.Warn("plan update dropped", "plan", a.ID)
		}
	}
}

// Orchestrator implements tui.Goals.
func (g *appGoals) Orchestrator() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.name == "" || !g.running {
		return "", g.why
	}
	return g.name, nil
}

// Asks implements tui.Goals.
func (g *appGoals) Asks() []tui.GoalAsk {
	if g.planner == nil {
		return nil
	}
	var out []tui.GoalAsk
	for _, a := range g.planner.Waiting() {
		out = append(out, planAsk(a))
	}
	return out
}

// AskUpdates implements tui.Goals.
func (g *appGoals) AskUpdates() <-chan tui.GoalAsk { return g.updates }

// Answer implements tui.Goals.
func (g *appGoals) Answer(ctx context.Context, id, answer, note string, steps []tui.PlanStep) error {
	if g.planner == nil {
		return &approve.Error{Code: approve.CodeGone, Message: i18n.T("nothing to approve")}
	}
	var gs []goal.Step
	for _, s := range steps {
		gs = append(gs, goal.Step{N: s.N, Title: s.Title, Template: s.Template, Prompt: s.Prompt})
	}
	return g.planner.Answer(ctx, id, approve.Answer(answer), note, gs)
}

func planAsk(a goal.Ask) tui.GoalAsk {
	out := tui.GoalAsk{ID: a.ID, Kind: a.Kind, Goal: a.Goal, Moon: a.Moon, Changed: a.Changed, Clash: a.Clash, Done: a.Done, Note: a.Note}
	if p := a.Proposal; p != nil {
		out.Proposal = &tui.MoonProposal{Name: p.Name, Provider: p.Provider, Purpose: p.Purpose, Tasks: p.Tasks, Access: p.Access, Role: p.Role}
	}
	for _, s := range a.Steps {
		out.Steps = append(out.Steps, tui.PlanStep{N: s.N, Title: s.Title, Template: s.Template, Prompt: s.Prompt})
	}
	return out
}

// templates lists the moons a step can use, as their files are now: every
// valid moon but the orchestrator.
func (g *appGoals) templates() ([]goal.Template, error) {
	res, err := moonspec.Load(g.a.roots(""))
	if err != nil {
		return nil, err
	}
	var out []goal.Template
	for _, l := range res.Moons {
		if !l.Valid || l.Moon.EffectiveRole() == moonspec.RoleOrchestrator {
			continue
		}
		access := l.Moon.Access
		if access == "" {
			access = "none"
		}
		out = append(out, goal.Template{Name: l.Moon.Name, Role: string(l.Moon.EffectiveRole()), Access: access, Provider: l.Moon.Provider, Purpose: l.Moon.Goals.Purpose})
	}
	return out, nil
}

// onAlert passes an alert about a task of a goal to the planner (US-45),
// on its own goroutine: the task's run may be holding its lock.
func (g *appGoals) onAlert(taskID string, a watch.Alert) {
	if g == nil || g.planner == nil || taskID == "" {
		return
	}
	go func() {
		t, err := g.a.tasksDir().Load(taskID)
		if err != nil || t.Parent.Kind != "goal" {
			return
		}
		g.planner.OnAlert(t.Parent.ID, goal.Alert{Task: taskID, Rule: string(a.Rule), Severity: string(a.Severity), Paused: a.Action == watch.Paused})
	}()
}

// addWatcher writes a read-only watcher on the orchestrator's provider,
// unless the project has a watcher or the name is taken (US-45).
func (g *appGoals) addWatcher(name string) error {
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
	orch, ok := res.Find(g.name)
	if !ok {
		return i18n.Errorf("the orchestrator %s has no moon file", g.name)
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
func (g *appGoals) known(name string) error {
	res, err := moonspec.Load(g.a.roots(""))
	if err != nil {
		return err
	}
	l, ok := res.Find(name)
	switch {
	case !ok:
		return i18n.Errorf("there is no moon named %s", name)
	case !l.Valid:
		return i18n.Errorf("%s has an invalid moon file (run `moons validate`)", name)
	case l.Moon.EffectiveRole() == moonspec.RoleOrchestrator:
		return i18n.Errorf("%s is the orchestrator; a step needs another moon", name)
	}
	return nil
}

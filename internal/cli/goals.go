package cli

import (
	"context"
	"errors"
	"flag"
	"log/slog"
	"os"
	"path/filepath"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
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
	updates chan tui.PlanAsk

	mu      sync.Mutex
	name    string // the orchestrator's moon file, valid
	running bool   // its moon runs in this session
	why     error  // why there is none
}

// newGoals finds the project's orchestrator in res and opens the socket its
// tools reach. Its moon still has to start: see tools and started.
func (a *App) newGoals(log *slog.Logger, res *moonspec.Result, queue *approve.Queue) *appGoals {
	g := &appGoals{a: a, log: log, updates: make(chan tui.PlanAsk, 256)}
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
	ln, err := orchmcp.Listen("", g.planner.Handle)
	if err != nil {
		log.Warn("orchestrator tools", "err", err.Error())
		g.why = errors.New(CodeOrchestratorMissing + ": " + i18n.Sprintf("can't open the orchestrator's tools: %v", err))
		g.name, g.planner = "", nil
		return g
	}
	g.ln = ln
	go g.pump()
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
		g.planner.SetRequest(input)
		return moon.Tools{Servers: orchmcp.Servers(orchCommand(), g.ln.Socket()), Allowed: orchmcp.Allowed(), System: orchmcp.Brief}
	}
}

// started records that the orchestrator's moon runs, or why it doesn't.
func (g *appGoals) started(name string, err error) {
	if g == nil || name != g.name {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.running = err == nil
	if err != nil {
		g.why = errors.New(CodeOrchestratorMissing + ": " + i18n.Sprintf("the orchestrator %s isn't running: %v", name, err))
	}
}

// close ends waiting plans and removes the socket.
func (g *appGoals) close() {
	if g != nil && g.ln != nil {
		_ = g.ln.Close()
	}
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

// Plans implements tui.Goals.
func (g *appGoals) Plans() []tui.PlanAsk {
	if g.planner == nil {
		return nil
	}
	var out []tui.PlanAsk
	for _, a := range g.planner.Waiting() {
		out = append(out, planAsk(a))
	}
	return out
}

// PlanUpdates implements tui.Goals.
func (g *appGoals) PlanUpdates() <-chan tui.PlanAsk { return g.updates }

// AnswerPlan implements tui.Goals.
func (g *appGoals) AnswerPlan(_ context.Context, id, answer, note string, steps []tui.PlanStep) error {
	if g.planner == nil {
		return &approve.Error{Code: approve.CodeGone, Message: i18n.T("nothing to approve")}
	}
	var gs []goal.Step
	for _, s := range steps {
		gs = append(gs, goal.Step{N: s.N, Title: s.Title, Template: s.Template, Prompt: s.Prompt})
	}
	return g.planner.Answer(id, approve.Answer(answer), note, gs)
}

func planAsk(a goal.Ask) tui.PlanAsk {
	out := tui.PlanAsk{ID: a.ID, Goal: a.Goal, Moon: a.Moon, Done: a.Done, Note: a.Note}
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

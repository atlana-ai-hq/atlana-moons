package cli

// Deterministic-first US-4: workflows run in the app (the TUI or `moons
// serve`), where the tasks run. The engine goes through the same ops
// dispatcher as `moons op`, the task supervisor and the approval queue.

import (
	"context"
	"fmt"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/workflow"
)

// appFlows drives the project's workflow runs for one app.
type appFlows struct {
	a   *App
	log *slog.Logger
	e   *workflow.Engine
	d   *ops.Dispatcher

	mu     sync.Mutex
	why    map[string]string // the last error a task's update gave, by task
	closed bool              // no more task updates are passed on
	wg     sync.WaitGroup    // the updates being passed on
}

// workflowStore is where runs are kept.
func (a *App) workflowStore() workflow.Store {
	return workflow.Store{Dir: filepath.Join(a.Env.Cwd, ".moons", "state")}
}

// newFlows starts the workflow engine for t and brings back the runs that
// weren't over. Operations get no terminal to ask on: one that needs a
// person's approval comes back blocked.
func (a *App) newFlows(log *slog.Logger, t *appTasks, queue *approve.Queue) *appFlows {
	f := &appFlows{a: a, log: log, why: map[string]string{}}
	d, err := a.dispatcher(log, func(context.Context, scripts.Request) (bool, error) { return false, nil })
	if err != nil {
		log.Warn("workflows: no operations", "err", err.Error())
	}
	f.d = d
	f.e = workflow.New(workflow.Deps{
		Store:    a.workflowStore(),
		Queue:    queue,
		RunOp:    f.runOp,
		ReadOnly: f.readOnly,
		Current:  f.current,
		StartTask: func(ctx context.Context, run string, s moonspec.WorkflowStep) (string, error) {
			r, _, err := t.start(ctx, s.Task, s.Prompt, task.Parent{Kind: task.KindWorkflow, ID: run})
			if err != nil {
				return "", err
			}
			return r.Name(), nil
		},
		Task: func(id string) (workflow.TaskState, bool) {
			tk, err := a.tasksDir().Load(id)
			if err != nil {
				return workflow.TaskState{}, false
			}
			f.mu.Lock()
			why := f.why[id]
			f.mu.Unlock()
			return workflow.TaskState{Status: string(tk.Status), Err: why}, true
		},
		CancelTask: t.sup.Cancel,
		Moon: func(name string) bool {
			_, err := t.template(name)
			return err == nil
		},
		Tell: func(chat, run, text string) {
			select {
			case t.updates <- tui.TaskUpdate{ID: run, Chat: chat, Moon: chat, Note: text}:
			default:
				log.Warn("workflow note dropped", "run", run)
			}
		},
	})
	for id, err := range f.e.Restore(context.Background()) {
		log.Warn("can't restore workflow run", "run", id, "err", err.Error())
	}
	return f
}

// close stops passing task updates on, waits for the ones being passed,
// and stops the engine.
func (f *appFlows) close() {
	if f == nil {
		return
	}
	f.mu.Lock()
	f.closed = true
	f.mu.Unlock()
	f.wg.Wait()
	f.e.Close()
}

// onTask passes a task update on. It runs on its own goroutine: the engine
// may be cancelling a task, which waits for the supervisor.
func (f *appFlows) onTask(tk task.Task, why string) {
	if f == nil {
		return
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.closed {
		return
	}
	if why != "" {
		f.why[tk.ID] = why
	}
	key := fmt.Sprintf("%s:%s:%d", tk.ID, tk.Status, tk.UpdatedAt.UnixNano())
	f.wg.Go(func() { f.e.OnTask(context.Background(), tk.ID, key) })
}

func (f *appFlows) runOp(ctx context.Context, s moonspec.WorkflowStep) workflow.OpResult {
	if f.d == nil {
		return workflow.OpResult{Status: string(ops.Blocked), Code: "no_operations"}
	}
	req := ops.Request{Operation: s.Op, Input: s.InputJSON(), Allow: []ops.Capability{ops.Read}}
	for _, c := range s.Allow {
		req.Allow = append(req.Allow, ops.Capability(c))
	}
	return opResult(f.d.Run(ctx, req))
}

// opResult is what the engine keeps of an operation's result.
func opResult(res ops.Result) workflow.OpResult {
	out := workflow.OpResult{RunID: res.RunID, Status: string(res.Status)}
	if res.Error != nil {
		out.Code, out.Message = res.Error.Code, res.Error.Message
	}
	return out
}

// readOnly: an operation whose definition needs only read. script.run is
// never one: read_only is its author's claim.
func (f *appFlows) readOnly(op string) (known, readOnly bool) {
	if f.d == nil {
		return false, false
	}
	for _, def := range f.d.Definitions() {
		if def.ID == op {
			return true, op != "script.run" && !slices.ContainsFunc(def.Needs, func(c ops.Capability) bool { return c != ops.Read })
		}
	}
	return false, false
}

// current asks report.bundle whether runs are still about the files as
// they are.
func (f *appFlows) current(ctx context.Context, runs []string) workflow.OpResult {
	if f.d == nil {
		return workflow.OpResult{Status: string(ops.Blocked), Code: "no_operations"}
	}
	return opResult(ops.CallReportBundle(ctx, f.d, ops.ReportBundleInput{Runs: strings.Join(runs, " ")}, ops.Read))
}

// AnswerGate implements tui.GateAnswerer.
func (t *appTasks) AnswerGate(ctx context.Context, approval, run, step string, yes bool, note string) (string, error) {
	if t.flows == nil {
		return "", i18n.New("workflows aren't available in this session")
	}
	if !yes && strings.TrimSpace(note) == "" {
		return "", i18n.New("say why: /workflow reject <run> <step> <why>")
	}
	if err := t.flows.e.AnswerAsked(ctx, run, step, approval, yes, note); err != nil {
		return "", err
	}
	return i18n.Sprintf("%s: step %s answered", run, step), nil
}

// Workflow implements tui.Workflower: /workflow and its subcommands.
func (t *appTasks) Workflow(ctx context.Context, chat string, args []string) (string, error) {
	f := t.flows
	if f == nil {
		return "", i18n.New("workflows aren't available in this session")
	}
	sub := "list"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	need := func(n int) error {
		if len(args) < n {
			return i18n.New(workflowUsage)
		}
		return nil
	}
	switch sub {
	case "list":
		return f.list(), nil
	case "run":
		if err := need(1); err != nil {
			return "", err
		}
		all, issues := moonspec.LoadWorkflows(t.a.Env.Cwd)
		w := all[args[0]]
		if w == nil {
			for _, is := range issues {
				if strings.HasSuffix(is.File, args[0]+".yaml") {
					return "", i18n.Errorf("%s: %s %s", is.Code, is.Field, is.Message)
				}
			}
			return "", i18n.Errorf("there is no workflow %s in .moons/workflows", args[0])
		}
		r, err := f.e.Start(ctx, w, chat)
		if err != nil {
			return "", err
		}
		return i18n.Sprintf("started workflow %s as %s", w.Name, r.ID), nil
	case "status":
		if len(args) == 0 {
			return f.list(), nil
		}
		if s, ok := f.e.Summary(args[0]); ok {
			return s, nil
		}
		return "", i18n.Errorf("no run %s here", args[0])
	case "approve", "reject":
		if err := need(2); err != nil {
			return "", err
		}
		note := strings.Join(args[2:], " ")
		if sub == "reject" && note == "" {
			return "", i18n.New("say why: /workflow reject <run> <step> <why>")
		}
		if err := f.e.Answer(ctx, args[0], args[1], sub == "approve", note); err != nil {
			return "", err
		}
		return i18n.Sprintf("%s: step %s answered", args[0], args[1]), nil
	case "cancel":
		if err := need(1); err != nil {
			return "", err
		}
		if err := f.e.Cancel(ctx, args[0]); err != nil {
			return "", err
		}
		return i18n.Sprintf("run %s is cancelled", args[0]), nil
	case "resume":
		if err := need(1); err != nil {
			return "", err
		}
		if err := f.e.Resume(ctx, args[0]); err != nil {
			return "", err
		}
		return i18n.Sprintf("run %s goes on", args[0]), nil
	}
	return "", i18n.New(workflowUsage)
}

const workflowUsage = "usage: /workflow [list] | run <name> | status [run] | approve <run> <step> [note] | reject <run> <step> <why> | cancel <run> | resume <run>"

// list is the project's workflows and this app's runs.
func (f *appFlows) list() string {
	all, issues := moonspec.LoadWorkflows(f.a.Env.Cwd)
	var b strings.Builder
	names := make([]string, 0, len(all))
	for n := range all {
		names = append(names, n)
	}
	slices.Sort(names)
	if len(names) == 0 && len(issues) == 0 {
		b.WriteString(i18n.T("no workflows: add one to .moons/workflows/<name>.yaml"))
	}
	for _, n := range names {
		fmt.Fprintf(&b, "%s (%s)\n", n, i18n.Sprintf("%d steps", len(all[n].Steps)))
	}
	for _, is := range issues {
		fmt.Fprintf(&b, "%s: %s %s\n", filepath.Base(is.File), is.Field, is.Message)
	}
	for _, r := range f.e.Runs() {
		fmt.Fprintf(&b, "%s %s %s %s\n", r.ID, r.Workflow, r.Status, r.UpdatedAt.Local().Format(time.DateTime))
	}
	return strings.TrimRight(b.String(), "\n")
}

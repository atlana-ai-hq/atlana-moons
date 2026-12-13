package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchestrator"
	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// Distribute starts the plan's ready streams as tasks of the free workers
// (US-47): /distribute, and `moons roles distribute` through serve.
func (t *appTasks) Distribute(ctx context.Context, dry bool) (string, error) {
	a := t.a
	orchestrators, workers, err := a.roleNamesErr()
	if err != nil {
		return "", err
	}
	if len(orchestrators) != 1 {
		return "", errors.New(i18n.Sprintf("a project needs exactly one valid moon with `role: orchestrator` to distribute streams; it has %d", len(orchestrators)))
	}
	p, err := a.plan()
	if err == nil && p == nil {
		err = &plan.Error{Message: i18n.T("no plan found; point .atlana/plan at its folder")}
	}
	if err != nil {
		return "", err
	}
	e := a.engine()
	e.Tasks = a.tasksDir().List
	e.Start = func(_ context.Context, worker, stream, prompt string) (string, error) {
		// The task outlives the request that started it.
		r, _, err := t.start(context.WithoutCancel(ctx), worker, prompt, orchestrator.StreamParent(stream))
		if err != nil {
			return "", err
		}
		return r.Name(), nil
	}
	jobs, given, err := e.Distribute(ctx, p, workers, dry)
	text := distributeText(jobs, given, dry)
	if err != nil {
		return text, err
	}
	return text, nil
}

// onStreamTask records a stream as done once its task is approved (US-47),
// so it stays done after `moons tasks prune`.
func (t *appTasks) onStreamTask(tk task.Task) {
	if tk.Parent.Kind != "plan" || tk.Status != task.Approved {
		return
	}
	if err := t.a.engine().Finished(tk.Parent.ID, tk.Moon); err != nil {
		t.log.Warn("stream done", "stream", tk.Parent.ID, "task", tk.ID, "err", err.Error())
	}
}

// distributeServe is `moons roles distribute` without --dry-run (US-47): the
// streams start as tasks in the running `moons serve`.
func (a *App) distributeServe(p *plan.Plan, workers []string) int {
	c, err := net.DialTimeout("unix", a.socketPath(), 2*time.Second)
	if err != nil {
		e := a.engine()
		e.Tasks = a.tasksDir().List
		if jobs, given, err := e.Distribute(context.Background(), p, workers, true); err == nil {
			fmt.Fprint(a.Stdout, distributeText(jobs, given, true))
		}
		a.errorf(i18n.T("streams start as tasks in the running app: open moons and type /distribute, or start moons serve and run this again"))
		return ExitError
	}
	host, _ := os.Hostname()
	rem, err := session.Dial(c, "moons roles distribute", host)
	if err != nil {
		c.Close()
		a.errorf(termtext.Clean(err.Error()))
		return ExitError
	}
	defer rem.Close()
	d, ok := rem.Delegator().(tui.Distributor)
	if !ok {
		a.errorf(i18n.T("this server can't distribute streams"))
		return ExitError
	}
	text, err := d.Distribute(context.Background(), false)
	fmt.Fprint(a.Stdout, termtext.Clean(text))
	if err != nil {
		a.errorf(termtext.Clean(err.Error()))
		return ExitError
	}
	return ExitOK
}

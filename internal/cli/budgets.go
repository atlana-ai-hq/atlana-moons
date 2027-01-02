package cli

// Deterministic-first US-4: every model call the app makes goes through a
// budget.Guard on the project's ledger (.moons/state/budget.json). A task's
// calls are also checked against its goal's budget, and its moon against
// tasks.task_budget.

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/budget"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// openLedger reads the project's budget with moons.yaml's caps.
func (a *App) openLedger(s moonspec.Settings) *budget.Ledger {
	return budget.Open(a.tasksDir().Dir, budget.Limits{MaxTokens: s.Budget.MaxTokens, MaxCalls: s.Budget.MaxCalls, Trips: s.Budget.RateLimitTrips}, nil)
}

// guard puts d behind the project's ledger; also adds a check.
func (a *App) guard(d provider.Driver, also func(int) error) provider.Driver {
	if a.ledger == nil || d == nil {
		return d
	}
	return &budget.Guard{Inner: d, Ledger: a.ledger, Also: also}
}

// goalCheck refuses a call of task id when it would pass the budget of its
// goal or of any goal above it. A goal's spend is what its tasks reported,
// so this call's own tokens count after it.
func (a *App) goalCheck(id string) func(int) error {
	return func(est int) error {
		t, err := a.tasksDir().Load(id)
		if err != nil || t.Parent.Kind != "goal" {
			return nil
		}
		gs := a.goalsDir()
		seen := map[string]bool{}
		for gid := t.Parent.ID; gid != "" && !seen[gid]; {
			seen[gid] = true
			g, err := gs.Get(gid)
			if err != nil {
				// A goal that can't be read can't vouch for the call.
				return &provider.Error{Code: provider.CodeBudgetExceeded, Message: i18n.Sprintf("goal %s can't be read: %v", gid, err)}
			}
			if g.Budget > 0 && g.Used()+est > g.Budget {
				return &provider.Error{Code: provider.CodeBudgetExceeded, Message: i18n.Sprintf("goal %s used %d of its %d tokens; /resume %s --budget raises it", g.ID, g.Used(), g.Budget, g.ID)}
			}
			gid = ""
			if g.Parent != nil && !g.Parent.Workspace { // that one is kept by `moons workspace serve`
				gid = g.Parent.Goal
			}
		}
		return nil
	}
}

// Budget implements tui.Budgeter: /budget, /budget project raise <tokens>
// [calls], /budget project reset, /budget project resume. Only a person types them; each
// change is logged in approvals.jsonl.
func (t *appTasks) Budget(_ context.Context, args []string) (string, error) {
	l := t.a.ledger
	if l == nil {
		return "", i18n.New("budgets aren't available in this session")
	}
	sub := "status"
	if len(args) > 0 {
		sub, args = args[0], args[1:]
	}
	var err error
	switch sub {
	case "status":
		return budgetText(l.Status()), nil
	case "raise":
		if len(args) < 1 || len(args) > 2 {
			return "", i18n.New(budgetUsage)
		}
		n := make([]int, 2)
		for i, s := range args {
			if n[i], err = strconv.Atoi(strings.ReplaceAll(s, "_", "")); err != nil || n[i] < 0 {
				return "", i18n.New(budgetUsage)
			}
		}
		if s := l.Status(); n[0] > 0 && n[0] <= s.Tokens || n[1] > 0 && n[1] <= s.Calls {
			return "", i18n.New("the new budget must be above what the project used")
		}
		err = l.Raise(n[0], n[1])
	case "reset":
		err = l.Reset()
	case "resume":
		err = l.Resume()
	default:
		return "", i18n.New(budgetUsage)
	}
	if err != nil {
		return "", err
	}
	if t.queue != nil {
		if lerr := t.queue.NoteUser(approve.KindBudget, "budget "+sub, strings.Join(args, " ")); lerr != nil {
			t.log.Warn("budget not logged", "err", lerr.Error())
		}
	}
	return budgetText(l.Status()), nil
}

const budgetUsage = "usage: /budget project [status] | raise <tokens> [calls] | reset | resume"

// budgetText is the ledger for a person.
func budgetText(s budget.Status) string {
	var b strings.Builder
	cap := func(n int) string {
		if n == 0 {
			return i18n.T("no cap")
		}
		return strconv.Itoa(n)
	}
	fmt.Fprintln(&b, i18n.Sprintf("project budget since %s:", s.Since.Local().Format("2006-01-02 15:04")))
	fmt.Fprintln(&b, i18n.Sprintf("  tokens %d of %s (%d estimated)", s.Tokens, cap(s.Caps.MaxTokens), s.Estimated))
	fmt.Fprintln(&b, i18n.Sprintf("  calls %d of %s, %d running", s.Calls, cap(s.Caps.MaxCalls), s.Running))
	switch {
	case s.Unreadable != "":
		fmt.Fprintln(&b, i18n.Sprintf("  budget.json can't be read (%s): no model calls until /budget project reset", s.Unreadable))
	case s.Open:
		fmt.Fprintln(&b, i18n.Sprintf("  breaker open since %s: %s; /budget project resume lets calls go on", s.OpenedAt.Local().Format("2006-01-02 15:04"), s.Reason))
	}
	return strings.TrimRight(b.String(), "\n")
}

// budgetCmd is `moons budget` (deterministic-first US-4): status reads
// budget.json; raise, reset and resume go to the running `moons serve`,
// which holds the ledger, after a typed yes on a terminal: an agent running
// this command can't lift a budget for itself.
func (a *App) budgetCmd(args []string) int {
	verb := "status"
	if len(args) > 0 {
		verb = args[0]
	}
	switch verb {
	case "status":
		if len(args) > 1 {
			break
		}
		res, err := moonspec.Load(a.roots(""))
		if err != nil {
			a.errorf(err.Error())
			return ExitError
		}
		fmt.Fprintln(a.Stdout, budgetText(a.openLedger(res.Settings).Status()))
		return ExitOK
	case "raise", "reset", "resume":
		f := a.terminal()
		if f == nil {
			a.errorf(i18n.T("a budget is raised, reset or resumed by a person: run this on a terminal, or use /budget project in moons"))
			return ExitInvalid
		}
		yes, err := typedYes(f, a.Stderr, i18n.Sprintf("%s the project's budget? Type yes or no: ", strings.Join(args, " ")))
		if err != nil || !yes {
			a.errorf(i18n.T("not approved"))
			return ExitError
		}
		rem, code := a.dialServe("moons budget", "budget project")
		if rem == nil {
			return code
		}
		defer rem.Close()
		b, ok := rem.Delegator().(tui.Budgeter)
		if !ok {
			a.errorf(i18n.T("budgets aren't available in this session"))
			return ExitError
		}
		out, err := b.Budget(context.Background(), args)
		if err != nil {
			a.errorf(termtext.Clean(err.Error()))
			return ExitError
		}
		fmt.Fprintln(a.Stdout, termtext.Clean(out))
		return ExitOK
	}
	a.errorf(i18n.T("usage: moons budget [status] | raise <tokens> [calls] | reset | resume"))
	return ExitInvalid
}

package ops

import (
	"context"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/role"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// Deps is what the built-in operations take from the app. The app fixes the
// project; no input can name a folder outside it, a program or a variable.
type Deps struct {
	// Root is the project folder.
	Root     string
	LookPath func(string) (string, error)
	Getenv   func(string) string
	// Task finds a delegated task; its error says why there is none.
	Task func(id string) (Task, error)
	// Tree is the folder of a task's worktree and the commit it started from;
	// ok is false when it has no worktree.
	Tree func(ctx context.Context, id string) (dir, base string, ok bool, err error)
	// PlanDir is the project's plan folder, "" when it has none.
	PlanDir func() string
	// Packs holds the packs a person turned on.
	Packs PackStore
	// Runs holds the saved runs; nil when the project keeps none.
	Runs RunStore

	// Load reads the moons, global and project.
	Load func() (*moonspec.Result, error)
	// Gate is the gate the moon's turns use too, approvals included. Its
	// Approve asks a person; nil leaves an unapproved script blocked.
	Gate func(moonspec.Loaded) *scripts.Gate
	// Paused reports whether the moon is paused.
	Paused func(moonspec.Loaded) bool
}

// Builtin returns the operations every project has.
func Builtin(d Deps) ([]Operation, error) {
	validate, err := New(Definition{
		ID: "project.validate", Version: 1, Summary: "check the project's and the global moon files",
		Needs: []Capability{Read}, Limits: Limits{TimeoutMS: 30_000, MaxOutputBytes: 256 << 10},
	}, d.validate)
	if err != nil {
		return nil, err
	}
	script, err := New(Definition{
		ID: "script.run", Version: 1, Summary: "run one script a moon declares",
		Needs: []Capability{Read}, Asks: true,
		// moon.yaml can't ask for more than this.
		Limits: Limits{TimeoutMS: maxScript.Milliseconds(), MaxOutputBytes: 512 << 10},
	}, d.script)
	if err != nil {
		return nil, err
	}
	list := []Operation{validate, script}
	for _, more := range []func() ([]Operation, error){d.gitOps, d.projectOps, d.goOps} {
		ops, err := more()
		if err != nil {
			return nil, err
		}
		list = append(list, ops...)
	}
	saved, err := d.evidenceOps(list)
	if err != nil {
		return nil, err
	}
	return append(list, saved...), nil
}

// Task is what operations need to know about a delegated task.
type Task struct {
	ID, Moon, Status, Branch, Base string
	Last                           string // the last commit the record has, "" when none
	Host                           string // the worker it runs on, "" for this machine
	Stream                         string // the plan's stream it is for, if any
	Prompt                         string // what it was asked to do; untrusted
}

// maxIssues bounds the issues project.validate returns.
const maxIssues = 100

type noInput struct{}

// ValidateOutput is project.validate's output.
type ValidateOutput struct {
	Moons  []string         `json:"moons"`
	Issues []moonspec.Issue `json:"issues"`
	Total  int              `json:"total_issues"`
}

func (d Deps) validate(context.Context, noInput) (Job, *Outcome) {
	return Job{Run: func(context.Context) Outcome {
		res, err := d.Load()
		if err != nil {
			return fail(Failed, CodeProjectUnreadable, err.Error())
		}
		out := ValidateOutput{Moons: []string{}, Issues: []moonspec.Issue{}, Total: len(res.Issues)}
		for _, l := range res.Moons {
			out.Moons = append(out.Moons, l.Moon.Name)
		}
		out.Issues = append(out.Issues, res.Issues[:min(maxIssues, len(res.Issues))]...)
		o := Outcome{Status: Success, Output: out, Truncated: out.Total > maxIssues}
		if !res.OK() {
			o.Status = Failed
			o.Err = &Error{Code: CodeProjectInvalid, Message: i18n.Sprintf("%d error(s)", out.Total)}
		}
		return o
	}}, nil
}

// maxScript is the most a script may take, as in moon.schema.json.
const maxScript = 300 * time.Second

type scriptInput struct {
	Moon   string `json:"moon"`
	Script string `json:"script"`
}

// ScriptOutput is script.run's output. The text is untrusted: it comes from
// the program and the files it read.
type ScriptOutput struct {
	Moon       string `json:"moon"`
	Script     string `json:"script"`
	Stdout     string `json:"stdout"`
	StderrTail string `json:"stderr_tail,omitempty"`
	Redacted   bool   `json:"redacted,omitempty"` // a known secret shape was cut out
}

// script runs a declared script through the moon's own gate, so the role, the
// pause, the approvals and the runner are the ones its turns have.
func (d Deps) script(_ context.Context, in scriptInput) (Job, *Outcome) {
	no := func(st Status, code, msg string) (Job, *Outcome) {
		o := fail(st, code, msg)
		return Job{}, &o
	}
	res, err := d.Load()
	if err != nil {
		return no(Blocked, CodeProjectUnreadable, err.Error())
	}
	l, ok := res.Find(in.Moon)
	if !ok {
		return no(Blocked, CodeMoonNotFound, i18n.Sprintf("no moon named %s", in.Moon))
	}
	if !l.Valid {
		return no(Blocked, CodeMoonInvalid, i18n.Sprintf("%s's moon file is invalid (run `moons validate`)", in.Moon))
	}
	var s *scripts.Script
	for i := range l.Moon.Scripts {
		if l.Moon.Scripts[i].Name == in.Script {
			s = &l.Moon.Scripts[i]
		}
	}
	if s == nil {
		return no(Blocked, CodeScriptNotFound, i18n.Sprintf("%s declares no script %s", in.Moon, in.Script))
	}
	var needs []Capability
	if !s.ReadOnly { // the author's word, as everywhere else
		needs = []Capability{Write}
	}
	return Job{Needs: needs, Run: func(ctx context.Context) Outcome { return d.runScript(ctx, l, *s) }}, nil
}

func (d Deps) runScript(ctx context.Context, l moonspec.Loaded, s scripts.Script) Outcome {
	if d.Paused(l) {
		return fail(Blocked, CodeMoonPaused, i18n.Sprintf("%s is paused; run `moons resume %s` to let it go on", l.Moon.Name, l.Moon.Name))
	}
	g := d.Gate(l)
	r := role.For(l.Moon, g.Runner.Root)
	g.Check = r.CheckScript
	ran, ok := g.RunNamed(ctx, s.Name)
	if !ok {
		return fail(Blocked, CodeScriptNotFound, i18n.Sprintf("%s declares no script %s", l.Moon.Name, s.Name))
	}
	if ran.Declined {
		if ctx.Err() != nil {
			return stopped(ctx)
		}
		switch ran.Refusal {
		case scripts.RefusedByCheck:
			return fail(Denied, CodeRoleDenied, ran.Note)
		case scripts.RefusedByUser:
			return fail(Denied, CodeApprovalDeclined, ran.Note)
		case scripts.RefusedUnsafe:
			return fail(Denied, CodeScriptUnsafe, ran.Note)
		case scripts.RefusedUnasked:
			return fail(Blocked, CodeApprovalRequired, i18n.Sprintf("script %s of %s is new or changed and a person has to approve it: run it in a terminal, or answer it in the app", s.Name, l.Moon.Name))
		default:
			return fail(Blocked, CodeApprovalFailed, ran.Note)
		}
	}
	return scriptOutcome(l.Moon.Name, s.Name, ran.Result)
}

func scriptOutcome(moon, script string, r scripts.Result) Outcome {
	out := ScriptOutput{Moon: moon, Script: script}
	var a, b bool
	out.Stdout, a = redact(r.Stdout)
	out.StderrTail, b = redact(r.StderrTail)
	out.Redacted = a || b
	o := Outcome{Status: Success, Output: out, Truncated: r.Truncated}
	if !r.NotStarted && !r.TimedOut && !r.Canceled {
		o.ExitCode = &r.ExitCode
	}
	switch {
	case r.NotStarted:
		o.Status, o.Err = Blocked, &Error{Code: CodeMissingDependency, Message: i18n.Sprintf("script %s couldn't start: its program or interpreter is missing or can't run", script)}
	case r.TimedOut:
		o.Status, o.Err = TimedOut, &Error{Code: CodeTimedOut, Message: i18n.Sprintf("script %s took too long", script)}
	case r.Canceled:
		o.Status, o.Err = Cancelled, &Error{Code: CodeCancelled, Message: i18n.T("the operation was cancelled")}
	case r.ExitCode != 0:
		o.Status, o.Err = Failed, &Error{Code: CodeScriptFailed, Message: i18n.Sprintf("script %s ended with exit code %d", script, r.ExitCode)}
	}
	return o
}

// redact cuts the secrets the watcher would pause a moon for.
func redact(text string) (string, bool) {
	clean, _ := watch.Scan(watch.Result, text)
	return clean, clean != text
}

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// Plan states `moons workspace doctor` reports (US-54).
const (
	PlanNone       = "none"
	PlanReady      = "ready"
	PlanPeopleOnly = "people_only" // no plan.yml: never work to hand out
	PlanInvalid    = "invalid"
)

type workspaceReport struct {
	OK        bool               `json:"ok"` // the file and every project can be used
	Workspace string             `json:"workspace,omitempty"`
	Dir       string             `json:"dir"`
	Issues    []moonspec.Issue   `json:"issues"` // the file's own
	Projects  []workspaceProject `json:"projects"`
}

type workspaceProject struct {
	ID       string           `json:"id"`
	Path     string           `json:"path"`
	OK       bool             `json:"ok"`
	Issues   []moonspec.Issue `json:"issues"`
	Warnings []moonspec.Issue `json:"warnings"`
	// State is only in doctor's report, and only for a project that is ok.
	State *workspaceState `json:"state,omitempty"`
}

type workspaceState struct {
	Branch  string        `json:"branch"` // "" when no branch is checked out
	Head    string        `json:"head"`   // "" before the first commit
	Changed int           `json:"changed_files"`
	Project doctorProject `json:"project"`
	Plan    string        `json:"plan"`
	// PlanError says why the plan is invalid.
	PlanError string `json:"plan_error,omitempty"`
	// Serving says that a `moons serve` runs for the project. The app can't be
	// seen from outside until US-55, so false doesn't mean nobody works there.
	Serving bool `json:"serving"`
}

// workspaceCmd is `moons workspace …`. validate and doctor (US-54, ADR 0013)
// only read: they start no moon, call no model and write no file. The others
// (US-55, ADR 0014; US-56, ADR 0015; US-57, ADR 0016) are in
// workspaceserve.go, workspacetasks.go, workspacegoal.go and workspaceopen.go.
func (a *App) workspaceCmd(args []string) int {
	usage := func() int {
		a.errorf(i18n.T("usage: moons workspace validate|doctor [--root dir] [--json] | serve [--root dir] | delegate <project>/<moon> \"<prompt>\" | tasks … | goal … | open [--root dir]"))
		return ExitInvalid
	}
	if len(args) > 0 {
		switch args[0] {
		case "serve":
			return a.workspaceServe(args[1:])
		case "delegate":
			return a.workspaceDelegate(args[1:])
		case "tasks":
			return a.workspaceTasks(args[1:])
		case "open":
			return a.workspaceOpen(args[1:])
		case "goal":
			return a.workspaceGoal(args[1:])
		}
	}
	if len(args) == 0 || args[0] != "validate" && args[0] != "doctor" {
		return usage()
	}
	doctor := args[0] == "doctor"
	flags := flag.NewFlagSet("workspace "+args[0], flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	root := flags.String("root", "", i18n.T("the workspace folder (default: the current one)"))
	asJSON := flags.Bool("json", false, i18n.T("print JSON"))
	if err := flags.Parse(args[1:]); err != nil {
		return ExitInvalid
	}
	if flags.NArg() > 0 {
		return usage()
	}
	dir := a.workspaceDir(*root)
	ctx := context.Background()
	r := workspaceReport{Dir: dir, Issues: []moonspec.Issue{}, Projects: []workspaceProject{}}
	w, issues := moonspec.LoadWorkspace(dir)
	if len(issues) > 0 {
		r.Issues = issues
		a.printWorkspace(r, *asJSON, doctor)
		return ExitInvalid
	}
	found, err := workspace.Resolver{LookPath: a.Env.LookPath, Getenv: a.Env.Getenv}.Resolve(ctx, dir, w)
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	r.Workspace, r.OK = w.ID, true
	for _, p := range found {
		row := workspaceProject{ID: p.ID, Path: p.Declared.Path, OK: p.OK(), Issues: orEmpty(p.Issues), Warnings: orEmpty(p.Warnings)}
		if doctor && row.OK {
			st, err := a.workspaceState(ctx, filepath.Join(dir, filepath.FromSlash(p.Declared.Path)), p)
			if err != nil {
				row.OK = false
				row.Issues = append(row.Issues, moonspec.Issue{File: moonspec.WorkspaceFile, Field: "projects." + p.ID, Code: "unreadable", Message: err.Error()})
			} else {
				row.State = &st
			}
		}
		r.OK = r.OK && row.OK
		r.Projects = append(r.Projects, row)
	}
	a.printWorkspace(r, *asJSON, doctor)
	if !r.OK && !doctor { // doctor did its job: it could say what is wrong
		return ExitInvalid
	}
	return ExitOK
}

// workspaceState looks at one project. named is its folder as the file gives
// it, before links are followed.
func (a *App) workspaceState(ctx context.Context, named string, p *workspace.Project) (workspaceState, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	git, err := p.Git().State(ctx)
	if err != nil {
		return workspaceState{}, err
	}
	s := workspaceState{Branch: git.Branch, Head: git.Head, Changed: len(git.Files), Plan: PlanNone}
	there := *a // the same checks as `moons doctor` in that folder
	there.Env.Cwd = p.Dir
	var ok bool
	if s.Project, ok = there.projectState(true); !ok {
		return workspaceState{}, i18n.New("its moon files can't be read")
	}
	s.Serving = there.serving()
	if !s.Serving && named != p.Dir { // a server's socket is named after the folder it was given
		there.Env.Cwd = named
		s.Serving = there.serving()
	}
	if p.PlanDir != "" {
		s.Plan = PlanReady
		if _, err := os.Lstat(filepath.Join(p.PlanDir, "plan.yml")); errors.Is(err, fs.ErrNotExist) {
			s.Plan = PlanPeopleOnly
		} else if _, err := plan.Load(p.PlanDir); err != nil {
			s.Plan, s.PlanError = PlanInvalid, err.Error()
		}
	}
	return s, nil
}

func (a *App) printWorkspace(r workspaceReport, asJSON, doctor bool) {
	if asJSON {
		a.printJSON(r)
		return
	}
	line := func(indent, s string) {
		fmt.Fprintln(a.Stdout, indent+termtext.Clean(strings.ReplaceAll(s, "\n", " ")))
	}
	for _, is := range r.Issues {
		line("", is.String())
	}
	if r.Workspace == "" {
		if len(r.Issues) > 0 && r.Issues[0].Code == moonspec.CodeWorkspaceMissing {
			line("", i18n.Sprintf("write one that lists your repositories: %s", "https://github.com/atlana-ai-hq/atlana-moons/blob/main/docs/workspace.md"))
		}
		return
	}
	line("", i18n.Sprintf("workspace %s (%s)", r.Workspace, r.Dir))
	for _, p := range r.Projects {
		state := i18n.T("ok")
		if !p.OK {
			state = i18n.T("can't be used")
		}
		line("  ", fmt.Sprintf("%s (%s): %s", p.ID, p.Path, state))
		for _, is := range p.Issues {
			line("    ", strings.TrimPrefix(is.Field, "projects."+p.ID+".")+": "+is.Message)
		}
		for _, is := range p.Warnings {
			line("    ", i18n.Sprintf("warning: %s", is.Message))
		}
		if p.State != nil {
			for _, s := range p.State.lines() {
				line("    ", s)
			}
		}
	}
	if doctor {
		line("", i18n.T("Not checked: whether the moons app is open in a project, and which providers work (run `moons doctor` there)."))
	}
}

func (s *workspaceState) lines() []string {
	branch := s.Branch
	switch {
	case branch == "":
		branch = i18n.T("no branch checked out")
	case s.Head == "":
		branch = i18n.Sprintf("%s, no commits yet", branch)
	}
	out := []string{i18n.Sprintf("branch: %s · changed files: %d", branch, s.Changed)}
	moons := strings.Join(s.Project.Moons, ", ")
	if moons == "" {
		moons = i18n.T("none")
	}
	out = append(out, i18n.Sprintf("moons: %s", moons))
	for _, is := range s.Project.Issues {
		out = append(out, "  "+is.String())
	}
	switch s.Plan {
	case PlanReady:
		out = append(out, i18n.T("plan: moons can read it"))
	case PlanPeopleOnly:
		out = append(out, i18n.T("plan: for people only, it has no plan.yml"))
	case PlanInvalid:
		out = append(out, i18n.Sprintf("plan: can't be used (%s)", s.PlanError))
	}
	if s.Serving {
		out = append(out, i18n.T("`moons serve` is running here"))
	}
	return out
}

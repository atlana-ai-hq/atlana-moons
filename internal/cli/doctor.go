package cli

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// Project states `moons doctor` reports (US-53).
const (
	StateNoGit   = "no_git"
	StateNoMoons = "no_moons"
	StateInvalid = "invalid"
	StateReady   = "ready"
)

type doctorTool struct {
	Found   bool   `json:"found"`
	Version string `json:"version,omitempty"`
}

type doctorProvider struct {
	Provider  string `json:"provider"`
	Auth      string `json:"auth"`
	Connected bool   `json:"connected"`
	Hint      string `json:"hint,omitempty"`
}

type doctorProject struct {
	State        string           `json:"state"`
	Dir          string           `json:"dir"`
	Moons        []string         `json:"moons"`
	Orchestrator string           `json:"default_orchestrator,omitempty"`
	Issues       []moonspec.Issue `json:"issues"`
}

type doctorReport struct {
	Version   string                `json:"version"`
	Tools     map[string]doctorTool `json:"tools"`
	Providers []doctorProvider      `json:"providers"`
	Project   doctorProject         `json:"project"`
}

// doctor is `moons doctor [--json]` (US-53): what an AI agent needs to know
// before it sets up moons. It only reads, and never prints account details
// (the providers' hints say what to run, not who is logged in).
func (a *App) doctor(args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return ExitInvalid
	}
	r := doctorReport{Version: currentVersion(), Tools: map[string]doctorTool{}, Providers: []doctorProvider{}}
	r.Tools["git"] = a.tool("git")
	r.Tools["station"] = a.tool("station")
	if !r.Tools["station"].Found {
		r.Tools["station"] = a.tool("atlana") // its name before v0.1.19
	}
	r.Tools["atlana"] = r.Tools["station"] // for moons-setup skills up to v0.12.0
	for _, c := range a.providerChoices() {
		r.Providers = append(r.Providers, doctorProvider{Provider: c.Provider, Auth: c.Auth, Connected: c.Connected, Hint: c.Hint})
	}
	project, ok := a.projectState(r.Tools["git"].Found)
	if !ok {
		return ExitError
	}
	r.Project = project
	if *asJSON {
		a.printJSON(r)
		return ExitOK
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("moons %s", r.Version))
	for _, name := range []string{"git", "station"} {
		t := r.Tools[name]
		if t.Found {
			fmt.Fprintf(a.Stdout, "  %s: %s\n", name, t.Version)
		} else {
			fmt.Fprintf(a.Stdout, "  %s: %s\n", name, i18n.T("not found"))
		}
	}
	fmt.Fprintln(a.Stdout, i18n.T("providers:"))
	for _, p := range r.Providers {
		state := i18n.T("usable")
		if !p.Connected {
			state = i18n.T("not usable")
		}
		line := fmt.Sprintf("  %s (%s): %s", p.Provider, i18n.T(p.Auth), state)
		if !p.Connected && p.Hint != "" {
			line += " · " + p.Hint
		}
		fmt.Fprintln(a.Stdout, line)
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("project: %s (%s)", r.Project.State, r.Project.Dir))
	if len(r.Project.Moons) > 0 {
		fmt.Fprintln(a.Stdout, "  "+strings.Join(r.Project.Moons, ", "))
	}
	for _, is := range r.Project.Issues {
		fmt.Fprintln(a.Stdout, "  "+is.String())
	}
	return ExitOK
}

// tool says whether name is on PATH, and its version.
func (a *App) tool(name string) doctorTool {
	if a.Env.LookPath == nil {
		return doctorTool{}
	}
	if _, err := a.Env.LookPath(name); err != nil {
		return doctorTool{}
	}
	t := doctorTool{Found: true}
	if a.Env.Run != nil {
		if out, err := a.Env.Run(context.Background(), name, "--version"); err == nil {
			t.Version = strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
		}
	}
	return t
}

// projectState is the state of the project in the working folder.
func (a *App) projectState(git bool) (doctorProject, bool) {
	dir := filepath.Join(a.Env.Cwd, ".moons")
	p := doctorProject{Dir: dir, Moons: []string{}, Issues: []moonspec.Issue{}}
	inRepo := false
	if git && a.Env.Run != nil {
		_, err := a.Env.Run(context.Background(), "git", "-C", a.Env.Cwd, "rev-parse", "--is-inside-work-tree")
		inRepo = err == nil
	}
	if !inRepo {
		p.State = StateNoGit
		return p, true
	}
	if _, err := os.Stat(dir); err != nil {
		p.State = StateNoMoons
		return p, true
	}
	res, ok := a.load([]moonspec.Root{{Dir: dir, Source: moonspec.SourceProject}})
	if !ok {
		return p, false
	}
	p.Moons = names(res)
	p.Issues = orEmpty(res.Issues)
	switch {
	case len(res.Moons) == 0:
		p.State = StateNoMoons
	case !res.OK():
		p.State = StateInvalid
	default:
		p.State = StateReady
	}
	p.Orchestrator = res.Settings.Orchestrator.Default
	if orchs := res.Orchestrators(); p.Orchestrator == "" && len(orchs) == 1 {
		p.Orchestrator = orchs[0]
	}
	return p, true
}

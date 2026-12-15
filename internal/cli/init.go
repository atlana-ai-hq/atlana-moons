package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// Codes of `moons init` (US-53).
const (
	CodeProviderUnavailable = "provider_unavailable"
	CodeMoonExists          = "moon_exists"
)

// stateIgnore is the line init adds to .gitignore: what the app writes per
// run never belongs in the repo.
const stateIgnore = ".moons/state/"

// initResult is what `moons init --json` prints.
type initResult struct {
	OK      bool             `json:"ok"`
	DryRun  bool             `json:"dry_run,omitempty"`
	GitInit bool             `json:"git_init,omitempty"`
	Files   []string         `json:"files"`
	Plan    string           `json:"plan,omitempty"`
	Moons   []string         `json:"moons"`
	Default string           `json:"default_orchestrator,omitempty"`
	Next    string           `json:"next,omitempty"`
	Issues  []moonspec.Issue `json:"issues"`
}

// initProject is `moons init --team <file>` (US-53): a whole team from one
// spec, with no prompts, for AI agents and scripts. Every moon is written
// and checked in a staging folder first, so a team that fails writes
// nothing.
func (a *App) initProject(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	teamFile := fs.String("team", "", i18n.T("the team spec to write (like examples/team.yaml)"))
	force := fs.Bool("force", false, i18n.T("replace moons.yaml and moons that already exist"))
	dryRun := fs.Bool("dry-run", false, i18n.T("check the team and list the files, writing nothing"))
	asJSON := fs.Bool("json", false, i18n.T("print the result as JSON"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		return ExitInvalid
	}
	if *teamFile == "" {
		a.errorf(i18n.T("name the team spec with --team <file>"))
		return ExitInvalid
	}
	file := *teamFile
	if !filepath.IsAbs(file) {
		file = filepath.Join(a.Env.Cwd, file)
	}
	out := initResult{DryRun: *dryRun, Files: []string{}, Moons: []string{}}
	fail := func(code int, issues []moonspec.Issue) int {
		out.Issues = issues
		if *asJSON {
			a.printJSON(out)
		} else {
			for _, is := range issues {
				fmt.Fprintln(a.Stderr, is.String())
			}
			a.errorf(i18n.T("nothing was written"))
		}
		return code
	}
	team, issues := moonspec.LoadTeam(file)
	if len(issues) > 0 {
		return fail(ExitInvalid, issues)
	}
	if issues := a.teamProviders(file, team); len(issues) > 0 {
		return fail(ExitNotConnected, issues)
	}
	project := filepath.Join(a.Env.Cwd, ".moons")
	if !*force {
		if issues := teamConflicts(project, team); len(issues) > 0 {
			return fail(ExitError, issues)
		}
	}
	stage, issues, err := stageTeam(a.Env.Cwd, project, team)
	if stage != "" {
		defer os.RemoveAll(stage)
	}
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	if len(issues) > 0 {
		for i := range issues {
			issues[i].File = strings.Replace(issues[i].File, stage, project, 1)
		}
		return fail(ExitInvalid, issues)
	}
	rel := []string{"moons.yaml"}
	for _, m := range team.Moons {
		rel = append(rel, filepath.Join("moons", m.Name, "moon.yaml"))
		out.Moons = append(out.Moons, m.Name)
	}
	for _, r := range rel {
		out.Files = append(out.Files, filepath.Join(project, r))
	}
	if team.Plan != "" {
		out.Plan = team.Plan
		out.Files = append(out.Files, filepath.Join(a.Env.Cwd, ".atlana", "plan"))
	}
	out.Default = defaultOrchestrator(team)
	out.Next = nextStep(out.Default, team.Plan != "")
	if !*dryRun {
		if out.GitInit, err = a.ensureGit(); err != nil {
			a.errorf(err.Error())
			return ExitError
		}
		if err := moveTeam(stage, project, rel); err != nil {
			a.errorf(err.Error())
			return ExitError
		}
		if team.Plan != "" {
			if err := writeFile(filepath.Join(a.Env.Cwd, ".atlana", "plan"), []byte(team.Plan+"\n")); err != nil {
				a.errorf(err.Error())
				return ExitError
			}
		}
		if err := ignoreState(a.Env.Cwd); err != nil {
			a.errorf(err.Error())
			return ExitError
		}
	}
	out.OK, out.Issues = true, []moonspec.Issue{}
	if *asJSON {
		a.printJSON(out)
		return ExitOK
	}
	verb := i18n.T("wrote")
	if *dryRun {
		verb = i18n.T("would write")
	}
	if out.GitInit {
		fmt.Fprintln(a.Stdout, i18n.T("started a git repository here"))
	}
	for _, f := range out.Files {
		fmt.Fprintf(a.Stdout, "%s %s\n", verb, f)
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("next: %s", out.Next))
	return ExitOK
}

// teamProviders refuses moons on a provider this machine can't use now.
func (a *App) teamProviders(file string, t *moonspec.Team) []moonspec.Issue {
	usable := map[string]bool{}
	for _, c := range a.providerChoices() {
		if c.Connected {
			usable[c.Provider+"/"+c.Auth] = true
		}
	}
	var out []moonspec.Issue
	for i, m := range t.Moons {
		if m.Provider == "local" {
			continue
		}
		auth := m.Auth
		if auth == "" {
			auth = "subscription"
			if m.Provider == "openrouter" {
				auth = "api_key"
			}
		}
		if !usable[m.Provider+"/"+auth] {
			out = append(out, moonspec.Issue{File: file, Field: fmt.Sprintf("moons.%d.provider", i), Code: CodeProviderUnavailable,
				Message: i18n.Sprintf("%s (%s) isn't usable here; run `moons login %s` or pick another provider", m.Provider, auth, m.Provider)})
		}
	}
	return out
}

// teamConflicts lists what init would replace.
func teamConflicts(project string, t *moonspec.Team) []moonspec.Issue {
	var out []moonspec.Issue
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	if f := filepath.Join(project, "moons.yaml"); exists(f) {
		out = append(out, moonspec.Issue{File: f, Code: CodeMoonExists, Message: i18n.T("moons.yaml already exists; add --force to replace it")})
	}
	for _, m := range t.Moons {
		if f := moonspec.File(project, m.Name); exists(f) {
			out = append(out, moonspec.Issue{File: f, Code: CodeMoonExists, Message: i18n.Sprintf("moon %s already exists; add --force to replace it", m.Name)})
		}
	}
	return out
}

// stageTeam writes the team into a new folder under dir and loads it with
// the same checks as `moons validate`, on top of the moons already in
// project: with --force the result is the new team plus the moons it
// doesn't replace, and that whole project must be valid.
func stageTeam(dir, project string, t *moonspec.Team) (string, []moonspec.Issue, error) {
	stage, err := os.MkdirTemp(dir, ".moons-init-")
	if err != nil {
		return "", nil, err
	}
	settings, err := marshalSettings(t)
	if err != nil {
		return stage, nil, err
	}
	if err := writeFile(filepath.Join(stage, "moons.yaml"), settings); err != nil {
		return stage, nil, err
	}
	var channels []string
	for _, c := range t.Channels {
		channels = append(channels, c.Name)
	}
	for _, m := range t.Moons {
		ans := tui.Answers{Name: m.Name, Provider: m.Provider, Auth: m.Auth, Endpoint: m.Endpoint, Model: m.Model,
			Purpose: m.Purpose, Role: m.Role, Access: m.Access, Tasks: m.Tasks, Channels: m.Channels,
			Budget: m.Budget, MaxTokens: m.MaxTokens}
		if ans.Auth == "" {
			ans.Auth = "subscription"
		}
		if _, err := moonspec.Write(stage, tui.BuildMoon(ans), channels, true); err != nil {
			var ie *moonspec.InvalidError
			if errors.As(err, &ie) {
				return stage, ie.Issues, nil
			}
			return stage, nil, err
		}
	}
	res, err := moonspec.Load([]moonspec.Root{{Dir: project, Source: moonspec.SourceProject}, {Dir: stage, Source: moonspec.SourceProject}})
	if err != nil {
		return stage, nil, err
	}
	return stage, res.Issues, nil
}

// marshalSettings is the moons.yaml of a team: its channels and default.
func marshalSettings(t *moonspec.Team) ([]byte, error) {
	type orch struct {
		Default string `yaml:"default"`
	}
	y := struct {
		APIVersion   string             `yaml:"apiVersion"`
		Channels     []moonspec.Channel `yaml:"channels,omitempty"`
		Orchestrator *orch              `yaml:"orchestrator,omitempty"`
	}{APIVersion: moonspec.APIVersion, Channels: t.Channels}
	if t.Orchestrator.Default != "" {
		y.Orchestrator = &orch{t.Orchestrator.Default}
	}
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(y); err != nil {
		return nil, err
	}
	return b.Bytes(), enc.Close()
}

// moveTeam moves the staged files into the project. A file it replaces is
// kept aside until every move worked; if one fails, the moves already made
// are undone and the old files put back, so the project is as it was.
func moveTeam(stage, project string, rel []string) (err error) {
	type moved struct{ dst, backup string }
	var done []moved
	defer func() {
		for i := len(done) - 1; i >= 0; i-- {
			m := done[i]
			if err != nil {
				os.Remove(m.dst)
				if m.backup != "" {
					os.Rename(m.backup, m.dst)
				} else {
					os.Remove(filepath.Dir(m.dst)) // only if moveTeam made it and it is empty
				}
			} else if m.backup != "" {
				os.Remove(m.backup)
			}
		}
	}()
	for _, r := range rel {
		m := moved{dst: filepath.Join(project, r)}
		if err = os.MkdirAll(filepath.Dir(m.dst), 0o755); err != nil {
			return err
		}
		if _, statErr := os.Stat(m.dst); statErr == nil {
			m.backup = m.dst + ".init-old"
			if err = os.Rename(m.dst, m.backup); err != nil {
				return err
			}
		}
		if err = os.Rename(filepath.Join(stage, r), m.dst); err != nil {
			if m.backup != "" {
				os.Rename(m.backup, m.dst)
			}
			return err
		}
		done = append(done, m)
	}
	return nil
}

// ensureGit runs `git init` when the working folder isn't in a repository.
func (a *App) ensureGit() (bool, error) {
	if a.Env.Run == nil {
		return false, errors.New(i18n.T("git isn't available"))
	}
	ctx := context.Background()
	if _, err := a.Env.Run(ctx, "git", "-C", a.Env.Cwd, "rev-parse", "--is-inside-work-tree"); err == nil {
		return false, nil
	}
	if out, err := a.Env.Run(ctx, "git", "-C", a.Env.Cwd, "init", "-q"); err != nil {
		return false, fmt.Errorf("git init: %v %s", err, strings.TrimSpace(string(out)))
	}
	return true, nil
}

// ignoreState adds .moons/state/ to the folder's .gitignore once.
func ignoreState(dir string) error {
	f := filepath.Join(dir, ".gitignore")
	b, err := os.ReadFile(f)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(l) == stateIgnore || strings.TrimSpace(l) == "/"+stateIgnore {
			return nil
		}
	}
	if len(b) > 0 && !bytes.HasSuffix(b, []byte("\n")) {
		b = append(b, '\n')
	}
	return os.WriteFile(f, append(b, stateIgnore+"\n"...), 0o644)
}

func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// defaultOrchestrator is the orchestrator a /goal goes to: the named
// default, else the only one.
func defaultOrchestrator(t *moonspec.Team) string {
	if t.Orchestrator.Default != "" {
		return t.Orchestrator.Default
	}
	for _, m := range t.Moons {
		if moonspec.Role(m.Role) == moonspec.RoleOrchestrator {
			return m.Name
		}
	}
	return ""
}

// nextStep is what the person runs after init.
func nextStep(orchestrator string, plan bool) string {
	switch {
	case plan:
		return i18n.T("run `moons`, then /distribute to start the plan's ready streams")
	case orchestrator != "":
		return i18n.Sprintf("run `moons`, then /goal <what to build> for %s", orchestrator)
	default:
		return i18n.T("run `moons` and open a moon's chat")
	}
}

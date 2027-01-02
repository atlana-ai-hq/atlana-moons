// Package cli implements the `moons` commands with the standard library flag
// package. Everything that comes from the system goes through Env, so tests
// never touch the real HOME or PATH.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/atlana-ai-hq/atlana-moons/internal/budget"
	"github.com/atlana-ai-hq/atlana-moons/internal/sources"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/config"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/anthropicapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/claudecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/cliproc"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/codexcli"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/geminiapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/geminicli"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/grokcli"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/openaiapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/opencodecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/openrouterapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/xaiapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// Exit codes from the tech spec.
const (
	ExitOK           = 0
	ExitError        = 1
	ExitInvalid      = 2
	ExitNotConnected = 3
)

// Env is everything the CLI takes from the system.
type Env struct {
	ConfigDir string // the OS config directory (os.UserConfigDir)
	GlobalDir string // global moons root (~/.config/atlana-moons)
	Cwd       string // working directory; the project root is <Cwd>/.moons
	DataDir   string // state of global moons (~/.local/share/atlana-moons)
	LogDir    string // moons.log (~/.local/state/atlana-moons)
	LookPath  func(string) (string, error)
	Run       claudecli.Runner
	Command   claudecli.Commander // builds streaming commands; nil uses exec.Command
	Keys      *auth.Keys          // API keys; nil behaves as no keychain and no env
	HTTP      *http.Client        // API-key drivers; nil uses http.DefaultClient
	Getenv    func(string) string // GITHUB_TOKEN for `moons add`; nil reads none
	Sources   *sources.Fetcher    // `moons add` downloads; nil talks to GitHub
}

// SystemRunner runs a real command and returns its standard output.
func SystemRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// App is the moons CLI.
type App struct {
	Stdout, Stderr io.Writer
	Stdin          io.Reader // API key entry; masked when it is a terminal
	Env            Env
	// Drivers overrides the provider drivers (tests); nil uses Env.
	Drivers []provider.Driver
	// RunProgram runs the TUI (tests replace it); nil starts Bubble Tea.
	RunProgram func(tea.Model) error
	// ServeContext ends `moons serve` (tests cancel it); nil runs until a signal.
	ServeContext context.Context

	// autoApprove is --auto-approve (US-41): this run only, never a file.
	autoApprove bool
	// ui is --ui: the view the app opens with, this run only (ADR 0009).
	ui string
	// ledger is the project's budget while a session runs
	// (deterministic-first US-4).
	ledger *budget.Ledger
	// hold is the workspace's hold on this project, for the server that
	// `moons workspace serve` starts (US-55); nil everywhere else.
	hold *workspace.Hold
	// goalsShared says that another moons runs this project's orchestrators.
	goalsShared bool
	// ServeCommand is the command that serves one project of a workspace
	// (tests replace it); nil runs this same program.
	ServeCommand func(args ...string) (*exec.Cmd, error)
}

func (a *App) drivers() []provider.Driver {
	if a.Drivers != nil {
		return a.Drivers
	}
	run, command := cliproc.Runner(a.Env.Run), cliproc.Commander(a.Env.Command)
	runDir := a.runDir()
	return []provider.Driver{
		&claudecli.Driver{LookPath: a.Env.LookPath, Run: a.Env.Run, Command: a.Env.Command, PermCommand: permCommand()},
		&anthropicapi.Driver{Keys: a.Env.Keys, HTTP: a.Env.HTTP},
		&grokcli.Driver{LookPath: a.Env.LookPath, Run: run, Command: command, TempDir: runDir},
		&xaiapi.Driver{Keys: a.Env.Keys, HTTP: a.Env.HTTP},
		&opencodecli.Driver{LookPath: a.Env.LookPath, Run: run, Command: command, TempDir: runDir, LogPath: opencodecli.LogPath(a.Env.Getenv)},
		&codexcli.Driver{LookPath: a.Env.LookPath, Run: run, Command: command, TempDir: runDir},
		&openaiapi.Driver{Keys: a.Env.Keys, HTTP: a.Env.HTTP},
		&openrouterapi.Driver{Keys: a.Env.Keys, HTTP: a.Env.HTTP},
		&geminicli.Driver{LookPath: a.Env.LookPath, Run: run, Command: command},
		&geminiapi.Driver{Keys: a.Env.Keys, HTTP: a.Env.HTTP},
	}
}

// runDir is the private parent of the CLI drivers' run folders: <state
// dir>/run, kept 0700 so no other user can plant config next to a run. It
// is "" (the system temp dir) only when there is no state dir.
func (a *App) runDir() string {
	if a.Env.LogDir == "" {
		return ""
	}
	return filepath.Join(a.Env.LogDir, "run")
}

// Run executes the command line and returns the exit code.
func (a *App) Run(args []string) int {
	fs := flag.NewFlagSet("moons", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	version := fs.Bool("version", false, i18n.T("print the version and exit"))
	lang := fs.String("lang", "", i18n.T("output language: en or pt-BR"))
	auto := fs.Bool("auto-approve", false, i18n.T("answer every approval yes for this run"))
	ui := a.uiFlag(fs)
	fs.Usage = func() { a.usage() }
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitError
	}
	if *lang != "" {
		switch strings.ToLower(*lang) {
		case "en":
			i18n.Set(i18n.English)
		case "pt-br", "pt":
			i18n.Set(i18n.Portuguese)
		default:
			a.errorf(i18n.Sprintf("unknown language %q (use en or pt-BR)", *lang))
			return ExitError
		}
	}
	if *version {
		fmt.Fprintln(a.Stdout, "moons", currentVersion())
		return ExitOK
	}
	rest := fs.Args()
	a.autoApprove = *auto
	if !a.setUI(*ui) {
		return ExitInvalid
	}
	if len(rest) == 0 {
		return a.runTUI()
	}
	if *auto && rest[0] != "serve" {
		a.errorf(i18n.Sprintf("--auto-approve works with moons and moons serve, not %s", rest[0]))
		return ExitInvalid
	}
	if *ui != "" && rest[0] != "attach" {
		a.errorf(i18n.Sprintf("--ui works with moons and moons attach, not %s", rest[0]))
		return ExitInvalid
	}
	switch rest[0] {
	case "login":
		return a.login(rest[1:])
	case "logout":
		return a.logout(rest[1:])
	case "validate":
		return a.validate(rest[1:])
	case "ls":
		return a.ls(rest[1:])
	case "new":
		return a.newMoon(rest[1:])
	case "init":
		return a.initProject(rest[1:])
	case "doctor":
		return a.doctor(rest[1:])
	case "workspace":
		return a.workspaceCmd(rest[1:])
	case "add":
		return a.add(rest[1:])
	case "search":
		return a.search(rest[1:])
	case "attach":
		return a.attach(rest[1:])
	case "serve":
		return a.serve(rest[1:])
	case "task-run": // US-33: started by moons over ssh
		return a.taskRun(rest[1:])
	case "publish":
		return a.publish(rest[1:])
	case "constellations":
		return a.constellationsCmd(rest[1:])
	case "remove":
		return a.remove(rest[1:])
	case "usage":
		return a.usageReport(rest[1:])
	case "memory":
		return a.memory(rest[1:])
	case "roles":
		return a.roles(rest[1:])
	case "tasks":
		return a.tasksCmd(rest[1:])
	case "op":
		return a.op(rest[1:])
	case "workflow", "workflows":
		return a.workflowCmd(rest[1:])
	case "budget":
		return a.budgetCmd(rest[1:])
	case "pause":
		return a.pause(rest[1:], false)
	case "resume":
		return a.pause(rest[1:], true)
	case "permission-mcp": // internal: claude starts it for approvals
		return a.permissionMCP(rest[1:])
	case "orchestrator-mcp": // internal: the orchestrator's tools (US-42)
		return a.orchestratorMCP(rest[1:])
	case "help":
		a.usage()
		return ExitOK
	default:
		a.errorf(i18n.Sprintf("unknown command %q", rest[0]))
		a.usage()
		return ExitError
	}
}

func (a *App) usage() {
	fmt.Fprint(a.Stderr, i18n.T(`Usage: moons [--lang en|pt-BR] [--ui classic|mission] [--auto-approve] [command]

With no command, moons opens the terminal app.

Commands:
  login [provider] [--json]   show and enable the providers moons can use
  logout <provider>           stop moons from using a provider
  validate [root] [--json]    check moon files (default: global and ./.moons)
  ls [--root dir] [--json] [--sources]
                              list moons and where they come from (--sources: what add pinned)
  new [--global]              create a moon with a short wizard
  new <name> --provider p --purpose "…" --task "…" [flags]
                              create a moon without the wizard (flags: moons new -h)
  init --team <file> [--force] [--dry-run] [--json]
                              write a whole team from one spec (made for AI agents)
  doctor [--json]             what is installed, which providers work, and the project's state
  workspace validate|doctor [--root dir] [--json]
                              check the repositories listed in moons-workspace.yaml
  workspace serve [--root dir]
                              run the moons of every listed repository
  workspace delegate <project>/<moon> "<prompt>"
                              hand a task to a moon of one project
  workspace tasks [--all] [--json] | show <project>/<id> [--json]
                              the tasks of every project, and what approving one would merge
  workspace tasks approve <project>/<id> --commit <commit> [note]
                              merge the commit that show printed
  workspace tasks reject <project>/<id> <text> | cancel|discard|resume <project>/<id>
  workspace goal check|start <file> [--yes]
                              a goal whose steps are in several repositories
  workspace goal [<goal>] [--all] [--json] | resume <goal> [step] [--budget 300k|none] | cancel <goal>
                              where each step stands; let a goal go on, or stop it
  add <source|name> [--to moon] [--global] [--force] [--yes]
                              install moons, or a pack into a moon, from github:owner/repo//path@ref
                              or by name from Constellations
  search [words] [--kind moon|pack]
                              find shared moons and packs in Constellations
  publish <moon> --source github:…
                              print the Constellations entry for a moon (sends nothing)
  constellations check [file] validate a constellations.json
  serve [--root dir] [--auto-approve]
                              run the project's moons with no TUI, for "moons attach"
  attach [user@host] [--root dir] [--ui classic|mission]
                              open the TUI on a running "moons serve", here or over ssh
  remove <moon> | --pack <pack> --from <moon>
                              remove what add installed
  usage [--since 7d] [--by moon|channel|group] [--json]
                              tokens used per moon, channel or group
  memory [--root dir] [--json]
                              each moon's Basalto memory and how its model reads it
  roles assign <moon> --stream <id>
                              give a worker its own git worktree for a stream
  roles distribute [--dry-run]
                              start the plan's ready streams as tasks, through moons serve
  roles done <moon>           free a worker whose stream is merged
  roles release <moon>        remove a worker's worktree and keep its branch
  roles status [--json]       show the streams and who works on them, pauses and alerts
  tasks [--all] [--json]      list delegated tasks; tasks show|log <id> for one
  tasks prune [--older-than 30d] [--dry-run]
                              remove the folders of tasks that ended
  tasks approve <id> [note] | reject <id> <text> | cancel|discard|resume <id>
                              answer a task through the running "moons serve"
  tasks resolve <id> [@moon]  resolve a task's merge conflict in a new task, through "moons serve"
  pause <moon>                stop a moon now; it starts no turn until you resume it
  resume <moon>               let a paused moon go on
  op list [--json]            list the operations moons runs without a model
  op run <id> [--input json] [--allow cap,…] [--log file] [--reuse] [--json]
                              run one; exits 2 when it was refused and never ran
  op enable|disable <pack>    let this project use a pack, such as go (go.test, go.build, go.vet)
  workflow [list] | validate | show <run>
                              the workflows in .moons/workflows and their runs
  workflow run <name> | status [run] | cancel|resume <run> | approve|reject <run> <step>
                              run one or answer its gate, through "moons serve"
  budget [status]             what the project's model calls used, against moons.yaml budget:
  budget raise <tokens> [calls] | reset | resume
                              change it after a typed yes, through "moons serve"
  help                        show this help

Flags:
  --version                   print the version
  --ui classic|mission        the view to open; /ui switches (default: classic)
  --auto-approve              answer every approval yes for this run: task merges, and
                              ask prompts of moons working in a worktree
`))
}

func (a *App) errorf(msg string) { fmt.Fprintln(a.Stderr, "moons:", msg) }

func (a *App) configPath() string { return config.Path(a.Env.ConfigDir) }

func (a *App) find(name string) provider.Driver {
	for _, d := range a.drivers() {
		if d.Provider() == name {
			return d
		}
	}
	return nil
}

func (a *App) known() string {
	var names []string
	for _, d := range a.drivers() {
		if !slices.Contains(names, d.Provider()) {
			names = append(names, d.Provider())
		}
	}
	return strings.Join(append(names, "local"), ", ")
}

// login checks every provider (or one) and prints a status table. Naming a
// provider also turns it back on after `moons logout`. Nothing else is stored.
func (a *App) login(args []string) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	apiKey := fs.String("api-key", "", i18n.T("enter and save an API key for a provider (anthropic, xai, openai, gemini or openrouter)"))
	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	if *apiKey != "" {
		return a.loginAPIKey(*apiKey)
	}
	cfg, err := config.Load(a.configPath())
	if err != nil {
		a.errorf(i18n.Sprintf("can't read the config: %v", err))
		return ExitError
	}
	drivers := a.drivers()
	if fs.NArg() > 0 && fs.Arg(0) == "local" {
		drivers = nil
	} else if fs.NArg() > 0 {
		if a.find(fs.Arg(0)) == nil {
			a.errorf(i18n.Sprintf("unknown provider %q (known: %s)", fs.Arg(0), a.known()))
			return ExitInvalid
		}
		drivers = slices.DeleteFunc(drivers, func(d provider.Driver) bool { return d.Provider() != fs.Arg(0) })
	}

	var out []provider.Status
	for _, d := range drivers {
		st, err := d.Check(context.Background())
		if err != nil {
			st = provider.Status{Provider: d.Provider(), Driver: d.ID(), State: provider.StateError, Hint: err.Error()}
		}
		if fs.NArg() > 0 && st.Connected() && cfg.IsDisabled(d.Provider()) {
			cfg.SetDisabled(d.Provider(), false)
			if err := config.Save(a.configPath(), cfg); err != nil {
				a.errorf(i18n.Sprintf("can't save the config: %v", err))
				return ExitError
			}
		}
		if st.Connected() && cfg.IsDisabled(d.Provider()) {
			st.State = provider.StateDisconnected
			st.Hint = i18n.Sprintf("run `moons login %s` to use it again", d.Provider())
		}
		out = append(out, st)
	}
	if fs.NArg() == 0 || fs.Arg(0) == "local" {
		local := a.localStatuses()
		if len(local) == 0 && fs.NArg() > 0 {
			a.errorf(i18n.T("no moon uses `provider: local` yet; add one with an `endpoint:` (see `moons new`)"))
			return ExitNotConnected
		}
		out = append(out, local...)
	}

	if *asJSON {
		enc := json.NewEncoder(a.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(out)
	} else {
		a.table(out)
	}
	for _, st := range out {
		if st.Connected() {
			return ExitOK
		}
	}
	return ExitNotConnected
}

func (a *App) table(sts []provider.Status) {
	tw := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("PROVIDER\tMODE\tSTATUS\tDETAILS"))
	for _, st := range sts {
		details := st.Hint
		if st.Connected() {
			details = strings.Join(strings.Fields(st.Driver+" "+st.Version+" "+st.Plan), " ")
			if st.Hint != "" { // a limit of a working driver, e.g. no streaming
				details += " (" + st.Hint + ")"
			}
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", st.Provider, i18n.T(string(st.Mode)), i18n.T(string(st.State)), details)
	}
	tw.Flush()
}

// logout turns a provider off for moons. The provider's own CLI login is left alone.
func (a *App) logout(args []string) int {
	if len(args) != 1 {
		a.errorf(i18n.T("usage: moons logout <provider>"))
		return ExitInvalid
	}
	name := args[0]
	if a.find(name) == nil {
		a.errorf(i18n.Sprintf("unknown provider %q (known: %s)", name, a.known()))
		return ExitInvalid
	}
	cfg, err := config.Load(a.configPath())
	if err != nil {
		a.errorf(i18n.Sprintf("can't read the config: %v", err))
		return ExitError
	}
	cfg.SetDisabled(name, true)
	if err := config.Save(a.configPath(), cfg); err != nil {
		a.errorf(i18n.Sprintf("can't save the config: %v", err))
		return ExitError
	}
	a.removeKeys(name)
	fmt.Fprintln(a.Stdout, i18n.Sprintf("%s is disconnected for moons; its own CLI login was not changed", name))
	return ExitOK
}

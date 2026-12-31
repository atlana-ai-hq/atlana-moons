package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
	"path/filepath"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/config"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// list is a repeatable string flag (--task, --channel).
type list []string

func (l *list) String() string     { return strings.Join(*l, ",") }
func (l *list) Set(v string) error { *l = append(*l, v); return nil }

// newMoon is `moons new [--global]` (US-10): the setup wizard, full screen.
// With a name, `moons new <name> --provider … --purpose … --task …` writes
// the moon in one go, without the TUI (US-20; same flags as `station new moon`).
func (a *App) newMoon(args []string) int {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	global := fs.Bool("global", false, i18n.T("create the moon in the global folder instead of ./.moons"))
	var ans tui.Answers
	var tasks, channels list
	fs.StringVar(&ans.Provider, "provider", "", i18n.T("claude, grok, opencode, openai, gemini, openrouter or local"))
	fs.StringVar(&ans.Auth, "auth", "subscription", i18n.T("subscription or api_key"))
	fs.StringVar(&ans.Endpoint, "endpoint", "", i18n.T("the server URL, only for --provider local"))
	fs.StringVar(&ans.Model, "model", "", i18n.T("the model; empty uses the provider's default"))
	fs.StringVar(&ans.Purpose, "purpose", "", i18n.T("one line: what this moon is for"))
	fs.StringVar(&ans.Role, "role", "", i18n.T("worker, orchestrator or watcher; empty sets no role"))
	fs.StringVar(&ans.Access, "access", "", i18n.T("what it may change: read, ask or write; empty keeps file and shell tools off"))
	fs.Var(&tasks, "task", i18n.T("a task; repeat for more"))
	fs.Var(&channels, "channel", i18n.T("a channel from moons.yaml; repeat for more"))
	var fallbacks list
	fs.Var(&fallbacks, "fallback", i18n.T("a backup model, provider or provider/model, tried when the model fails; repeat for more"))
	fs.IntVar(&ans.Budget, "budget", 0, i18n.T("max tokens per session; 0 means no limit"))
	fs.IntVar(&ans.MaxTokens, "max-tokens", 0, i18n.T("the context window; 0 uses 100000"))
	force := fs.Bool("force", false, i18n.T("replace an existing moon.yaml"))
	asJSON := fs.Bool("json", false, i18n.T("print the result as JSON"))
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") { // `new <name> --flags`
		ans.Name, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	if ans.Name == "" && fs.NArg() == 1 {
		ans.Name = fs.Arg(0)
	} else if fs.NArg() > 0 {
		return ExitInvalid
	}
	if ans.Name != "" {
		ans.Tasks, ans.Channels, ans.Fallback = tasks, channels, fallbacks
		return a.newMoonFromFlags(ans, *global, *force, *asJSON)
	}
	if fs.NFlag() > 0 && !(fs.NFlag() == 1 && *global) {
		a.errorf(i18n.T("give the moon's name to create it from flags: moons new <name> --provider … --purpose … --task …"))
		return ExitInvalid
	}
	cfg, ok := a.newMoonConfig(*global)
	if !ok {
		return ExitError
	}
	p := &tui.WizardProgram{W: tui.NewWizard(cfg)}
	run := a.RunProgram
	if run == nil {
		run = func(m tea.Model) error {
			_, err := tea.NewProgram(m).Run()
			return err
		}
	}
	if err := run(p); err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	fmt.Fprintln(a.Stdout, p.W.DoneMessage())
	if p.W.Cancelled {
		return ExitError
	}
	return ExitOK
}

// newMoonConfig is the wizard's view of the app: where the file goes, the
// declared channels, and every provider with its connection state.
func (a *App) newMoonConfig(global bool) (tui.NewMoonConfig, bool) {
	root := filepath.Join(a.Env.Cwd, ".moons")
	if global {
		root = a.Env.GlobalDir
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return tui.NewMoonConfig{}, false
	}
	var channels []string
	for _, c := range res.Settings.Channels {
		channels = append(channels, c.Name)
	}
	models := func(endpoint string) ([]string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), localapi.CheckTimeout)
		defer cancel()
		return a.localDriver(endpoint).Models(ctx)
	}
	return tui.NewMoonConfig{Root: root, Channels: channels, Providers: a.providerChoices, Models: models}, true
}

// providerChoices checks every driver once; disconnected ones are listed too.
func (a *App) providerChoices() []tui.ProviderChoice {
	cfg, _ := config.Load(a.configPath())
	var out []tui.ProviderChoice
	for _, d := range a.drivers() {
		mode := string(driverMode(d))
		c := tui.ProviderChoice{Provider: d.Provider(), Auth: mode,
			Label: fmt.Sprintf("%s · %s (%s)", d.Provider(), i18n.T(mode), d.ID())}
		st, err := d.Check(context.Background())
		switch {
		case err != nil:
			c.Hint = err.Error()
		case cfg.IsDisabled(d.Provider()):
			c.Hint = i18n.Sprintf("run `moons login %s` to use it again", d.Provider())
		default:
			c.Connected, c.Hint = st.Connected(), st.Hint
		}
		out = append(out, c)
	}
	// Local models need no login; the wizard asks for the endpoint (US-15).
	return append(out, tui.ProviderChoice{Provider: "local", Auth: string(provider.ModeLocal), Connected: true,
		Label: i18n.T("local · OpenAI-compatible server (local-api)")})
}

// newMoonFromFlags writes the moon the flags describe (US-20).
func (a *App) newMoonFromFlags(ans tui.Answers, global, force, asJSON bool) int {
	var problems []string
	if !tui.ValidName(ans.Name) {
		problems = append(problems, i18n.T("use 2-41 lowercase letters, digits and dashes, starting with a letter or digit"))
	}
	if ans.Provider == "" {
		problems = append(problems, i18n.T("--provider is required"))
	}
	if strings.TrimSpace(ans.Purpose) == "" {
		problems = append(problems, i18n.T("--purpose is required"))
	}
	if len(ans.Tasks) == 0 {
		problems = append(problems, i18n.T("name at least one task with --task"))
	}
	if ans.Provider == "local" {
		if _, err := localapi.Base(ans.Endpoint); err != nil {
			problems = append(problems, err.Error())
		}
	} else if ans.Endpoint != "" {
		problems = append(problems, i18n.T("--endpoint is only for --provider local"))
	}
	if ans.Auth != "subscription" && ans.Auth != "api_key" {
		problems = append(problems, i18n.T("--auth is subscription or api_key"))
	}
	switch moonspec.Role(ans.Role) {
	case "", moonspec.RoleWorker, moonspec.RoleOrchestrator, moonspec.RoleWatcher:
	default:
		problems = append(problems, i18n.Sprintf("%s: --role is worker, orchestrator or watcher", moonspec.CodeInvalidRole))
	}
	switch ans.Access {
	case "", provider.AccessRead, provider.AccessAsk, provider.AccessWrite:
	default:
		problems = append(problems, i18n.Sprintf("%s: --access is read, ask or write", moonspec.CodeInvalidAccess))
	}
	if ans.Budget < 0 || ans.MaxTokens < 0 {
		problems = append(problems, i18n.T("token counts can't be negative"))
	}
	if len(ans.Fallback) > 0 {
		if _, err := moonspec.ParseFallback(ans.Fallback, tui.BuildMoon(tui.Answers{Provider: ans.Provider, Auth: ans.Auth, Endpoint: ans.Endpoint})); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		a.errorf(strings.Join(problems, "; "))
		return ExitInvalid
	}
	cfg, ok := a.newMoonConfig(global)
	if !ok {
		return ExitError
	}
	path, err := moonspec.Write(cfg.Root, tui.BuildMoon(ans), cfg.Channels, force)
	switch {
	case errors.Is(err, moonspec.ErrExists):
		a.errorf(i18n.Sprintf("%s already exists; add --force to replace it", path))
		return ExitError
	case err != nil:
		a.errorf(err.Error())
		return ExitInvalid
	}
	connected, hint := true, ""
	if ans.Provider != "local" {
		connected = false
		for _, p := range a.providerChoices() {
			if p.Provider == ans.Provider && p.Connected {
				connected = true
			}
		}
		if !connected {
			hint = i18n.Sprintf("run `moons login %s` before using it", ans.Provider)
		}
	}
	if asJSON {
		json.NewEncoder(a.Stdout).Encode(map[string]any{"path": path, "provider_connected": connected, "role": ans.Role, "access": ans.Access})
		return ExitOK
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("wrote %s", path))
	if hint != "" {
		fmt.Fprintln(a.Stdout, hint)
	}
	return ExitOK
}

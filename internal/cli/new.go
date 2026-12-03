package cli

import (
	"context"
	"flag"
	"fmt"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/config"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// newMoon is `moons new [--global]` (US-10): the setup wizard, full screen.
func (a *App) newMoon(args []string) int {
	fs := flag.NewFlagSet("new", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	global := fs.Bool("global", false, i18n.T("create the moon in the global folder instead of ./.moons"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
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

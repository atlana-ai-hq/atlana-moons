package cli

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// ScreenFile is the person's own choices for the screen, next to their global
// moons. It is theirs to write: moons never changes it, and an attached
// terminal reads the one of the machine it runs on.
const ScreenFile = "screen.yaml"

// attention is how the person wants what waits to be shown. A file with a
// mistake never stops the app: the usual way is used, and problem says why.
func (a *App) attention() (mode, problem string) {
	mode = tui.AttentionPulse
	if a.Env.GlobalDir != "" {
		path := filepath.Join(a.Env.GlobalDir, ScreenFile)
		chosen, err := readScreen(path)
		if err != nil {
			problem = i18n.Sprintf("%s is ignored: %v", ScreenFile, err) // short: the footer is one line
			a.errorf(i18n.Sprintf("%s is ignored: %v", path, err))
		} else if chosen != "" {
			mode = chosen
		}
	}
	if mode == tui.AttentionPulse && a.Env.Getenv != nil && a.Env.Getenv("NO_COLOR") != "" {
		mode = tui.AttentionHighlight // there is no colour to pulse
	}
	return mode, problem
}

func readScreen(path string) (attention string, err error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	var s struct {
		Attention string `yaml:"attention"`
	}
	d := yaml.NewDecoder(f)
	d.KnownFields(true)
	if err := d.Decode(&s); err != nil && !errors.Is(err, io.EOF) { // empty is fine
		return "", err
	}
	switch s.Attention {
	case "", tui.AttentionPulse, tui.AttentionHighlight, tui.AttentionNeutral:
		return s.Attention, nil
	}
	return "", errors.New(i18n.Sprintf("attention is %q; use pulse, highlight or neutral", s.Attention))
}

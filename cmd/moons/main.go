// Command moons runs a team of AI agents (moons) in the terminal.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/atlana-ai-hq/atlana-moons/internal/auth"
	"github.com/atlana-ai-hq/atlana-moons/internal/cli"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

func main() {
	i18n.Set(i18n.Detect(os.Getenv))
	dir, err := os.UserConfigDir()
	if err != nil {
		fmt.Fprintln(os.Stderr, "moons:", err)
		os.Exit(1)
	}
	cwd, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "moons:", err)
		os.Exit(1)
	}
	app := &cli.App{
		Stdout: os.Stdout, Stderr: os.Stderr, Stdin: os.Stdin,
		Env: cli.Env{
			ConfigDir: dir, GlobalDir: globalDir(), Cwd: cwd,
			DataDir: xdg("XDG_DATA_HOME", ".local/share"), LogDir: xdg("XDG_STATE_HOME", ".local/state"),
			LookPath: exec.LookPath, Run: cli.SystemRunner,
			Getenv: os.Getenv,
			Keys:   &auth.Keys{Backend: auth.System(), Getenv: os.Getenv},
		},
	}
	os.Exit(app.Run(os.Args[1:]))
}

// globalDir is $XDG_CONFIG_HOME/atlana-moons, or ~/.config/atlana-moons.
func globalDir() string {
	if x := os.Getenv("XDG_CONFIG_HOME"); x != "" {
		return filepath.Join(x, "atlana-moons")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "atlana-moons")
}

// xdg is $<env>/atlana-moons, or ~/<fallback>/atlana-moons.
func xdg(env, fallback string) string {
	if x := os.Getenv(env); x != "" {
		return filepath.Join(x, "atlana-moons")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, fallback, "atlana-moons")
}

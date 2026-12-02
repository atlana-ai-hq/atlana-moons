// Command moons runs a team of AI agents (moons) in the terminal.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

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
		Stdout: os.Stdout, Stderr: os.Stderr,
		Env: cli.Env{
			ConfigDir: dir, GlobalDir: globalDir(), Cwd: cwd,
			LookPath: exec.LookPath, Run: cli.SystemRunner,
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

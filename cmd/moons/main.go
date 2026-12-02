// Command moons runs a team of AI agents (moons) in the terminal.
package main

import (
	"fmt"
	"os"
	"os/exec"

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
	app := &cli.App{
		Stdout: os.Stdout, Stderr: os.Stderr,
		Env: cli.Env{ConfigDir: dir, LookPath: exec.LookPath, Run: cli.SystemRunner},
	}
	os.Exit(app.Run(os.Args[1:]))
}

package cli

import (
	"flag"
	"os"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/permmcp"
)

// permCommand is how claude starts moons' permission MCP server: this same
// binary. nil when the path is unknown (approvals are then off).
func permCommand() []string {
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	return []string{exe, "permission-mcp"}
}

// permissionMCP runs `moons permission-mcp --socket <path>`, the MCP server
// claude calls for permission prompts. It is internal: claude starts it.
func (a *App) permissionMCP(args []string) int {
	fs := flag.NewFlagSet("permission-mcp", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	socket := fs.String("socket", "", "")
	if fs.Parse(args) != nil || *socket == "" {
		a.errorf(i18n.T("permission-mcp needs --socket"))
		return ExitError
	}
	ask := func(r permmcp.Request) permmcp.Answer { return permmcp.Ask(*socket, r) }
	if err := permmcp.Serve(a.Stdin, a.Stdout, ask); err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	return ExitOK
}

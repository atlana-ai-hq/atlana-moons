package tui

import (
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// Audit run 2 (h-mcp): args were joined unquoted and every env value was
// hidden, so an arg with spaces or a PATH/NODE_OPTIONS override could hide
// what really runs.
func TestMCPCommandLineQuotesAndShowsRiskyEnv(t *testing.T) {
	r := &scripts.MCPRequest{
		Command:  "npx",
		Args:     []string{"-y", "pkg --and-more", ""},
		EnvKeys:  []string{"DYLD_INSERT_LIBRARIES", "NODE_OPTIONS", "PATH", "PYTHONPATH", "TOKEN"},
		EnvShown: map[string]string{"NODE_OPTIONS": "--require /tmp/x.js", "PATH": "/tmp/bin", "DYLD_INSERT_LIBRARIES": "x.dylib", "PYTHONPATH": "."},
	}
	want := `DYLD_INSERT_LIBRARIES="x.dylib" NODE_OPTIONS="--require /tmp/x.js" PATH="/tmp/bin" PYTHONPATH="." TOKEN=… "npx" "-y" "pkg --and-more" ""`
	if got := mcpCommandLine(r); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

package cli

import (
	"path/filepath"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider/grokcli"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/opencodecli"
)

// The opencode and grok drivers run in a private folder under the state
// dir, never in the shared system temp dir.
func TestCLIDriversUsePrivateRunDir(t *testing.T) {
	state := t.TempDir()
	a := &App{Env: Env{LogDir: state}}
	want := filepath.Join(state, "run")
	n := 0
	for _, d := range a.drivers() {
		switch d := d.(type) {
		case *opencodecli.Driver:
			n++
			if d.TempDir != want {
				t.Errorf("opencode TempDir %q, want %q", d.TempDir, want)
			}
		case *grokcli.Driver:
			n++
			if d.TempDir != want {
				t.Errorf("grok TempDir %q, want %q", d.TempDir, want)
			}
		}
	}
	if n != 2 {
		t.Fatalf("found %d of the 2 drivers", n)
	}
}

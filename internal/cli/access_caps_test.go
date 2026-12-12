package cli

import (
	"slices"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// Each real driver's Capabilities must match provider.AccessLevels, which
// moonspec (and atlana-station's copy) use to validate access (US-37).
func TestDriverCapabilitiesMatchTable(t *testing.T) {
	a := &App{Env: Env{LookPath: func(string) (string, error) { return "", nil }}}
	for _, d := range a.drivers() {
		mode := provider.ModeSubscription
		if m, ok := d.(interface{ Mode() provider.Mode }); ok {
			mode = m.Mode()
		}
		got, want := provider.Capabilities(d), provider.AccessLevels(d.Provider(), mode)
		if !slices.Equal(got, want) {
			t.Errorf("%s: Capabilities %v, table %v", d.ID(), got, want)
		}
	}
}

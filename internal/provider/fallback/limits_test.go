package fallback_test

import (
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/claudecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/codexcli"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/fallback"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/xaiapi"
)

func TestLimitsToolsNeedsEveryModel(t *testing.T) {
	entries := func(ds ...provider.Driver) provider.Driver {
		f := &fallback.Driver{}
		for _, d := range ds {
			f.Entries = append(f.Entries, fallback.Entry{Driver: d})
		}
		return f
	}
	claude, local, codex, chat := &claudecli.Driver{}, &localapi.Driver{}, &codexcli.Driver{}, &xaiapi.Driver{}
	for name, c := range map[string]struct {
		d    provider.Driver
		want bool
	}{
		"claude": {claude, true}, "local": {local, true}, "codex": {codex, false}, "chat-only": {chat, true},
		"claude, local, chat": {entries(claude, local, chat), true}, "codex as a backup": {entries(claude, codex), false},
	} {
		if got := provider.LimitsTools(c.d); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}

//go:build unix

package moon

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func TestScriptsRunBeforeTheModel(t *testing.T) {
	moonDir := t.TempDir()
	// The script prints a long log; the secret marker is in the middle, which the cap trims away.
	body := "#!/bin/sh\necho 'SCRIPT SOURCE MUST NOT LEAK' >/dev/null\nfor i in $(seq 1 300); do echo \"warning $i\"; done\necho 'MIDDLE' >&2\nexit 2\n"
	if err := os.WriteFile(filepath.Join(moonDir, "lint-ui.sh"), []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	s := spec(60000)
	s.Scripts = []moonspec.Script{{Name: "lint-ui", Run: "lint-ui.sh", When: "lint errors", TimeoutS: 10, MaxOutputBytes: 300}}
	st := store.New(t.TempDir())
	gate := &scripts.Gate{
		Moon: s.Name, Scripts: s.Scripts, Approvals: st,
		Runner:  scripts.Runner{Root: t.TempDir(), MoonDir: moonDir},
		Approve: func(context.Context, scripts.Request) (bool, error) { return true, nil },
	}
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
	m, err := New(Config{Spec: s, Driver: d, Store: st, Scripts: gate})
	if err != nil {
		t.Fatal(err)
	}

	if err := m.Send(context.Background(), "fix the lint errors"); err != nil {
		t.Fatal(err)
	}
	ev := until(t, m, EventTurnDone)
	waitState(t, m, Idle)
	var note bool
	for _, e := range ev {
		note = note || (e.Kind == EventScript && strings.Contains(e.Text, "exit 2"))
	}
	if !note {
		t.Errorf("no script event: %+v", ev)
	}
	msgs := d.reqs[0].Messages
	got := msgs[len(msgs)-1].Text
	for _, want := range []string{"lint-ui: script_failed, exit 2", "warning 1\n", "warning 300", "[truncated ", "MIDDLE", "fix the lint errors"} {
		if !strings.Contains(got, want) {
			t.Errorf("prompt lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "SCRIPT SOURCE") || strings.Contains(got, "warning 150\n") || len(got) > 800 {
		t.Errorf("prompt has more than the trimmed output (%d bytes):\n%s", len(got), got)
	}
	// The history keeps only the user's words; the next turn doesn't resend old output.
	turns, _ := m.Turns()
	if turns[0].Text != "fix the lint errors" {
		t.Errorf("history %+v", turns)
	}

	// A turn that doesn't match runs no script.
	if err := m.Send(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	until(t, m, EventTurnDone)
	waitState(t, m, Idle)
	if last := d.reqs[1].Messages[len(d.reqs[1].Messages)-1].Text; last != "hello" {
		t.Errorf("unmatched turn prompt %q", last)
	}
}

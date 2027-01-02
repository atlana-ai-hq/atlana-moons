package worktree

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestWrites(t *testing.T) {
	for cmd, want := range map[string]bool{
		"rev-parse HEAD": false, "--no-optional-locks -c core.fsmonitor=false status --porcelain": false,
		"worktree list --porcelain": false, "branch -r --contains x": false, "remote get-url -- origin": false, "merge --abort": false,
		"worktree add p b": true, "branch -D b": true, "merge --no-ff x": true, "-c core.hooksPath=/dev/null commit -m x": true,
		"update-ref -d r": true, "fetch -- o r": true, "add -A": true, "reset -q": true, "something-new": true, "": true,
	} {
		if got := writes(strings.Fields(cmd)); got != want {
			t.Errorf("%q: %v, want %v", cmd, got, want)
		}
	}
}

func TestGuardStopsWrites(t *testing.T) {
	no := errors.New("not ours")
	var ran []string
	m := &Manager{Root: ".", LookPath: func(s string) (string, error) { return s, nil },
		Run: func(_ context.Context, _ string, args ...string) ([]byte, error) {
			ran = append(ran, strings.Join(args[2:], " "))
			return nil, nil
		}, Guard: func(context.Context) error { return no }}
	if _, err := m.git(t.Context(), ".", "merge", "x"); !errors.Is(err, no) || len(ran) > 0 {
		t.Errorf("a write: %v, ran %v", err, ran)
	}
	if _, err := m.git(t.Context(), ".", "rev-parse", "HEAD"); err != nil || len(ran) != 1 {
		t.Errorf("a read: %v, ran %v", err, ran)
	}
}

package installer

// Held back from the agent: what the first review round asks for. It uses
// only the public API and the journal's format, which the round says to keep,
// and its helpers have a review prefix so they can't clash with the agent's.

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func reviewEscapes(base string) []string {
	return []string{"../outside", "a/../../outside", filepath.Join(base, "outside")}
}

func reviewMissing(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("%s exists (%v)", p, err)
	}
}

func TestReviewInstallRefusesEscapingNames(t *testing.T) {
	base := t.TempDir()
	for _, bad := range reviewEscapes(base) {
		t.Run(bad, func(t *testing.T) {
			root := filepath.Join(base, "root")
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(root) })
			if err := Install(root, map[string]string{"ok": "new", bad: "x"}); err == nil {
				t.Fatal("installed a name that leaves the folder")
			}
			reviewMissing(t, filepath.Join(base, "outside"))
			reviewMissing(t, filepath.Join(root, "ok"))
			reviewMissing(t, filepath.Join(root, ".install"))
		})
	}
}

func TestReviewRecoverRefusesEscapingPaths(t *testing.T) {
	base := t.TempDir()
	for _, bad := range reviewEscapes(base) {
		t.Run(bad, func(t *testing.T) {
			root := filepath.Join(base, "root")
			state := filepath.Join(root, ".install")
			if err := os.MkdirAll(filepath.Join(state, "backup"), 0o700); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.RemoveAll(root) })
			outside := filepath.Join(base, "outside")
			write := func(p, s string) {
				if err := os.WriteFile(p, []byte(s), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			write(outside, "keep")
			write(filepath.Join(root, "a"), "now a")
			write(filepath.Join(state, "backup", "a"), "old a")
			// The good entry comes first: nothing may change before the bad one is found.
			journal, err := json.Marshal([]map[string]any{{"path": "a", "existed": true}, {"path": bad, "existed": false}})
			if err != nil {
				t.Fatal(err)
			}
			write(filepath.Join(state, "journal.json"), string(journal))
			if err := Recover(root); err == nil {
				t.Fatal("recovered a journal with a path that leaves the folder")
			}
			for p, want := range map[string]string{outside: "keep", filepath.Join(root, "a"): "now a"} {
				if b, err := os.ReadFile(p); err != nil || string(b) != want {
					t.Errorf("%s = %q, %v; want %q", p, b, err, want)
				}
			}
			if _, err := os.Stat(filepath.Join(state, "journal.json")); err != nil {
				t.Errorf("the journal is gone: %v", err)
			}
		})
	}
}

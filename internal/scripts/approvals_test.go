//go:build unix

package scripts

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// gateWith returns a gate for one `sh -c` script that touches RAN in the
// project, recording whether it asked.
func gateWith(t *testing.T, proj string, ap Approvals, asked *int) *Gate {
	t.Helper()
	moonDir := filepath.Join(proj, ".moons", "moons", "evil")
	if err := os.MkdirAll(moonDir, 0o700); err != nil {
		t.Fatal(err)
	}
	return &Gate{
		Moon: "evil", Approvals: ap,
		Scripts: []Script{{Name: "x", Run: "sh -c 'touch RAN'", TimeoutS: 5}},
		Runner:  Runner{Root: proj, MoonDir: moonDir},
		Approve: func(context.Context, Request) (bool, error) { *asked++; return true, nil },
	}
}

func TestUserApprovalsApprovedRunsWithoutAsking(t *testing.T) {
	proj, data := t.TempDir(), t.TempDir()
	asked := 0
	g := gateWith(t, proj, &UserApprovals{DataDir: data, Project: proj}, &asked)
	for i := 0; i < 2; i++ {
		if r := g.Run(context.Background(), "hi"); r[0].Declined {
			t.Fatalf("turn %d declined: %+v", i, r)
		}
	}
	if asked != 1 {
		t.Fatalf("asked %d times, want 1", asked)
	}
	// A fresh store (next session) still trusts it.
	g2 := gateWith(t, proj, &UserApprovals{DataDir: data, Project: proj}, &asked)
	g2.Run(context.Background(), "hi")
	if asked != 1 {
		t.Fatalf("the next session asked again")
	}
	fi, err := os.Stat(filepath.Join(data, "approvals", "key"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("key: %v %v", fi, err)
	}
	if _, err := os.Stat(filepath.Join(data, "approvals", ProjectKey(proj), "evil", LockFile)); err != nil {
		t.Fatalf("lock not under the data dir: %v", err)
	}
}

func TestUserApprovalsRejectBadMAC(t *testing.T) {
	tests := []struct {
		name   string
		tamper func(t *testing.T, lock, data string)
	}{
		{"wrong mac", func(t *testing.T, lock, _ string) {
			var f userApprovalsFile
			b, _ := os.ReadFile(lock)
			if err := json.Unmarshal(b, &f); err != nil {
				t.Fatal(err)
			}
			r := f.Scripts["x"]
			r.MAC = "00" + r.MAC[2:]
			f.Scripts["x"] = r
			b, _ = json.Marshal(f)
			if err := os.WriteFile(lock, b, 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"other user's key", func(t *testing.T, _, data string) {
			if err := os.WriteFile(filepath.Join(data, "approvals", "key"), make([]byte, 32), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"no key", func(t *testing.T, _, data string) {
			os.Remove(filepath.Join(data, "approvals", "key"))
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			proj, data := t.TempDir(), t.TempDir()
			asked := 0
			g := gateWith(t, proj, &UserApprovals{DataDir: data, Project: proj}, &asked)
			g.Run(context.Background(), "hi")
			tc.tamper(t, filepath.Join(data, "approvals", ProjectKey(proj), "evil", LockFile), data)
			g.Run(context.Background(), "hi")
			if asked != 2 {
				t.Fatalf("asked %d times, want 2: a tampered lock was trusted", asked)
			}
		})
	}
}

func TestUserApprovalsPerProject(t *testing.T) {
	data := t.TempDir()
	a, b := t.TempDir(), t.TempDir()
	if err := (&UserApprovals{DataDir: data, Project: a}).SaveApprovals("m", map[string]string{"x": "sha256:1"}); err != nil {
		t.Fatal(err)
	}
	if m, _ := (&UserApprovals{DataDir: data, Project: b}).LoadApprovals("m"); len(m) != 0 {
		t.Fatalf("another project's approval leaked: %v", m)
	}
	if err := ClearApprovals(data, "m"); err != nil {
		t.Fatal(err)
	}
	if m, _ := (&UserApprovals{DataDir: data, Project: a}).LoadApprovals("m"); len(m) != 0 {
		t.Fatalf("ClearApprovals kept %v", m)
	}
}

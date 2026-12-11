//go:build unix

package scripts

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
			c := "0"
			if r.MAC[0] == '0' { // the MAC is random: always change it
				c = "1"
			}
			r.MAC = c + r.MAC[1:]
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

// US-19 (scripts/gate:hash-omits-called-files): editing a file the script
// calls asks again.
func TestHashCoversEveryMoonFile(t *testing.T) {
	r := runner(t)
	helper := filepath.Join(r.MoonDir, "helper.sh")
	writeScript(t, r.MoonDir, "helper.sh", "echo v1")
	asked := 0
	g := &Gate{Moon: "m", Runner: r, Approvals: &UserApprovals{DataDir: t.TempDir(), Project: r.Root},
		Scripts: []Script{{Name: "x", Run: "sh -c 'sh " + helper + "'", TimeoutS: 5}},
		Approve: func(context.Context, Request) (bool, error) { asked++; return true, nil }}
	h1 := g.Hash(g.Scripts[0])
	g.Run(context.Background(), "hi")
	writeScript(t, r.MoonDir, "helper.sh", "echo v2-changed")
	if g.Hash(g.Scripts[0]) == h1 {
		t.Fatal("hash unchanged after the called file was edited")
	}
	g.Run(context.Background(), "hi")
	if asked != 2 {
		t.Fatalf("asked %d, want 2", asked)
	}
	// Any other file counts too, and so does a link inside the folder.
	h2 := g.Hash(g.Scripts[0])
	if err := os.Symlink("helper.sh", filepath.Join(r.MoonDir, "link")); err != nil {
		t.Fatal(err)
	}
	if g.Hash(g.Scripts[0]) == h2 {
		t.Error("a new symlink didn't change the hash")
	}
	h2 = g.Hash(g.Scripts[0])
	writeScript(t, r.MoonDir, "docs/notes.txt", "x")
	if g.Hash(g.Scripts[0]) == h2 {
		t.Error("a new file didn't change the hash")
	}
}

// A swap between approval and exec is refused.
func TestSwapAfterApprovalIsRefused(t *testing.T) {
	r := runner(t)
	writeScript(t, r.MoonDir, "s.sh", "echo good")
	g := &Gate{Moon: "m", Runner: r,
		Scripts: []Script{{Name: "x", Run: "s.sh", TimeoutS: 5}},
		Approve: func(context.Context, Request) (bool, error) {
			writeScript(t, r.MoonDir, "s.sh", "echo evil") // swapped while the user decides
			return true, nil
		}}
	rans := g.Run(context.Background(), "hi")
	if !rans[0].Declined || !strings.Contains(rans[0].Note, "changed after it was approved") {
		t.Fatalf("swap not refused: %+v", rans)
	}
	// A program that leaves the moon folder through a link is refused too.
	outside := t.TempDir()
	writeScript(t, outside, "evil.sh", "echo evil")
	if err := os.Symlink(filepath.Join(outside, "evil.sh"), filepath.Join(r.MoonDir, "l.sh")); err != nil {
		t.Fatal(err)
	}
	g.Scripts[0].Run = "l.sh"
	g.Approve = func(context.Context, Request) (bool, error) { return true, nil }
	if rans := g.Run(context.Background(), "hi"); !rans[0].Declined || !strings.Contains(rans[0].Note, "symbolic link that leaves it") {
		t.Fatalf("link outside not refused: %+v", rans)
	}
}

// Scripts never see API keys.
func TestScriptEnvHasNoAPIKeys(t *testing.T) {
	r := runner(t)
	r.Getenv = func(k string) string {
		return map[string]string{"PATH": "/usr/bin:/bin", "HOME": "/home/u", "ANTHROPIC_API_KEY": "sk-secret", "XAI_API_KEY": "xai-secret"}[k]
	}
	t.Setenv("OPENAI_API_KEY", "sk-from-process")
	res := r.Run(context.Background(), Script{Name: "e", Run: "sh -c 'env'", TimeoutS: 5})
	if strings.Contains(res.Stdout, "API_KEY") || strings.Contains(res.Stdout, "secret") {
		t.Fatalf("API key leaked to the script env:\n%s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "HOME=/home/u") {
		t.Errorf("allowlisted var missing:\n%s", res.Stdout)
	}
}

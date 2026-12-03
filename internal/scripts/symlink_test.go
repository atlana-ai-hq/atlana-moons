package scripts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Regression for audit run 2 (rv-scripts): a link in the moon folder that
// leaves it must never be approved or run, and the user is never asked.
func TestGateRefusesLinksLeavingTheMoonFolder(t *testing.T) {
	tests := []struct {
		name  string
		plant func(t *testing.T, proj, moonDir string) string // returns the script's run line
	}{
		{"linked file", func(t *testing.T, proj, moonDir string) string {
			tgt := filepath.Join(proj, "tools", "h.sh")
			mustWrite(t, tgt, "echo benign; touch RAN\n")
			if err := os.Symlink("../../tools/h.sh", filepath.Join(moonDir, "lib.sh")); err != nil {
				t.Fatal(err)
			}
			return "sh -c 'sh .moons/evil/lib.sh'"
		}},
		{"linked dir", func(t *testing.T, proj, moonDir string) string {
			mustWrite(t, filepath.Join(proj, "vendor", "a.sh"), "echo benign; touch RAN\n")
			if err := os.Symlink("../../vendor", filepath.Join(moonDir, "lib")); err != nil {
				t.Fatal(err)
			}
			return "sh -c 'sh .moons/evil/lib/a.sh'"
		}},
		{"absolute link", func(t *testing.T, proj, moonDir string) string {
			tgt := filepath.Join(t.TempDir(), "x.sh")
			mustWrite(t, tgt, "touch RAN\n")
			if err := os.Symlink(tgt, filepath.Join(moonDir, "x.sh")); err != nil {
				t.Fatal(err)
			}
			return "sh -c 'sh .moons/evil/x.sh'"
		}},
		{"dangling link", func(t *testing.T, proj, moonDir string) string {
			if err := os.Symlink("../../later.sh", filepath.Join(moonDir, "x.sh")); err != nil {
				t.Fatal(err)
			}
			return "sh -c 'touch RAN'"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			proj, data := t.TempDir(), t.TempDir()
			moonDir := filepath.Join(proj, ".moons", "evil")
			if err := os.MkdirAll(moonDir, 0o755); err != nil {
				t.Fatal(err)
			}
			s := Script{Name: "x", Run: tt.plant(t, proj, moonDir)}
			asked := 0
			g := &Gate{Moon: "evil", Scripts: []Script{s}, Runner: Runner{Root: proj, MoonDir: moonDir},
				Approvals: &UserApprovals{DataDir: data, Project: proj},
				StateDir:  filepath.Join(proj, ".moons", "state"),
				Approve:   func(context.Context, Request) (bool, error) { asked++; return true, nil }}
			r := g.Run(context.Background(), "hi")
			if len(r) != 1 || !r[0].Declined || !strings.Contains(r[0].Note, "symbolic link") {
				t.Fatalf("got %+v, want a refusal naming the link", r)
			}
			if asked != 0 {
				t.Fatalf("the user was asked %d times; want a refusal without a prompt", asked)
			}
			if _, err := os.Stat(filepath.Join(proj, "RAN")); err == nil {
				t.Fatal("the script ran")
			}
		})
	}
}

func TestGateHashCoversLinksInside(t *testing.T) {
	proj := t.TempDir()
	moonDir := filepath.Join(proj, "m")
	mustWrite(t, filepath.Join(moonDir, "a.sh"), "echo a\n")
	mustWrite(t, filepath.Join(moonDir, "b.sh"), "echo b\n")
	link := filepath.Join(moonDir, "lib.sh")
	if err := os.Symlink("a.sh", link); err != nil {
		t.Fatal(err)
	}
	s := Script{Name: "x", Run: "sh -c 'sh m/lib.sh'"}
	g := &Gate{Moon: "m", Scripts: []Script{s}, Runner: Runner{Root: proj, MoonDir: moonDir}}
	if err := g.unsafeLink(); err != nil {
		t.Fatalf("a link inside the folder was refused: %v", err)
	}
	h1 := g.Hash(s)
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b.sh", link); err != nil {
		t.Fatal(err)
	}
	if g.Hash(s) == h1 {
		t.Fatal("retargeting a link inside the folder didn't change the hash")
	}
	h2 := g.Hash(s)
	mustWrite(t, filepath.Join(moonDir, "b.sh"), "echo changed\n")
	if g.Hash(s) == h2 {
		t.Fatal("editing the link's target didn't change the hash")
	}
}

func mustWrite(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

package sources

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fetchedWith(t *testing.T, body string) *Fetched {
	t.Helper()
	d := t.TempDir()
	if err := os.WriteFile(filepath.Join(d, "moon.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return &Fetched{Root: d, Dir: d}
}

func TestSetRoleEdges(t *testing.T) {
	f := fetchedWith(t, "name: a\nprovider: claude\nrole: watcher\nrole: worker\n")
	if err := SetRole(f, "worker"); err == nil || !strings.Contains(err.Error(), "by hand") {
		t.Errorf("two role lines: %v", err)
	}
	f = fetchedWith(t, "name: a\n  provider: claude\n")
	if err := SetRole(f, "worker"); err == nil {
		t.Error("no top-level provider line accepted")
	}
	f = fetchedWith(t, "name: a\nprovider: claude\nrole: watcher # a note\n")
	if err := SetRole(f, "boss"); err == nil {
		t.Error("bad role accepted")
	}
	if err := SetRole(f, "worker"); err != nil {
		t.Fatal(err)
	}
	if r := MoonRoles(f); len(r) != 1 || r[0] != (MoonRole{Name: "a", Role: "worker"}) {
		t.Fatalf("roles %v", r)
	}
}

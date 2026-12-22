package group

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

func TestAppendTurnRefusesPlantedSymlink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on windows")
	}
	dir := t.TempDir()
	outside := filepath.Join(t.TempDir(), "victim")
	if err := os.WriteFile(outside, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gdir := filepath.Join(dir, "groups", "g1")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(gdir, "transcript.jsonl")); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Dir: dir}
	err := m.appendTurn("g1", Turn{From: "a", Text: "pwned"})
	if !errors.Is(err, store.ErrUnsafeFile) {
		t.Fatalf("appendTurn through a symlink: err = %v, want ErrUnsafeFile", err)
	}
	if b, _ := os.ReadFile(outside); string(b) != "keep\n" {
		t.Fatalf("file outside the state folder changed: %q", b)
	}
}

func TestAppendTurnRefusesHardLink(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix link counts only")
	}
	dir := t.TempDir()
	outside := filepath.Join(dir, "victim")
	if err := os.WriteFile(outside, []byte("keep\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	gdir := filepath.Join(dir, "groups", "g1")
	if err := os.MkdirAll(gdir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(gdir, "transcript.jsonl")); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Dir: dir}
	if err := m.appendTurn("g1", Turn{From: "a", Text: "x"}); !errors.Is(err, store.ErrUnsafeFile) {
		t.Fatalf("err = %v, want ErrUnsafeFile", err)
	}
}

func TestAppendTurnWritesRegularFile(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{Dir: dir}
	if err := m.appendTurn("g1", Turn{From: "a", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	turns, err := readTurns(filepath.Join(dir, "groups", "g1", "transcript.jsonl"))
	if err != nil || len(turns) != 1 || turns[0].Text != "hi" {
		t.Fatalf("turns = %+v, err = %v", turns, err)
	}
}

// Audit run 2 (rv-store): a symlinked groups/ folder made Open write
// group.json outside the state folder.
func TestOpenRefusesSymlinkedGroupsFolder(t *testing.T) {
	base := t.TempDir()
	st := filepath.Join(base, "state")
	outside := filepath.Join(base, "outside")
	for _, d := range []string{st, outside} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(st, "groups")); err != nil {
		t.Fatal(err)
	}
	m := &Manager{Dir: st, Members: func(n string) (Member, bool) { return &fake{name: n}, true }}
	t.Cleanup(m.Stop)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := m.Open(ctx, Spec{Topic: "t", Members: []string{"a", "b"}}); err == nil {
		t.Fatal("Open wrote through a symlinked groups folder")
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 0 {
		t.Fatalf("wrote outside the state folder: %v", ents)
	}
}

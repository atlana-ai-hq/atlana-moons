package approve

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestQueue(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	now := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	q := New(dir, func() time.Time { return now })
	a := q.Ask(KindMerge, "t_1", "", "merge t_1")
	if again := q.Ask(KindMerge, "t_1", "", "merge t_1 again"); again.ID != a.ID {
		t.Error("asked twice for one task")
	}
	b := q.Ask(KindMerge, "t_2", "", "merge t_2")
	if p := q.Pending(); len(p) != 2 || p[0].ID != a.ID || p[1].ID != b.ID || !p[0].AskedAt.Equal(now) {
		t.Fatalf("pending %+v", p)
	}
	if got, ok := q.ForTask(KindMerge, "t_2"); !ok || got.ID != b.ID {
		t.Error("ForTask")
	}
	if _, ok := q.ForTask(KindPlan, "t_2"); ok {
		t.Error("ForTask ignores the kind")
	}
	now = now.Add(time.Minute)
	if _, err := q.Answer(a.ID, Yes, ByUser, "ok"); err != nil {
		t.Fatal(err)
	}
	var e *Error
	if _, err := q.Answer(a.ID, No, ByUser, ""); !errors.As(err, &e) || e.Code != CodeGone {
		t.Errorf("answered twice: %v", err)
	}
	q.Drop("t_2")
	if len(q.Pending()) != 0 {
		t.Error("drop")
	}
	if _, err := q.Answer(b.ID, Yes, ByAuto, ""); !errors.As(err, &e) || e.Code != CodeGone {
		t.Errorf("dropped one answered: %v", err)
	}
	log, err := Log(dir)
	if err != nil || len(log) != 1 {
		t.Fatalf("%+v %v", log, err)
	}
	if r := log[0]; r.V != 1 || r.ID != a.ID || r.Answer != Yes || r.By != ByUser || r.Note != "ok" || !r.AnsweredAt.Equal(now) || r.Summary != "merge t_1" {
		t.Errorf("record %+v", r)
	}
	for path, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, "approvals.jsonl"): 0o600} {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v %v", path, fi.Mode(), err)
		}
	}
}

func TestNoLog(t *testing.T) {
	q := New("", nil)
	a := q.Ask(KindMerge, "t_1", "", "x")
	if _, err := q.Answer(a.ID, Yes, ByUser, ""); err != nil {
		t.Fatal(err)
	}
	if log, err := Log(t.TempDir()); err != nil || log != nil {
		t.Errorf("%v %v", log, err)
	}
}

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
	a, asked := q.Ask(KindMerge, "t_1", "", "merge t_1")
	if again, twice := q.Ask(KindMerge, "t_1", "", "merge t_1 again"); again.ID != a.ID || !asked || twice {
		t.Error("asked twice for one task")
	}
	b, _ := q.Ask(KindMerge, "t_2", "", "merge t_2")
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
	a, _ := q.Ask(KindMerge, "t_1", "", "x")
	if _, err := q.Answer(a.ID, Yes, ByUser, ""); err != nil {
		t.Fatal(err)
	}
	if log, err := Log(t.TempDir()); err != nil || log != nil {
		t.Errorf("%v %v", log, err)
	}
}

// US-41: every kind can be answered automatically; the switch is off until
// the start flag turns it on, and an auto answer is logged by auto.
func TestAuto(t *testing.T) {
	dir := t.TempDir()
	q := New(dir, nil)
	if q.Auto() {
		t.Fatal("auto by default")
	}
	q.SetAuto(true)
	kinds := []Kind{KindMerge, KindTemplate, KindDelegate, KindPlan, KindPlanRest}
	for _, k := range kinds {
		a, _ := q.Ask(k, "t_1", "g_1", string(k))
		if _, err := q.Answer(a.ID, Yes, ByAuto, ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Record(KindFileChange, "t_1", "", "Edit: a.txt", Yes, ByAuto, ""); err != nil {
		t.Fatal(err)
	}
	if len(q.Pending()) != 0 {
		t.Error("a recorded answer waits")
	}
	log, err := Log(dir)
	if err != nil || len(log) != len(kinds)+1 {
		t.Fatalf("%d records, %v", len(log), err)
	}
	for i, r := range log {
		want := KindFileChange
		if i < len(kinds) {
			want = kinds[i]
		}
		if r.Kind != want || r.Answer != Yes || r.By != ByAuto || r.AnsweredAt.IsZero() {
			t.Errorf("record %d: %+v", i, r)
		}
	}
}

// Put keeps a request that has its own id (a workflow gate): asked again
// after a restart it is one request, and auto mode doesn't answer it.
func TestPut(t *testing.T) {
	q := New(t.TempDir(), nil)
	q.SetAuto(true)
	g := Approval{ID: "a_gate1", Kind: KindWorkflowGate, Run: "w_000000000001"}
	q.Put(g)
	q.Put(g)
	p := q.Pending()
	if len(p) != 1 || p[0].AskedAt.IsZero() || p[0].Run != g.Run {
		t.Fatalf("%+v", p)
	}
}

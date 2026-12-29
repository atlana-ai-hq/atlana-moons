package task

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

var t0 = time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)

func newTask(t *testing.T) Task {
	t.Helper()
	tk, err := New("moon-dev", "Add a settings page", User, t0)
	if err != nil {
		t.Fatal(err)
	}
	return tk
}

func TestNew(t *testing.T) {
	tk := newTask(t)
	if !ValidID(tk.ID) || tk.Branch != "moons/task-"+tk.ID || tk.Status != Working || tk.V != 1 || tk.Parent.Kind != "user" {
		t.Fatalf("%+v", tk)
	}
	if other := newTask(t); other.ID == tk.ID {
		t.Fatal("ids repeat")
	}
	for _, p := range []string{"", "  \n", strings.Repeat("x", MaxPrompt+1)} {
		if _, err := New("m", p, User, t0); !IsCode(err, CodeInvalidTask) {
			t.Errorf("prompt of %d bytes: %v", len(p), err)
		}
	}
}

// Every pair of statuses: only the state machine's transitions are allowed.
func TestTransitions(t *testing.T) {
	all := []Status{Working, Reported, Approved, Cancelled, Failed, Paused}
	allowed := map[[2]Status]bool{
		{Working, Reported}: true, {Working, Cancelled}: true, {Working, Failed}: true, {Working, Paused}: true,
		{Reported, Working}: true, {Reported, Approved}: true, {Reported, Cancelled}: true, {Reported, Paused}: true,
		{Paused, Cancelled}: true, // and back to where it was: TestPauseResume
	}
	for _, from := range all {
		for _, to := range all {
			if from == Paused && (to == Working || to == Reported) {
				continue
			}
			tk := newTask(t)
			tk.Status = from
			err := tk.To(to, t0.Add(time.Minute))
			if allowed[[2]Status{from, to}] {
				if err != nil || tk.Status != to || !tk.UpdatedAt.Equal(t0.Add(time.Minute)) {
					t.Errorf("%s → %s: %v %+v", from, to, err, tk)
				}
				continue
			}
			if !IsCode(err, CodeInvalidTransition) || tk.Status != from {
				t.Errorf("%s → %s must be refused: %v, status %s", from, to, err, tk.Status)
			}
		}
	}
	for _, s := range []Status{Approved, Cancelled, Failed} {
		if !(Task{Status: s}).Ended() {
			t.Errorf("%s should end the task", s)
		}
	}
	if (Task{Status: Paused}).Ended() {
		t.Error("a paused task isn't over")
	}
}

func TestPauseResume(t *testing.T) {
	for _, from := range []Status{Working, Reported} {
		other := Working
		if from == Working {
			other = Reported
		}
		tk := newTask(t)
		tk.Status = from
		if err := tk.To(Paused, t0); err != nil || tk.ResumeTo != from {
			t.Fatalf("%s → paused: %v %+v", from, err, tk)
		}
		if err := tk.To(other, t0); !IsCode(err, CodeInvalidTransition) {
			t.Errorf("paused from %s went to %s: %v", from, other, err)
		}
		if err := tk.To(from, t0); err != nil || tk.Status != from || tk.ResumeTo != "" {
			t.Errorf("resume to %s: %v %+v", from, err, tk)
		}
	}
}

func TestSetReport(t *testing.T) {
	tk := newTask(t)
	full := "The start.\n" + strings.Repeat("é", MaxReport) + "\nDECISION: take the lock?" // 2 bytes each
	tk.SetReport(full)
	if len(tk.Report) > MaxReport || !utf8.ValidString(tk.Report) || !strings.HasPrefix(tk.Report, "The start.") || !strings.HasSuffix(tk.Report, "DECISION: take the lock?") {
		t.Errorf("cut badly: %d bytes", len(tk.Report))
	}
	m := regexp.MustCompile(`\n\n\[moons left out (\d+) bytes here; [^\]]+\]\n\n`).FindStringSubmatch(tk.Report)
	if m == nil {
		t.Fatal("the cut isn't marked")
	}
	if n, _ := strconv.Atoi(m[1]); len(tk.Report)-len(m[0])+n != len(full) {
		t.Errorf("says %d bytes are missing from %d; kept %d", n, len(full), len(tk.Report)-len(m[0]))
	}
	cut := tk.Report
	if tk.SetReport(cut); tk.Report != cut { // a remote worker's report, cut there
		t.Error("cut twice")
	}
	exact := strings.Repeat("x", MaxReport)
	if tk.SetReport(exact); tk.Report != exact {
		t.Error("a report at the limit changed")
	}
	tk.SetReport("done")
	if tk.Report != "done" {
		t.Error(tk.Report)
	}
}

func TestStore(t *testing.T) {
	s := Store{Dir: filepath.Join(t.TempDir(), "state")}
	a, b := newTask(t), newTask(t)
	b.CreatedAt = t0.Add(time.Second)
	for _, tk := range []Task{b, a} {
		if err := s.Save(tk); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.Load(a.ID)
	if err != nil || got.ID != a.ID || got.Prompt != a.Prompt || got.Status != Working {
		t.Fatalf("%v %+v", err, got)
	}
	if l := s.List(); len(l) != 2 || l[0].ID != a.ID || l[1].ID != b.ID {
		t.Fatalf("list %+v", l)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{s.Path(a.ID), filepath.Join(s.Path(a.ID), "task.json")} {
			fi, err := os.Stat(p)
			want := os.FileMode(0o600)
			if fi != nil && fi.IsDir() {
				want = 0o700
			}
			if err != nil || fi.Mode().Perm() != want {
				t.Errorf("%s: %v %v, want %v", p, err, fi.Mode().Perm(), want)
			}
		}
	}
	if _, err := s.Load("t_000000000000"); !IsCode(err, CodeUnknownTask) {
		t.Errorf("missing task: %v", err)
	}
	if _, err := s.Load("../x"); !IsCode(err, CodeUnknownTask) {
		t.Errorf("bad id: %v", err)
	}
	if err := s.Save(Task{ID: "x"}); !IsCode(err, CodeInvalidTask) {
		t.Errorf("bad id saved: %v", err)
	}
	// A task.json copied into another task's folder isn't trusted.
	other := NewID()
	raw, _ := os.ReadFile(filepath.Join(s.Path(a.ID), "task.json"))
	_ = os.MkdirAll(s.Path(other), 0o700)
	_ = os.WriteFile(filepath.Join(s.Path(other), "task.json"), raw, 0o600)
	if _, err := s.Load(other); !IsCode(err, CodeInvalidTask) {
		t.Errorf("copied record: %v", err)
	}
	if len(s.List()) != 2 {
		t.Error("the copy is listed")
	}
}

// The task's moon writes log.jsonl and state.json right in its folder.
func TestMoonStoreIsFlat(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	tk := newTask(t)
	ms := s.Moon(tk.ID)
	if err := ms.Append("moon-dev", store.Record{Role: store.RoleUser, Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if err := ms.SaveState("moon-dev", store.State{SessionID: "s"}); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"log.jsonl", "state.json"} {
		if _, err := os.Stat(filepath.Join(s.Path(tk.ID), f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
}

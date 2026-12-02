package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

func TestAppendAndLog(t *testing.T) {
	s := New(t.TempDir())
	if recs, err := s.Log("moon-a"); err != nil || recs != nil {
		t.Fatalf("empty log: %v %v", recs, err)
	}
	_ = s.Append("moon-a", Record{SessionID: "s1", Role: RoleUser, Text: "hi"})
	_ = s.Append("moon-a", Record{SessionID: "s1", Role: RoleAssistant, Text: "hello\nworld", Usage: &Usage{In: 3, Out: 2}})
	recs, err := s.Log("moon-a")
	if err != nil || len(recs) != 2 || recs[1].Text != "hello\nworld" || recs[1].Usage.Out != 2 || recs[0].V != Version {
		t.Fatalf("got %+v %v", recs, err)
	}
	fi, _ := os.Stat(filepath.Join(s.Dir, "moons", "moon-a", "log.jsonl"))
	di, _ := os.Stat(filepath.Join(s.Dir, "moons", "moon-a"))
	if fi.Mode().Perm() != 0o600 || di.Mode().Perm() != 0o700 {
		t.Errorf("perms file %v dir %v", fi.Mode().Perm(), di.Mode().Perm())
	}
}

func TestConcurrentAppends(t *testing.T) {
	s := New(t.TempDir())
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_ = s.Append("m", Record{Role: RoleUser, Text: fmt.Sprintf("msg %d", i)})
		}(i)
	}
	wg.Wait()
	recs, err := s.Log("m")
	if err != nil || len(recs) != 50 {
		t.Fatalf("want 50 whole records, got %d (%v)", len(recs), err)
	}
}

func TestCorruptLastLineAndUnknownFields(t *testing.T) {
	s := New(t.TempDir())
	_ = s.Append("m", Record{Role: RoleUser, Text: "ok"})
	p := filepath.Join(s.Dir, "moons", "m", "log.jsonl")
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0o600)
	_, _ = f.WriteString(`{"v":1,"role":"assistant","text":"from the future","mood":"happy"}` + "\n" + `{"v":1,"role":"assis`)
	f.Close()
	recs, err := s.Log("m")
	if err != nil || len(recs) != 2 || recs[1].Text != "from the future" {
		t.Fatalf("got %+v %v", recs, err)
	}
}

func TestState(t *testing.T) {
	s := New(t.TempDir())
	if st, err := s.LoadState("m"); err != nil || st.SessionID != "" {
		t.Fatalf("zero state: %+v %v", st, err)
	}
	if err := s.SaveState("m", State{SessionID: "s1", RollingSummary: "sum", TokensIn: 5}); err != nil {
		t.Fatal(err)
	}
	st, err := s.LoadState("m")
	if err != nil || st.RollingSummary != "sum" || st.V != Version {
		t.Fatalf("got %+v %v", st, err)
	}
}

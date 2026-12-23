package group

import (
	"context"
	"sync"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// meter is a Budget with a limit.
type meter struct {
	mu    sync.Mutex
	limit int
	used  int
}

func (b *meter) CheckBudget() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit > 0 && b.used >= b.limit {
		return &provider.Error{Code: provider.CodeBudgetExceeded, Message: "over"}
	}
	return nil
}
func (b *meter) Charge(u provider.Usage) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.used += u.In + u.Out
}
func (b *meter) raise(n int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.limit = n
}
func (b *meter) get() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.used
}

func TestGroupTurnsChargeAndPauseAtAMembersBudget(t *testing.T) {
	ba, bb := &meter{}, &meter{limit: 1} // b runs out after its first turn
	by := map[string]Member{
		"a": DriverMember{Spec: moonspec.Moon{Name: "a"}, Driver: scripted{"x", "a talks"}, Budget: ba},
		"b": DriverMember{Spec: moonspec.Moon{Name: "b"}, Driver: scripted{"x", "b talks"}, Budget: bb},
	}
	m := &Manager{Dir: t.TempDir(), Members: func(n string) (Member, bool) { x, ok := by[n]; return x, ok }}
	t.Cleanup(m.Stop) // waitDone can return just before pause saves
	info, err := m.Open(context.Background(), Spec{Topic: "t", Members: []string{"a", "b"}, Limits: Limits{MaxTurns: 6}})
	if err != nil {
		t.Fatal(err)
	}
	got := waitDone(t, m, info.ID)
	if !got.AtLimit || got.BudgetMoon != "b" || got.Turns != 3 {
		t.Fatalf("want paused at b's budget after 3 turns: %+v", got)
	}
	if ba.get() == 0 || bb.get() == 0 {
		t.Fatalf("turns not charged: a=%d b=%d", ba.get(), bb.get())
	}
	if tr := m.Transcript(info.ID); len(tr) != 3 {
		t.Fatalf("a budget stop must not add a turn: %d turns", len(tr))
	}

	bb.raise(1000)
	if err := m.Resume(context.Background(), info.ID); err != nil {
		t.Fatal(err)
	}
	got = waitDone(t, m, info.ID)
	if got.BudgetMoon != "" || got.Turns != 6 || !got.AtLimit {
		t.Fatalf("want the turn limit after resuming: %+v", got)
	}
}

func TestSummaryIsChargedToTheFirstMember(t *testing.T) {
	b := &meter{}
	d := DriverMember{Spec: moonspec.Moon{Name: "a"}, Driver: scripted{"x", "Decision: none"}, Budget: b}
	sum := DriverSummarizer(func(Info) (DriverMember, bool) { return d, true }, "")
	if _, _, err := sum(context.Background(), Info{Topic: "t"}, []Turn{{Turn: 1, From: "a", Text: "hi"}}); err != nil {
		t.Fatal(err)
	}
	if b.get() == 0 {
		t.Fatal("summary not charged")
	}
}

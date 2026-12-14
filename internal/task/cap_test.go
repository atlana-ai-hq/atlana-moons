package task

import (
	"context"
	"sync"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// US-49: with MaxRunning 2, a third task is refused while two work, even
// when they start together; a task that reported frees its place.
func TestMaxRunning(t *testing.T) {
	f := setup(t, func(req provider.Request) string { return "done" })
	f.drv.gate = make(chan struct{})
	tpl := f.tpl(template())
	tpl.MaxRunning = 2
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 3)
	runs := make([]*Run, 3)
	for i := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runs[i], errs[i] = f.sup.Start(ctx, tpl, "job", User)
		}()
	}
	wg.Wait()
	refused := 0
	for _, err := range errs {
		if IsCode(err, CodeTooManyTasks) {
			refused++
		} else if err != nil {
			t.Fatal(err)
		}
	}
	if refused != 1 || f.sup.Working() != 2 {
		t.Fatalf("refused %d, working %d", refused, f.sup.Working())
	}
	// No cap on the template: starts anyway.
	free := f.tpl(template())
	uncapped, err := f.sup.Start(ctx, free, "uncapped", User)
	if err != nil {
		t.Fatal(err)
	}
	close(f.drv.gate)
	for _, r := range append(runs, uncapped) {
		if r != nil {
			wait(t, r, moon.EventTurnDone)
			waitIdle(t, r)
		}
	}
	var again []*Run
	for i := 0; i < 2; i++ {
		r, err := f.sup.Start(ctx, tpl, "again", User)
		if err != nil {
			t.Fatalf("after reports: %v", err)
		}
		again = append(again, r)
	}
	// Let every task finish its turn, so none writes while the folder goes.
	for _, r := range again {
		wait(t, r, moon.EventTurnDone)
		waitIdle(t, r)
	}
}

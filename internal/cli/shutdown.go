package cli

import (
	"log/slog"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// shutdownWait is how long quitting waits for work still being written.
// Past it the app quits anyway and logs what didn't finish.
const shutdownWait = 10 * time.Second

// shutdown stops a local session in an order where nothing new starts
// behind what is being stopped: workflows, orchestrator turns and groups
// first, then the moons' turns, then the task supervisor (its turns and
// background merges), then the loop that passes task updates on, the
// goals' alert hand-offs, PR watching and the ops tools' socket. Each step waits, until one shared
// deadline, for what it stopped. It runs once.
func shutdown(log *slog.Logger, moons []tui.Moon, tasks *appTasks, goals *appGoals, groups *group.Manager, opsSrv *opsServer) func() {
	var once sync.Once
	return func() {
		once.Do(func() {
			deadline := time.Now().Add(shutdownWait)
			step := func(what string, f func()) {
				if !within(deadline, f) {
					log.Warn("quitting before this finished", "what", what)
				}
			}
			step("workflows", tasks.flows.close)
			step("orchestrators", goals.close)
			step("groups", groups.Stop)
			step("moons", func() { settleMoons(moons) })
			if !tasks.sup.Close(deadline) {
				log.Warn("quitting before this finished", "what", "tasks")
			}
			step("task updates", tasks.stopPump)
			step("alerts", goals.wait)
			tasks.stopPR()
			step("ops tools", opsSrv.close)
		})
	}
}

// within runs f and says whether it returned before deadline. When it
// doesn't, f goes on in the background.
func within(deadline time.Time, f func()) bool {
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
		return true
	case <-time.After(time.Until(deadline)):
		return false
	}
}

// settleMoons cancels each moon's turn and waits until it is no longer
// running: a moon writes its log and state.json before it says so.
func settleMoons(moons []tui.Moon) {
	for _, m := range moons {
		m.Cancel()
		for s := m.State(); s == moon.Running || s == moon.WaitingApproval; s = m.State() {
			time.Sleep(5 * time.Millisecond)
		}
	}
}

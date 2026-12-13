package moon

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// askOnce asks permission for summary once and waits for the answer.
type askOnce struct {
	limiter
	summary string
	answers chan bool
}

func (p *askOnce) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	ch := make(chan provider.Event)
	go func() {
		defer close(ch)
		select {
		case ch <- provider.Event{Kind: provider.EventPermissionRequest, Perm: &provider.Permission{
			Tool: "Edit", Summary: p.summary, Reply: func(allow bool) { p.answers <- allow },
		}}:
		case <-ctx.Done():
			return
		}
		select {
		case <-p.answers:
		case <-ctx.Done():
			return
		}
		for _, e := range text("done") {
			select {
			case ch <- e:
			case <-ctx.Done():
				return
			}
		}
	}()
	return ch, nil
}

// US-41: --auto-approve answers ask prompts at once, but only while the moon
// works in a worktree and the watcher found nothing in the request.
func TestAutoAllow(t *testing.T) {
	cases := []struct {
		name, summary, tree string
		watched, auto       bool
	}{
		{"in its worktree", "a.txt", "tree", false, true},
		{"watched, nothing found", "a.txt", "tree", true, true},
		{"in the project folder", "a.txt", "", false, false},
		{"the watcher finds a key", "a.txt " + leak, "tree", true, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := &askOnce{limiter: *okDriver(true), summary: c.summary, answers: make(chan bool, 1)}
			var mu sync.Mutex
			var allowed []string
			dir := ""
			if c.tree != "" {
				dir = t.TempDir()
			}
			alerts := ""
			if c.watched {
				alerts = t.TempDir()
			}
			st := store.New(t.TempDir())
			m, err := New(Config{Spec: spec(100000), Driver: d, Store: st, Task: true, Alerts: alerts,
				Worktree: func(context.Context) (Worktree, error) { return Worktree{Dir: dir, Branch: "moons/task-t"}, nil },
				AutoAllow: func(s string) bool {
					mu.Lock()
					defer mu.Unlock()
					allowed = append(allowed, s)
					return true
				}})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Send(context.Background(), "edit"); err != nil {
				t.Fatal(err)
			}
			var got []Event
			timeout := time.After(5 * time.Second)
		loop:
			for {
				select {
				case e := <-m.Events():
					got = append(got, e)
					switch e.Kind {
					case EventPermission:
						e.Perm.Reply(false) // the user answers
						break loop
					case EventTurnDone, EventError:
						break loop
					}
				case <-timeout:
					if c.auto {
						t.Fatalf("no turn end: %+v", got)
					}
					break loop // paused: the turn was stopped
				}
			}
			waitState(t, m, Idle) // the turn has ended and written its log
			asked, note := false, false
			for _, e := range got {
				asked = asked || e.Kind == EventPermission
				note = note || e.Kind == EventWarning && strings.Contains(e.Text, "auto-approved: file_change Edit: a.txt")
			}
			mu.Lock()
			defer mu.Unlock()
			if c.auto != (len(allowed) == 1) || c.auto == asked || c.auto != note {
				t.Errorf("allowed %v, asked %v, note %v", allowed, asked, note)
			}
			if c.auto && allowed[0] != "Edit: a.txt" {
				t.Errorf("summary %q", allowed[0])
			}
			if _, paused := st.Paused(spec(1).Name); paused != (c.summary != "a.txt") {
				t.Errorf("paused %v", paused)
			}
		})
	}
}

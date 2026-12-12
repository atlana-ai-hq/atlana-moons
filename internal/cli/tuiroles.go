package cli

import (
	"context"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// streamTTL is how long the app trusts a moon's worktree lookup: it runs git.
const streamTTL = 10 * time.Second

// appRoles is tui.Roles for a local session (US-30): the same files `moons
// pause`, `moons resume` and `moons roles status` use.
type appRoles struct {
	a      *App
	stores map[string]*store.Store
	alerts string // "" when no moon is a watcher

	mu      sync.Mutex
	streams map[string]cachedStream
}

type cachedStream struct {
	id string
	at time.Time
}

func (r *appRoles) Info(moon string) tui.RoleInfo {
	var in tui.RoleInfo
	if st := r.stores[moon]; st != nil {
		if p, ok := st.Paused(moon); ok {
			in.Paused, in.PausedBy, in.Reason = true, p.By, p.Reason
		}
	}
	in.Stream = r.stream(moon)
	return in
}

func (r *appRoles) stream(moon string) string {
	r.mu.Lock()
	c, ok := r.streams[moon]
	r.mu.Unlock()
	if ok && time.Since(c.at) < streamTTL {
		return c.id
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	id := ""
	if t, ok, err := r.a.worktrees().Active(ctx, moon); ok && err == nil {
		id = t.StreamID
	}
	r.mu.Lock()
	if r.streams == nil {
		r.streams = map[string]cachedStream{}
	}
	r.streams[moon] = cachedStream{id: id, at: time.Now()}
	r.mu.Unlock()
	return id
}

func (r *appRoles) Pause(moon string) error {
	return r.stores[moon].Pause(moon, store.Pause{By: "user", TS: time.Now().UTC()})
}

func (r *appRoles) Resume(moon string) (bool, error) {
	return r.stores[moon].Resume(moon)
}

func (r *appRoles) Alerts(n int) ([]watch.Alert, error) {
	if r.alerts == "" {
		return nil, nil
	}
	return watch.Last(r.alerts, n)
}

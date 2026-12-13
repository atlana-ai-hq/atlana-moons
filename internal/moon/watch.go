package moon

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// pausePoll is how often a running turn looks for a pause made elsewhere, for
// example by `moons pause` in another terminal.
const pausePoll = 500 * time.Millisecond

// paused returns an error that tells why the moon is paused, or nil.
func (m *Moon) paused() error {
	p, ok := m.st.Paused(m.spec.Name)
	m.mu.Lock()
	if !ok && m.held != "" {
		p.Reason, ok = m.held, true
	}
	m.mu.Unlock()
	if !ok {
		return nil
	}
	if p.Reason == "" {
		return errors.New(i18n.Sprintf("%s is paused; run `moons resume %s` to let it go on", m.label, m.label))
	}
	return errors.New(i18n.Sprintf("%s is paused: %s; run `moons resume %s` to let it go on", m.spec.Name, termtext.Clean(p.Reason), m.label))
}

// Guard returns a context that ends when the moon is paused, for work that
// speaks for the moon: its own turns and its group turns.
func (m *Moon) Guard(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, cancel := context.WithCancel(ctx)
	m.mu.Lock()
	if m.guards == nil {
		m.guards = map[int]context.CancelFunc{}
	}
	m.guardID++
	id := m.guardID
	m.guards[id] = cancel
	m.mu.Unlock()
	go func() {
		t := time.NewTicker(pausePoll)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if m.paused() != nil {
					cancel()
				}
			}
		}
	}()
	return ctx, func() {
		cancel()
		m.mu.Lock()
		delete(m.guards, id)
		m.mu.Unlock()
	}
}

// WatchReply checks a reply the moon gave outside its own turns (a group turn)
// and returns it without the secrets that pause a moon.
func (m *Moon) WatchReply(text string) string {
	m.newWatch()
	return m.watch(watch.Reply, i18n.T("its reply"), text)
}

// newWatch starts a turn: the same finding is reported once per turn.
func (m *Moon) newWatch() {
	m.mu.Lock()
	m.seen, m.turnTokens = map[watch.Hit]bool{}, 0
	m.mu.Unlock()
}

// watch runs the watcher's rules (US-28) on text, found in where. A leaked
// secret pauses the moon before watch returns.
func (m *Moon) watch(src watch.Source, where, text string) string {
	if m.alerts == "" {
		return text
	}
	clean, hits := watch.Scan(src, text)
	for _, h := range hits {
		m.report(h, where)
	}
	return clean
}

// watchPermission checks a tool the moon wants to run, while the user can
// still refuse it.
// It reports whether the watcher found anything.
func (m *Moon) watchPermission(p *provider.Permission) bool {
	if m.alerts == "" {
		return false
	}
	_, hits := watch.Scan(watch.Call, p.Summary)
	m.watch(watch.Call, i18n.Sprintf("a call to %s", p.Tool), p.Summary)
	return len(hits) > 0
}

// watchTokens looks for heavy token use, n more tokens in this turn.
func (m *Moon) watchTokens(n int) {
	if m.alerts == "" {
		return
	}
	s := m.meter.Snapshot()
	m.mu.Lock()
	before := m.turnTokens
	m.turnTokens += n
	high := s.Limit == 0 && before < watch.TurnTokens && m.turnTokens >= watch.TurnTokens
	near := s.Limit > 0 && s.Limit != m.burned && float64(s.Session.Tokens()) >= watch.BudgetPart*float64(s.Limit)
	if near {
		m.burned = s.Limit // once per budget
	}
	m.mu.Unlock()
	if near {
		m.report(watch.Hit{Rule: watch.TokenBurn, Severity: watch.Medium, What: i18n.Sprintf("%d of the budget's %d tokens used", s.Session.Tokens(), s.Limit)}, "")
	}
	if high {
		m.report(watch.Hit{Rule: watch.TokenBurn, Severity: watch.Medium, What: i18n.Sprintf("more than %d tokens in one turn", watch.TurnTokens)}, "")
	}
}

// report saves and shows an alert, and pauses the moon when it is serious.
func (m *Moon) report(h watch.Hit, where string) {
	m.mu.Lock()
	if m.seen == nil {
		m.seen = map[watch.Hit]bool{}
	}
	dup := m.seen[h]
	m.seen[h] = true
	m.mu.Unlock()
	if dup {
		return
	}
	var text string
	switch {
	case h.Rule == watch.SecretLeak && h.Severity == watch.High:
		text = i18n.Sprintf("%s in %s", h.What, where)
	case h.Rule == watch.SecretLeak:
		text = i18n.Sprintf("possible %s in %s", h.What, where)
	case h.Rule == watch.DangerousCmd:
		text = i18n.Sprintf("dangerous command (%s) in %s", h.What, where)
	case h.Rule == watch.TestFail:
		text = i18n.Sprintf("failing tests in %s", where)
	default:
		text = h.What
	}
	var id [6]byte
	_, _ = rand.Read(id[:])
	a := watch.Alert{TS: m.now().UTC(), ID: "al_" + hex.EncodeToString(id[:]), Rule: h.Rule, Severity: h.Severity, Moon: m.spec.Name, Summary: text, Action: watch.Alerted}
	note := i18n.Sprintf("watcher: %s (%s)", text, h.Rule)
	if h.Severity == watch.High {
		a.Action = watch.Paused
		err := m.st.Pause(m.spec.Name, store.Pause{By: "watcher", Reason: text, AlertID: a.ID, TS: a.TS})
		m.mu.Lock()
		if err != nil {
			m.held = text // at least until the app restarts
		}
		for _, cancel := range m.guards {
			cancel()
		}
		m.mu.Unlock()
		if err != nil {
			m.emit(Event{Kind: EventWarning, Text: i18n.Sprintf("can't save the pause, so it ends when moons restarts: %v", err)})
		}
		note = i18n.Sprintf("watcher: %s. %s is paused. Replace that key: the provider may already have it. Then run `moons resume %s`", text, m.label, m.label)
	}
	if m.task {
		a.Task = m.label
	}
	if err := watch.Append(m.alerts, a); err != nil {
		m.emit(Event{Kind: EventWarning, Text: i18n.Sprintf("can't save the alert: %v", err)})
	}
	if m.onAlert != nil {
		m.onAlert(a)
	}
	m.record(store.RoleSystem, note, nil)
	m.emit(Event{Kind: EventWarning, Text: note})
}

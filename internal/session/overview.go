package session

import (
	"bytes"
	"context"
	"encoding/json"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// The mission overview over the wire (docs/adr/0010-mission-overview-protocol.md).

// OverviewEvery is how often a server reads the overview for its clients.
const OverviewEvery = 2 * time.Second

// OverviewMsg is a reading (TypeOverview). Overview is nil when nothing
// changed: the message then only says that the records were read again.
type OverviewMsg struct {
	Overview *mission.Overview `json:"overview,omitempty"`
}

// pumpOverview reads the overview while a client is attached.
func (s *Server) pumpOverview(ctx context.Context) {
	every := s.overviewEvery
	if every == 0 {
		every = OverviewEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-t.C:
			if s.Clients() > 0 {
				s.broadcast(TypeOverview, s.nextOverview())
			}
		case <-ctx.Done():
			return
		}
	}
}

// nextOverview reads the overview; the message has it only when a client may
// not have it yet.
func (s *Server) nextOverview() OverviewMsg {
	s.omu.Lock()
	defer s.omu.Unlock()
	o, changed := s.readOverviewLocked()
	if !changed && !s.resend {
		return OverviewMsg{}
	}
	s.resend = false
	return OverviewMsg{Overview: &o}
}

// welcomeOverview reads the overview for a new client. The next reading then
// goes out whole: the other clients don't have this one, and one read before
// it may still be on its way to the new client.
func (s *Server) welcomeOverview() *mission.Overview {
	if s.Sess.Overview == nil {
		return nil
	}
	s.omu.Lock()
	defer s.omu.Unlock()
	o, _ := s.readOverviewLocked()
	s.resend = true
	return &o
}

func (s *Server) readOverviewLocked() (o mission.Overview, changed bool) {
	o = s.Sess.Overview()
	same := o
	same.At = time.Time{} // the time of a reading isn't a change
	b, _ := json.Marshal(same)
	changed = !bytes.Equal(b, s.overview)
	s.overview = b
	return o, changed
}

// follow keeps the newest event of each moon and task, for clients that
// attach in the middle of a turn.
func (s *Server) follow(name string, e moon.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.last[name] = s.last[name].After(e)
}

func (s *Server) lastOf(name string) *moon.Last {
	s.mu.Lock()
	defer s.mu.Unlock()
	if l, ok := s.last[name]; ok {
		return &l
	}
	return nil
}

// moonInfo and taskInfo are m as a client gets it.
func (s *Server) moonInfo(m tui.Moon) MoonInfo {
	return MoonInfo{Spec: m.Spec(), State: m.State(), Usage: m.Usage(), Last: s.lastOf(m.Name())}
}

func (s *Server) taskInfo(t tui.Moon) TaskInfo {
	ti := taskInfo(t)
	ti.Last = s.lastOf(t.Name())
	return ti
}

// OverviewState returns what reads the overview; nil when nothing does.
func (l *Local) OverviewState() func() mission.Overview { return l.Overview }

// OverviewState returns the newest overview the server sent, its At on this
// machine's clock; nil when the server has none.
func (r *Remote) OverviewState() func() mission.Overview {
	if !r.hasOverview {
		return nil
	}
	return func() mission.Overview {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.overview
	}
}

func (r *Remote) onOverview(m OverviewMsg) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if m.Overview != nil {
		r.overview = *m.Overview
	}
	r.overview.At = time.Now()
}

// here moves a time of the server's clock to this machine's.
func (r *Remote) here(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.Add(r.clock)
}

func (r *Remote) lastHere(l *moon.Last) moon.Last {
	if l == nil {
		return moon.Last{}
	}
	out := *l
	out.At, out.Seen = r.here(out.At), r.here(out.Seen)
	return out
}

// ActivityState reads the server's activity.
func (r *Remote) ActivityState() tui.Activity { return remoteActivity{r} }

type remoteActivity struct{ r *Remote }

// Activity implements tui.Activity, with times on this machine's clock.
func (a remoteActivity) Activity(_ context.Context, q mission.ActivityRequest) (mission.ActivityPage, error) {
	var p mission.ActivityPage
	err := a.r.call(ReqActivity, q, &p)
	p.Since = a.r.here(p.Since)
	for i := range p.Rows {
		p.Rows[i].At, p.Rows[i].End = a.r.here(p.Rows[i].At), a.r.here(p.Rows[i].End)
	}
	return p, err
}

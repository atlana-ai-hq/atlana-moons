// Package session is everything the TUI works on (US-16): moons, channels,
// groups, approvals and usage. Local wires them in this process; Remote
// (stream 2) speaks the wire protocol to a `moons serve` over a socket or
// SSH. The TUI keeps its own small interfaces (tui.Moon, tui.Channels,
// tui.Groups); a Session hands them over through Options.
package session

import (
	"context"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/activity"
	"github.com/atlana-ai-hq/atlana-moons/internal/group"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// Session is one running set of moons.
type Session interface {
	Moons() []tui.Moon
	Channels() tui.Channels // nil when the project has no channels
	Groups() tui.Groups     // nil when groups aren't available
	Limits() group.Limits
	// Approvals carries script approval requests to the TUI.
	Approvals() *tui.ScriptApprovals
	Usage() tui.UsageReport
	// Attached names the host of a remote session; "" for a local one.
	Attached() string
	Close() error
}

// Options turns a session into the TUI's options.
func Options(ctx context.Context, s Session) []tui.Option {
	opts := []tui.Option{tui.WithContext(ctx), tui.WithScriptApprovals(s.Approvals()), tui.WithUsage(s.Usage())}
	if c := s.Channels(); c != nil {
		opts = append(opts, tui.WithChannels(c))
	}
	if g := s.Groups(); g != nil {
		opts = append(opts, tui.WithGroups(g, s.Limits()))
	}
	if h := s.Attached(); h != "" {
		opts = append(opts, tui.WithAttached(h))
	}
	if r, ok := s.(interface{ RoleState() tui.Roles }); ok && r.RoleState() != nil {
		opts = append(opts, tui.WithRoles(r.RoleState()))
	}
	if d, ok := s.(interface{ Delegator() tui.Delegator }); ok && d.Delegator() != nil {
		opts = append(opts, tui.WithDelegate(d.Delegator()))
	}
	if g, ok := s.(interface{ GoalState() tui.Goals }); ok && g.GoalState() != nil {
		opts = append(opts, tui.WithGoals(g.GoalState()))
	}
	if o, ok := s.(interface {
		OverviewState() func() mission.Overview
	}); ok && o.OverviewState() != nil {
		opts = append(opts, tui.WithOverview(o.OverviewState()))
	}
	if a, ok := s.(interface{ ActivityState() tui.Activity }); ok && a.ActivityState() != nil {
		opts = append(opts, tui.WithActivity(a.ActivityState()))
	}
	if a, ok := s.(interface{ AutoApproving() bool }); ok && a.AutoApproving() {
		opts = append(opts, tui.WithAutoApprove())
	}
	return opts
}

// Local is a session in this process: what `moons` and `moons serve` run.
type Local struct {
	MoonList     []tui.Moon
	Bus          tui.Channels
	GroupManager tui.Groups
	GroupLimits  group.Limits
	ScriptAsk    *tui.ScriptApprovals
	Report       tui.UsageReport
	Roles        tui.Roles     // nil: no role badges or /pause (US-30)
	Tasks        tui.Delegator // nil: no /delegate (US-38)
	Goals        tui.Goals     // nil: no /goal (US-42)
	AutoApprove  bool          // --auto-approve: the status bar says so (US-41)
	// Overview reads what the records say, for Mission Control; it reads
	// files, so it is called away from the UI loop. nil: no overview.
	Overview func() mission.Overview
	// Stop runs on Close (cancel turns, close logs); may be nil.
	Stop func()

	once sync.Once
	act  *activity.Store
}

// activity is what the moons do from the first time it is asked for: when the
// app or the server starts to listen.
func (l *Local) activity() *activity.Store {
	l.once.Do(func() { l.act = activity.New(time.Now) })
	return l.act
}

// ActivityState returns the store the app fills and reads.
func (l *Local) ActivityState() tui.Activity { return l.activity() }

// AutoApproving reports whether the run answers approvals at once.
func (l *Local) AutoApproving() bool { return l.AutoApprove }

// GoalState returns the orchestrator; nil turns /goal off.
func (l *Local) GoalState() tui.Goals {
	if l.Goals == nil {
		return nil
	}
	return l.Goals
}

// Delegator returns what starts tasks; nil turns /delegate off.
func (l *Local) Delegator() tui.Delegator { return l.Tasks }

// RoleState returns the role badges' source; nil turns them off.
func (l *Local) RoleState() tui.Roles { return l.Roles }

// Moons implements Session.
func (l *Local) Moons() []tui.Moon { return l.MoonList }

// Channels implements Session.
func (l *Local) Channels() tui.Channels { return l.Bus }

// Groups implements Session.
func (l *Local) Groups() tui.Groups { return l.GroupManager }

// Limits implements Session.
func (l *Local) Limits() group.Limits { return l.GroupLimits }

// Approvals implements Session.
func (l *Local) Approvals() *tui.ScriptApprovals { return l.ScriptAsk }

// Usage implements Session.
func (l *Local) Usage() tui.UsageReport { return l.Report }

// Attached implements Session.
func (l *Local) Attached() string { return "" }

// Close implements Session.
func (l *Local) Close() error {
	if l.Stop != nil {
		l.Stop()
	}
	return nil
}

package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// Roles is what the app knows about moon roles (US-30): who is paused, who
// works on which stream, and the watcher's alerts. nil turns it off, as in an
// attached session.
type Roles interface {
	// Info returns a moon's pause and worktree; it reads files and runs git,
	// so the app calls it away from the UI loop.
	Info(moon string) RoleInfo
	// Pause and Resume are `moons pause` and `moons resume`.
	Pause(moon string) error
	Resume(moon string) (was bool, err error)
	// Alerts returns the newest n alerts, oldest first.
	Alerts(n int) ([]watch.Alert, error)
}

// RoleInfo is a moon's live role state.
type RoleInfo struct {
	Stream   string // the stream its worktree is for; "" when it has none
	Paused   bool
	PausedBy string // "user" or "watcher"
	Reason   string // never the secret itself
}

// RolePoll is how often the app reads the moons' pauses and worktrees, so a
// pause made in another terminal shows up.
const RolePoll = 2 * time.Second

// reasonShown is how much of a pause reason fits in the status bar.
const reasonShown = 24

// alertsShown is how many alerts /alerts lists.
const alertsShown = 20

// WithRoles turns on role badges and /pause, /resume and /alerts.
func WithRoles(r Roles) Option { return func(m *Model) { m.roles = r } }

type rolesMsg map[string]RoleInfo

// pollRoles reads every moon's RoleInfo now, then again after RolePoll.
func (m *Model) pollRoles(wait time.Duration) tea.Cmd {
	if m.roles == nil {
		return nil
	}
	r := m.roles
	names := make([]string, len(m.moons))
	for i, mo := range m.moons {
		names[i] = mo.Name()
	}
	read := func() tea.Msg {
		out := rolesMsg{}
		for _, n := range names {
			out[n] = r.Info(n)
		}
		return out
	}
	if wait == 0 {
		return read
	}
	return tea.Tick(wait, func(time.Time) tea.Msg { return read() })
}

func (m *Model) onRoles(msg rolesMsg) tea.Cmd {
	m.roleInfo = msg
	m.shell.rolesAt = m.now()
	return m.pollRoles(RolePoll)
}

// roleLine is the faint line under a moon's name: provider, role, stream.
func (m *Model) roleLine(mo Moon) string {
	if t, ok := mo.(taskRun); ok {
		return trimLine(i18n.Sprintf("task · %s", taskStatus(t)))
	}
	s := mo.Spec()
	parts := []string{s.Provider}
	if s.RoleEnforced() {
		parts = append(parts, string(s.RoleName()))
	}
	if st := m.roleInfo[mo.Name()].Stream; st != "" {
		// The stream matters more here; the status bar names the provider.
		parts = append(parts[1:], termtext.Clean(st))
	}
	return trimLine(strings.Join(parts, " · "))
}

// trimLine cuts a sidebar line to fit.
func trimLine(line string) string {
	if room := sidebarWidth - 4; len([]rune(line)) > room {
		line = string([]rune(line)[:room-1]) + "…"
	}
	return line
}

// moonMark is the sidebar mark: paused wins over idle.
func (m *Model) moonMark(mo Moon) string {
	st := mo.State()
	if t, ok := mo.(taskRun); ok && st != moon.Running && st != moon.WaitingApproval {
		switch t.TaskStatus() {
		case "reported":
			return styleRunning.Render("✓")
		case "paused":
			return styleWarn.Render("⏸")
		case "failed":
			return styleError.Render("✗")
		case "cancelled", "approved":
			return styleFaint.Render("·")
		}
	}
	if m.roleInfo[mo.Name()].Paused && st != moon.Running {
		return styleWarn.Render("⏸")
	}
	return stateLabel(st)
}

// pauseStatus is the status bar's word for a paused moon, "" when it isn't.
func (m *Model) pauseStatus(name string) string {
	in := m.roleInfo[name]
	if !in.Paused {
		return ""
	}
	s := i18n.T("paused (you)")
	if in.PausedBy == "watcher" {
		s = i18n.T("paused (watcher)")
	}
	if r := []rune(termtext.Clean(in.Reason)); len(r) > reasonShown {
		s += ": " + string(r[:reasonShown-1]) + "…"
	} else if len(r) > 0 {
		s += ": " + string(r)
	}
	return s
}

func init() {
	registerCommand("pause", "/pause [moon]", func(m *Model, args []string) error {
		name, err := m.roleTarget(args)
		if err != nil {
			return err
		}
		if err := m.roles.Pause(name); err != nil {
			return i18n.Errorf("can't pause %s: %v", name, err)
		}
		in := m.roleInfo[name]
		in.Paused, in.PausedBy, in.Reason = true, "user", ""
		m.setRoleInfo(name, in)
		m.note(m.currentName(), roleNote, i18n.Sprintf("%s is paused; /resume lets it go on", name))
		return nil
	})
	registerCommand("resume", "/resume [moon]", func(m *Model, args []string) error {
		if _, ok := m.currentGroup(); ok && m.grp != nil {
			return resumeGroup(m, args)
		}
		if ok, err := m.resumeGoal(args); ok || err != nil { // US-43
			return err
		}
		if ok, err := m.resumeTask(args); ok || err != nil { // US-39
			return err
		}
		name, err := m.roleTarget(args)
		if err != nil {
			return err
		}
		in := m.roleInfo[name]
		if in.Paused && in.PausedBy == "watcher" && m.resumeAsked != name {
			m.resumeAsked = name
			m.note(m.currentName(), roleNote, i18n.Sprintf("the watcher paused %s. Replace the key first: the provider may already have it. Then run /resume %s again", name, name))
			return nil
		}
		m.resumeAsked = ""
		was, err := m.roles.Resume(name)
		if err != nil {
			return i18n.Errorf("can't resume %s: %v", name, err)
		}
		m.setRoleInfo(name, RoleInfo{Stream: in.Stream})
		if !was {
			m.note(m.currentName(), roleNote, i18n.Sprintf("%s isn't paused", name))
			return nil
		}
		m.note(m.currentName(), roleNote, i18n.Sprintf("%s can go on; send it a message", name))
		return nil
	})
	registerCommand("alerts", "/alerts [moon]", func(m *Model, args []string) error {
		if m.roles == nil {
			return i18n.New("roles aren't available in this session")
		}
		if len(args) > 1 {
			return usageErr(commands["alerts"])
		}
		filter := ""
		if len(args) == 1 {
			filter = strings.TrimPrefix(args[0], "@")
		}
		n := alertsShown
		if filter != "" {
			n = 1000 // filtered below
		}
		all, err := m.roles.Alerts(n)
		if err != nil {
			return err
		}
		var list []watch.Alert
		for _, a := range all {
			if filter == "" || a.Moon == filter {
				list = append(list, a)
			}
		}
		if len(list) > alertsShown {
			list = list[len(list)-alertsShown:]
		}
		m.note(m.currentName(), roleNote, alertsText(list))
		return nil
	})
}

// roleTarget is the moon a /pause or /resume is for: the argument, or the
// selected moon.
func (m *Model) roleTarget(args []string) (string, error) {
	if m.roles == nil {
		return "", i18n.New("roles aren't available in this session")
	}
	switch len(args) {
	case 0:
		if mo := m.current(); mo != nil {
			return mo.Name(), nil
		}
		return "", i18n.New("select a moon first")
	case 1:
		name := strings.TrimPrefix(args[0], "@")
		if m.byName(name) == nil {
			return "", i18n.Errorf("no moon named %s", name)
		}
		return name, nil
	}
	return "", i18n.New("usage: /pause [moon] or /resume [moon]")
}

func (m *Model) setRoleInfo(name string, in RoleInfo) {
	if m.roleInfo == nil {
		m.roleInfo = map[string]RoleInfo{}
	}
	m.roleInfo[name] = in
}

// alertsText lists alerts, one per line. The summary never holds the text
// the watcher found.
func alertsText(list []watch.Alert) string {
	if len(list) == 0 {
		return i18n.T("no alerts")
	}
	var b strings.Builder
	b.WriteString(i18n.Sprintf("last %d alert(s):", len(list)))
	for _, a := range list {
		fmt.Fprintf(&b, "\n%s  %s  %s  %s (%s)", a.TS.Local().Format("01-02 15:04"), termtext.Clean(a.Moon),
			termtext.Clean(a.Rule), termtext.Clean(a.Summary), i18n.T(string(a.Action)))
	}
	return b.String()
}

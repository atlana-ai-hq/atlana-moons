package cli

import (
	"fmt"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// pause is `moons pause <moon>` and `moons resume <moon>` (US-28). They work
// on the moon's state folder, so a running app follows them too.
func (a *App) pause(args []string, resume bool) int {
	if len(args) != 1 || args[0] == "" || args[0][0] == '-' {
		if resume {
			a.errorf(i18n.T("usage: moons resume <moon>"))
		} else {
			a.errorf(i18n.T("usage: moons pause <moon>"))
		}
		return ExitInvalid
	}
	if task.ValidID(args[0]) {
		return a.pauseTask(args[0], resume)
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	for _, l := range res.Moons {
		if l.Moon.Name != args[0] {
			continue
		}
		st := store.New(a.stateDir(l))
		if !resume {
			if err := st.Pause(l.Moon.Name, store.Pause{By: "user", TS: time.Now().UTC()}); err != nil {
				a.errorf(i18n.Sprintf("can't pause %s: %v", l.Moon.Name, err))
				return ExitError
			}
			fmt.Fprintln(a.Stdout, i18n.Sprintf("%s is paused; run `moons resume %s` to let it go on", l.Moon.Name, l.Moon.Name))
			return ExitOK
		}
		was, err := st.Resume(l.Moon.Name)
		if err != nil {
			a.errorf(i18n.Sprintf("can't resume %s: %v", l.Moon.Name, err))
			return ExitError
		}
		if was {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("%s can go on; send it a message", l.Moon.Name))
		} else {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("%s isn't paused", l.Moon.Name))
		}
		return ExitOK
	}
	a.errorf(i18n.Sprintf("no moon named %s", args[0]))
	return ExitError
}

// pauseTask pauses or resumes a delegated task (US-38). Only its pause.json
// changes: the running app sees it on the task's next turn.
func (a *App) pauseTask(id string, resume bool) int {
	tasks := a.tasksDir()
	t, err := tasks.Load(id)
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	st := tasks.Moon(id)
	if !resume {
		if t.Ended() {
			a.errorf(i18n.Sprintf("task %s is %s", id, t.Status))
			return ExitError
		}
		if err := st.Pause(t.Moon, store.Pause{By: "user", TS: time.Now().UTC()}); err != nil {
			a.errorf(i18n.Sprintf("can't pause %s: %v", id, err))
			return ExitError
		}
		fmt.Fprintln(a.Stdout, i18n.Sprintf("%s is paused; run `moons resume %s` to let it go on", id, id))
		return ExitOK
	}
	was, err := st.Resume(t.Moon)
	if err != nil {
		a.errorf(i18n.Sprintf("can't resume %s: %v", id, err))
		return ExitError
	}
	if was {
		fmt.Fprintln(a.Stdout, i18n.Sprintf("%s can go on; send it a message", id))
	} else {
		fmt.Fprintln(a.Stdout, i18n.Sprintf("%s isn't paused", id))
	}
	return ExitOK
}

// alertsDir is the state folder the watcher's alerts go to: the first valid
// watcher's. on is false when no moon is a watcher, so nothing is watched.
func (a *App) alertsDir(moons []moonspec.Loaded) (dir string, on bool) {
	for _, l := range moons {
		if isWatcher(l) {
			return a.stateDir(l), true
		}
	}
	return "", false
}

// watcherDir is where the alerts go now: the state folder of the
// project's watcher as the files are now, or "" (US-45).
func (a *App) watcherDir() string {
	res, err := moonspec.Load(a.roots(""))
	if err != nil {
		return ""
	}
	dir, _ := a.alertsDir(res.Moons)
	return dir
}

func isWatcher(l moonspec.Loaded) bool {
	return l.Valid && l.Moon.RoleEnforced() && l.Moon.EffectiveRole() == moonspec.RoleWatcher
}

// pausedMoon is a paused moon in `moons roles status`.
type pausedMoon struct {
	Moon string `json:"moon"`
	store.Pause
}

// watched returns the paused moons and the newest alerts.
func (a *App) watched(moons []moonspec.Loaded) (paused []pausedMoon, alerts []watch.Alert, err error) {
	paused = []pausedMoon{}
	for _, l := range moons {
		if p, ok := store.New(a.stateDir(l)).Paused(l.Moon.Name); ok {
			p.Reason = termtext.Clean(p.Reason)
			paused = append(paused, pausedMoon{l.Moon.Name, p})
		}
	}
	alerts = []watch.Alert{}
	dir, on := a.alertsDir(moons)
	if !on {
		return paused, alerts, nil
	}
	last, err := watch.Last(dir, 20)
	for _, al := range last { // the project folder isn't trusted
		al.Rule, al.Moon, al.Summary, al.Action = termtext.Clean(al.Rule), termtext.Clean(al.Moon), termtext.Clean(al.Summary), termtext.Clean(al.Action)
		alerts = append(alerts, al)
	}
	return paused, alerts, err
}

func (a *App) printWatched(paused []pausedMoon, alerts []watch.Alert) {
	for _, p := range paused {
		if p.Reason == "" {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("%s is paused; run `moons resume %s` to let it go on", p.Moon, p.Moon))
		} else {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("%s is paused: %s; run `moons resume %s` to let it go on", p.Moon, p.Reason, p.Moon))
		}
	}
	if len(alerts) > 0 {
		fmt.Fprintln(a.Stdout, i18n.T("Last alerts:"))
	}
	for _, al := range alerts[max(0, len(alerts)-5):] {
		fmt.Fprintf(a.Stdout, "  %s  %s  %s: %s\n", al.TS.Local().Format("2006-01-02 15:04"), al.Moon, al.Rule, al.Summary)
	}
}

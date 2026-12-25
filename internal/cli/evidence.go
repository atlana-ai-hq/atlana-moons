package cli

import (
	"context"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// What the Evidence view lists.
const (
	evidenceRuns   = 50
	evidenceAlerts = 100
	evidenceText   = 1000 // runes of an alert's summary and action
)

// Evidence implements tui.EvidenceReader. It writes nothing.
func (t *appTasks) Evidence(ctx context.Context, q mission.EvidenceRequest) (mission.EvidencePage, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	deps := t.a.opDeps(t.log, nil)
	var p mission.EvidencePage
	if q.Run != "" {
		out, err := deps.ReadRun(ctx, q.Run, q.Log, q.Offset)
		if err != nil {
			return p, &task.Error{Code: err.Code, Message: err.Message}
		}
		p.Text = &mission.RunText{Text: out.Text, Offset: q.Offset, Next: out.NextOffset, Bytes: out.Bytes, Complete: out.Complete}
		return p, nil
	}
	if q.Log || q.Offset != 0 {
		return p, i18n.New("a page of a saved run names the run")
	}

	runs, total, err := deps.SavedRuns(ctx, evidenceRuns)
	if err != nil {
		p.RunsErr = err.Error()
	}
	p.TotalRuns = total
	for _, r := range runs {
		s := mission.SavedRun{ID: r.ID, At: r.At, Operation: r.Operation, Status: string(r.Status), Task: r.Task, Log: r.Log}
		if r.Snapshot != nil {
			s.Commit, s.Dirty = r.Snapshot.Head, r.Snapshot.Dirty
		}
		if r.Err != nil {
			s.Unreadable = r.Err.Message
		}
		p.Runs = append(p.Runs, s)
	}

	dir := t.a.watcherDir()
	if p.Watcher = dir != ""; !p.Watcher {
		return p, nil
	}
	alerts, err := watch.Last(dir, evidenceAlerts+1)
	if err != nil {
		p.AlertsErr = err.Error()
	}
	if p.MoreAlerts = len(alerts) > evidenceAlerts; p.MoreAlerts {
		alerts = alerts[1:]
	}
	for i := len(alerts) - 1; i >= 0; i-- {
		a := alerts[i]
		p.Alerts = append(p.Alerts, mission.Alert{ID: a.ID, At: a.TS, Rule: a.Rule, Severity: string(a.Severity), Moon: a.Moon, Task: a.Task,
			Summary: clipRunes(a.Summary, evidenceText), Action: clipRunes(a.Action, evidenceText)})
	}
	return p, nil
}

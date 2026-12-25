package task

import (
	"slices"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

const (
	reportPage = 32 << 10
	// cutSlack is more than cutMiddle's line and the characters it doesn't
	// split take, in any language.
	cutSlack = 512
)

// Report is a page of a task's last report, whole when its log still has it.
// It changes nothing.
func (s *Supervisor) Report(q mission.ReportRequest) (mission.ReportPage, error) {
	var t Task
	if r, ok := s.Get(q.Task); ok {
		t = r.Task()
	} else {
		var err error
		if t, err = s.cfg.Store.Load(q.Task); err != nil {
			return mission.ReportPage{}, err
		}
	}
	p := mission.ReportPage{Task: t.ID, Moon: t.Moon, Host: t.Host, Status: string(t.Status)}
	if t.Report == "" {
		return p, nil
	}
	text, at, whole := s.wholeReport(t)
	p.At, p.Partial = at, !whole
	text = termtext.Clean(strings.ToValidUTF8(text, "\uFFFD")) // first: a code could split a key
	clean, _ := watch.Scan(watch.Reply, text)
	p.Redacted = clean != text
	p.Version, p.Bytes = gitinspect.Digest([]byte(clean)), len(clean)
	if q.Version == p.Version {
		p.Offset = max(q.Offset, 0)
	}
	p.Text, p.Next = gitinspect.Page(clean, p.Offset, reportPage)
	return p, nil
}

// wholeReport is the reply t.Report was made from. When the log doesn't have
// it, it is t.Report, which is whole only if it is too short to have been cut.
func (s *Supervisor) wholeReport(t Task) (text string, at time.Time, whole bool) {
	log, _ := s.cfg.Store.Moon(t.ID).Log(t.Moon) // unreadable is the same as gone
	for _, r := range slices.Backward(log) {
		if r.Role == store.RoleAssistant && reportOf(t.Report, r.Text) {
			return r.Text, r.TS, true
		}
	}
	return t.Report, time.Time{}, len(t.Report) < MaxReport-cutSlack
}

// reportOf reports whether SetReport made report from reply. A turn that
// ended since then has another reply in the log.
func reportOf(report, reply string) bool {
	if len(reply) <= MaxReport {
		return report == reply
	}
	a := 0
	for a < len(report) && report[a] == reply[a] {
		a++
	}
	b := 0
	for b < len(report)-a && report[len(report)-1-b] == reply[len(reply)-1-b] {
		b++
	}
	return a+b >= MaxReport-cutSlack
}

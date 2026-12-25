package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// readAll reads a report page by page.
func readAll(t *testing.T, s *Supervisor, id string) (string, mission.ReportPage) {
	t.Helper()
	var text string
	q := mission.ReportRequest{Task: id}
	for {
		p, err := s.Report(q)
		if err != nil {
			t.Fatal(err)
		}
		if p.Offset != len(text) || len(p.Text) > reportPage {
			t.Fatalf("page at %d of %d bytes after %d", p.Offset, len(p.Text), len(text))
		}
		text += p.Text
		if p.Next == 0 {
			return text, p
		}
		q.Offset, q.Version = p.Next, p.Version
	}
}

func TestFullReport(t *testing.T) {
	key := "gh" + "p_" + "a8Kd02mPq7Zx41LtVb93NcRw65YsHe1UfJg0"
	long := "It starts here.\n" + strings.Repeat("ação e reação\n", 5000)
	reply := long + "the key is gh\x1b[1mp_" + key[4:] + "\nIt ends here."
	f := setup(t, func(provider.Request) string { return reply })
	r, err := f.sup.Start(context.Background(), f.tpl(template()), "go", User)
	if err != nil {
		t.Fatal(err)
	}
	drain(r)
	nextUpdate(t, f.sup, r.Name(), func(u Update) bool { return u.Report != nil })
	r.settleFor(settleWait)
	id := r.Name()

	text, p := readAll(t, f.sup, id)
	if !strings.HasPrefix(text, long) || !strings.HasSuffix(text, "It ends here.") || p.Bytes != len(text) || p.Partial || p.At.IsZero() || p.Moon != r.TaskOf() || p.Status != string(Reported) {
		t.Fatalf("%d bytes, page %d %v %v %q", len(text), p.Bytes, p.Partial, p.At, p.Status)
	}
	if strings.Contains(text, key[4:]) || !p.Redacted {
		t.Error("the key shows")
	}
	if len(r.Task().Report) > MaxReport {
		t.Error("the record grew")
	}

	// A later reply that isn't the report doesn't take its place.
	ms := f.sup.cfg.Store.Moon(id)
	if err := ms.Append(r.TaskOf(), store.Record{Role: store.RoleAssistant, Text: "another"}); err != nil {
		t.Fatal(err)
	}
	if again, _ := readAll(t, f.sup, id); again != text {
		t.Error("another reply was taken for the report")
	}
	// The reader has an older report: it starts over with the new one.
	if p, err := f.sup.Report(mission.ReportRequest{Task: id, Offset: 40_000, Version: "sha256:old"}); err != nil || p.Offset != 0 || !strings.HasPrefix(p.Text, "It starts") {
		t.Errorf("at %d, %v", p.Offset, err)
	}
	for _, off := range []int{-5, len(text), 1 << 40} {
		if _, err := f.sup.Report(mission.ReportRequest{Task: id, Offset: off, Version: p.Version}); err != nil {
			t.Error(err)
		}
	}

	if err := os.Remove(filepath.Join(f.sup.cfg.Store.Path(id), "log.jsonl")); err != nil {
		t.Fatal(err)
	}
	text, p = readAll(t, f.sup, id)
	if !p.Partial || !p.At.IsZero() || !strings.HasPrefix(text, "It starts here.") || !strings.HasSuffix(text, "It ends here.") {
		t.Errorf("without its log: %v %d bytes", p.Partial, len(text))
	}
	for _, id := range []string{"t_000000000000", "../x", ""} {
		if _, err := f.sup.Report(mission.ReportRequest{Task: id}); err == nil {
			t.Errorf("%q has a report", id)
		}
	}
}

func TestReportOf(t *testing.T) {
	t.Cleanup(func() { i18n.Set(i18n.English) })
	long := strings.Repeat("é one line\n", 2000)
	for _, lang := range []i18n.Lang{i18n.English, i18n.Portuguese} {
		i18n.Set(lang)
		for _, reply := range []string{"", "short", strings.Repeat("x", MaxReport), strings.Repeat("x", MaxReport+1), long, long + long} {
			var tk Task
			tk.SetReport(reply)
			if !reportOf(tk.Report, reply) {
				t.Errorf("%s: not its own report, %d bytes", lang, len(reply))
			}
			if len(reply) > MaxReport && len(tk.Report) < MaxReport-cutSlack {
				t.Errorf("%s: a cut report of %d bytes counts as whole", lang, len(tk.Report))
			}
			for _, other := range []string{"other", "z" + long, long[:len(long)/2] + strings.Repeat("z", 5000)} {
				if reportOf(tk.Report, other) {
					t.Errorf("%s: another reply of %d bytes taken for one of %d", lang, len(other), len(reply))
				}
			}
		}
	}
	// Before v0.12 only the end was dropped.
	if !reportOf(long[:MaxReport], long) {
		t.Error("an old report isn't recognized")
	}
}

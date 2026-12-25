package cli

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/watch"
)

// Mission-control US-4 through the app: the saved runs and the alerts, with
// nothing written while they are read.
func TestEvidenceThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	root, ctx := ta.env.Cwd, context.Background()
	a, d, closeApp := ta.open()
	defer closeApp()
	r := d.(tui.EvidenceReader)
	read := func(q mission.EvidenceRequest) mission.EvidencePage {
		t.Helper()
		p, err := r.Evidence(ctx, q)
		if err != nil {
			t.Fatalf("%+v: %v", q, err)
		}
		return p
	}
	if p := read(mission.EvidenceRequest{}); len(p.Runs)+len(p.Alerts)+p.TotalRuns != 0 || p.Watcher || p.RunsErr != "" {
		t.Fatalf("a new project: %+v", p)
	}

	deps := a.opDeps(nil, nil)
	list, err := ops.Builtin(deps)
	if err != nil {
		t.Fatal(err)
	}
	disp := &ops.Dispatcher{ProjectID: "p", Runs: deps.Runs}
	if err := disp.Register(list...); err != nil {
		t.Fatal(err)
	}
	for i := range evidenceRuns + 2 {
		if err := os.WriteFile(filepath.Join(root, "a.txt"), []byte(strings.Repeat("x\n", i+2)), 0o644); err != nil {
			t.Fatal(err)
		}
		res := disp.Run(ctx, ops.Request{Operation: "git.summary", Input: []byte("{}"), Allow: []ops.Capability{ops.Read}})
		if res.Status != ops.Success || res.NotSaved != "" {
			t.Fatalf("%+v", res)
		}
	}
	p := read(mission.EvidenceRequest{})
	if len(p.Runs) != evidenceRuns || p.TotalRuns != evidenceRuns+2 {
		t.Fatalf("%d of %d", len(p.Runs), p.TotalRuns)
	}
	if s := p.Runs[0]; s.Operation != "git.summary" || s.Status != "success" || !s.Dirty || len(s.Commit) != 40 || s.Log || s.Unreadable != "" || time.Since(s.At) > time.Minute {
		t.Errorf("%+v", s)
	}
	id, bad := p.Runs[1].ID, p.Runs[0].ID
	if x := read(mission.EvidenceRequest{Run: id}).Text; x == nil || !x.Complete || x.Next != 0 || x.Bytes != len(x.Text) || !strings.Contains(x.Text, `"operation": "git.summary"`) {
		t.Errorf("%+v", x)
	}

	// Someone edits a record: it is listed, and nothing it says is believed.
	file := filepath.Join(root, ".moons", "state", "runs", bad+".json")
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.ReplaceAll(string(b), "success", "failed!")), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := read(mission.EvidenceRequest{}).Runs[0]; s.ID != bad || s.Unreadable == "" || s.Operation+s.Status+s.Commit != "" {
		t.Errorf("%+v", s)
	}

	// A watcher, and more alerts than are listed.
	put(t, filepath.Join(root, ".moons"), map[string]string{"moons/sentry/moon.yaml": moonFile("sentry", "sonnet") + "role: watcher\n"})
	dir := a.watcherDir()
	if dir == "" {
		t.Fatal("no watcher")
	}
	for i := range evidenceAlerts + 5 {
		if err := watch.Append(dir, watch.Alert{TS: time.Now(), ID: "a_" + strings.Repeat("i", i+1), Rule: "secret_leak", Severity: watch.High, Moon: "dev", Summary: "a key", Action: "paused"}); err != nil {
			t.Fatal(err)
		}
	}
	before := everyFile(t, root)
	p = read(mission.EvidenceRequest{})
	if !p.Watcher || len(p.Alerts) != evidenceAlerts || !p.MoreAlerts || len(p.Alerts[0].ID) != 2+evidenceAlerts+5 || p.Alerts[0].Rule != "secret_leak" || p.Alerts[0].Action != "paused" {
		t.Errorf("%v %d %v %+v", p.Watcher, len(p.Alerts), p.MoreAlerts, p.Alerts[0])
	}
	read(mission.EvidenceRequest{Run: id})
	for name, q := range map[string]mission.EvidenceRequest{
		"an edited run":    {Run: bad},
		"no such run":      {Run: "op_000000000000"},
		"a path":           {Run: "../../../a.txt"},
		"no raw output":    {Run: id, Log: true},
		"past the end":     {Run: id, Offset: 1 << 20},
		"a negative page":  {Run: id, Offset: -1},
		"a page of no run": {Offset: 5},
	} {
		if p, err := r.Evidence(ctx, q); err == nil {
			t.Errorf("%s: %+v", name, p)
		}
	}
	if !reflect.DeepEqual(before, everyFile(t, root)) {
		t.Error("reading changed something")
	}
}

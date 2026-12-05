package moon

import (
	"context"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/fallback"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// A turn answered by a backup model counts every attempt, records the
// model that answered and the ones tried, and shows the switch as a warning.
func TestTurnWithFallbackRecordsModels(t *testing.T) {
	first := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) {
		return []provider.Event{
			{Kind: provider.EventUsage, Usage: &provider.Usage{In: 3, Out: 0}},
			{Kind: provider.EventError, Err: &provider.Error{Code: provider.CodeQuotaExceeded, Message: "no credit"}},
		}, false
	}}
	second := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("from backup"), false }}
	st := store.New(t.TempDir())
	m, err := New(Config{Spec: spec(60000), Store: st, Driver: &fallback.Driver{Entries: []fallback.Entry{
		{Label: "opencode free", Driver: first},
		{Label: "local qwen", Model: "qwen", Driver: second},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	ev := until(t, m, EventTurnDone)
	var warned bool
	for _, e := range ev {
		warned = warned || (e.Kind == EventWarning && e.Text == "opencode free: no credit → trying local qwen")
	}
	if done := ev[len(ev)-1]; done.Usage == nil || !done.Usage.Backup || done.Usage.Model != "local qwen" {
		t.Errorf("turn usage %+v: the TUI needs Backup and Model", done.Usage)
	}
	if !warned || ev[len(ev)-1].Text != "from backup" {
		t.Fatalf("events %+v", ev)
	}
	waitState(t, m, Idle)
	if u := m.Usage(); u.In != 13 || u.Out != 5 {
		t.Errorf("usage %+v: every attempt counts", u)
	}
	recs, err := st.Log("moon-a")
	if err != nil {
		t.Fatal(err)
	}
	u := recs[len(recs)-1].Usage
	if u == nil || u.Model != "local qwen" || u.In != 13 || len(u.Tried) != 1 || u.Tried[0].Model != "opencode free" || u.Tried[0].In != 3 {
		t.Fatalf("recorded usage %+v", u)
	}
	if second.reqs[0].Model != "qwen" {
		t.Errorf("backup model %q", second.reqs[0].Model)
	}
}

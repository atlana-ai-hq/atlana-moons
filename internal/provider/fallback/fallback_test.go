package fallback

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// fake replays events; err fails Stream itself. It records the models asked.
type fake struct {
	id     string
	events []provider.Event
	err    error
	block  bool // waits for cancel after the events
	mu     sync.Mutex
	models []string
}

func (f *fake) ID() string       { return f.id }
func (f *fake) Provider() string { return f.id }
func (f *fake) Check(context.Context) (provider.Status, error) {
	return provider.Status{State: provider.StateConnected}, nil
}
func (f *fake) Stream(ctx context.Context, r provider.Request) (<-chan provider.Event, error) {
	f.mu.Lock()
	f.models = append(f.models, r.Model)
	f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	ch := make(chan provider.Event, len(f.events))
	go func() {
		defer close(ch)
		for _, e := range f.events {
			ch <- e
		}
		if f.block {
			<-ctx.Done()
		}
	}()
	return ch, nil
}

func text(s string) provider.Event { return provider.Event{Kind: provider.EventTextDelta, Text: s} }
func usage(in int) provider.Event {
	return provider.Event{Kind: provider.EventUsage, Usage: &provider.Usage{In: in, Out: 1}}
}
func fail(c provider.Code, msg string) provider.Event {
	return provider.Event{Kind: provider.EventError, Err: &provider.Error{Code: c, Message: msg}}
}

func collect(t *testing.T, ch <-chan provider.Event) []provider.Event {
	t.Helper()
	var evs []provider.Event
	timeout := time.After(5 * time.Second)
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				return evs
			}
			evs = append(evs, e)
		case <-timeout:
			t.Fatal("stream never ended")
		}
	}
}

func kinds(evs []provider.Event) (txt string, warns, errs []string, models []string) {
	for _, e := range evs {
		switch e.Kind {
		case provider.EventTextDelta:
			txt += e.Text
		case provider.EventWarning:
			warns = append(warns, e.Text)
		case provider.EventError:
			errs = append(errs, e.Err.Error())
		case provider.EventUsage:
			models = append(models, e.Usage.Model)
		}
	}
	return
}

func drv(entries ...*fake) *Driver {
	d := &Driver{}
	for i, f := range entries {
		e := Entry{Label: f.id, Driver: f}
		if i > 0 {
			e.Model = f.id + "-model"
		}
		d.Entries = append(d.Entries, e)
	}
	return d
}

func TestFirstFailsSecondAnswers(t *testing.T) {
	a := &fake{id: "opencode", events: []provider.Event{usage(5), fail(provider.CodeQuotaExceeded, "Free usage limit reached\nmore")}}
	b := &fake{id: "local", events: []provider.Event{text("hi"), usage(7)}}
	ch, _ := drv(a, b).Stream(context.Background(), provider.Request{Model: "main"})
	txt, warns, errs, models := kinds(collect(t, ch))
	if txt != "hi" || len(errs) != 0 {
		t.Fatalf("text %q errs %v", txt, errs)
	}
	if len(warns) != 1 || warns[0] != "opencode: Free usage limit reached → trying local" {
		t.Fatalf("warns %v", warns)
	}
	if strings.Join(models, ",") != "opencode,local" {
		t.Errorf("usage models %v (every attempt must count)", models)
	}
	if a.models[0] != "main" || b.models[0] != "local-model" {
		t.Errorf("models asked: %v %v", a.models, b.models)
	}
}

func TestStreamErrorSwitches(t *testing.T) {
	a := &fake{id: "grok", err: &provider.Error{Code: provider.CodeNotLoggedIn, Message: "run grok login"}}
	b := &fake{id: "claude", events: []provider.Event{text("ok")}}
	ch, _ := drv(a, b).Stream(context.Background(), provider.Request{})
	if txt, warns, _, _ := kinds(collect(t, ch)); txt != "ok" || len(warns) != 1 {
		t.Fatalf("%q %v", txt, warns)
	}
}

func TestAllFailListsModels(t *testing.T) {
	a := &fake{id: "a", events: []provider.Event{fail(provider.CodeRateLimited, "slow down")}}
	b := &fake{id: "b", events: []provider.Event{fail(provider.CodeUnavailable, "down")}}
	c := &fake{id: "c", events: []provider.Event{fail(provider.CodeQuotaExceeded, "no credit")}}
	ch, _ := drv(a, b, c).Stream(context.Background(), provider.Request{})
	_, warns, errs, _ := kinds(collect(t, ch))
	if len(warns) != 2 || len(errs) != 1 {
		t.Fatalf("warns %v errs %v", warns, errs)
	}
	want := "quota_exceeded: no credit Models tried: a (rate_limited), b (provider_unavailable), c (quota_exceeded)."
	if errs[0] != want {
		t.Fatalf("got  %q\nwant %q", errs[0], want)
	}
}

func TestNoSwitchOnceStarted(t *testing.T) {
	for name, first := range map[string]provider.Event{
		"text": text("partial"),
		"tool": {Kind: provider.EventToolCall, Tool: &provider.ToolInfo{Name: "x"}},
	} {
		a := &fake{id: "a", events: []provider.Event{first, fail(provider.CodeUnavailable, "dropped")}}
		b := &fake{id: "b", events: []provider.Event{text("other")}}
		ch, _ := drv(a, b).Stream(context.Background(), provider.Request{})
		txt, warns, errs, _ := kinds(collect(t, ch))
		if len(b.models) != 0 || len(warns) != 0 || len(errs) != 1 || strings.Contains(txt, "other") {
			t.Errorf("%s: switched: txt %q warns %v errs %v", name, txt, warns, errs)
		}
		if strings.Contains(errs[0], "Models tried") {
			t.Errorf("%s: one model only: %q", name, errs[0])
		}
	}
}

func TestNoSwitchOnOtherErrors(t *testing.T) {
	for _, c := range []provider.Code{provider.CodeBudgetExceeded, provider.CodeSpecInvalid, provider.CodeInvalidAPIKey, provider.CodeNotInstalled} {
		a := &fake{id: "a", events: []provider.Event{fail(c, "x")}}
		b := &fake{id: "b", events: []provider.Event{text("other")}}
		ch, _ := drv(a, b).Stream(context.Background(), provider.Request{})
		_, _, errs, _ := kinds(collect(t, ch))
		if len(b.models) != 0 || len(errs) != 1 {
			t.Errorf("%s: switched or no error: %v", c, errs)
		}
	}
}

func TestStreamParseIsAWarningNotASwitch(t *testing.T) {
	a := &fake{id: "a", events: []provider.Event{fail(provider.CodeStreamParse, "odd line"), text("fine")}}
	b := &fake{id: "b"}
	ch, _ := drv(a, b).Stream(context.Background(), provider.Request{})
	evs := collect(t, ch)
	if txt, _, errs, _ := kinds(evs); txt != "fine" || len(errs) != 1 || len(b.models) != 0 {
		t.Fatalf("%q %v", txt, errs)
	}
}

func TestCancelDuringFallback(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	a := &fake{id: "a", events: []provider.Event{fail(provider.CodeRateLimited, "x")}}
	b := &fake{id: "b", block: true}
	c := &fake{id: "c", events: []provider.Event{text("never")}}
	ch, _ := drv(a, b, c).Stream(ctx, provider.Request{})
	time.AfterFunc(100*time.Millisecond, cancel)
	_, _, errs, _ := kinds(collect(t, ch))
	if len(errs) != 0 || len(c.models) != 0 {
		t.Fatalf("errs %v, c asked %v", errs, c.models)
	}
}

func TestBudgetStopsBeforeTheNextModel(t *testing.T) {
	a := &fake{id: "a", events: []provider.Event{usage(50), fail(provider.CodeRateLimited, "x")}}
	b := &fake{id: "b", events: []provider.Event{text("never")}}
	req := provider.Request{Budget: func() error {
		return &provider.Error{Code: provider.CodeBudgetExceeded, Message: "the session used 50 of its 40 tokens"}
	}}
	ch, _ := drv(a, b).Stream(context.Background(), req)
	_, _, errs, models := kinds(collect(t, ch))
	if len(b.models) != 0 || len(errs) != 1 || !strings.HasPrefix(errs[0], "budget_exceeded") || len(models) != 1 {
		t.Fatalf("b asked %v errs %v usage %v", b.models, errs, models)
	}
}

// The answering backup is marked even when the failed model reported no
// usage (opencode stopped by its log diagnosis).
func TestBackupMarkedWithoutUsageFromTheFailedModel(t *testing.T) {
	a := &fake{id: "a", events: []provider.Event{fail(provider.CodeQuotaExceeded, "no credit")}}
	b := &fake{id: "b", events: []provider.Event{text("hi"), usage(4)}}
	main := &fake{id: "m", events: []provider.Event{text("own"), usage(2)}}
	for _, tc := range []struct {
		d    *Driver
		want bool
	}{{drv(a, b), true}, {drv(main, b), false}} {
		ch, _ := tc.d.Stream(context.Background(), provider.Request{})
		for _, e := range collect(t, ch) {
			if e.Kind == provider.EventUsage && e.Usage.Backup != tc.want {
				t.Errorf("usage %+v, want Backup %v", e.Usage, tc.want)
			}
		}
	}
}

package moon

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// Deterministic-first US-6: a context with Replace stands in for the moon's
// earlier replies. Every earlier input and the last reply are still sent, a
// first turn is as before, and when the context fails, the turn sends its
// whole history.
func TestContextReplacesEarlierReplies(t *testing.T) {
	d := &fakeDriver{reply: func(n int, _ provider.Request) ([]provider.Event, bool) {
		return text(strings.Repeat("long reply ", 50) + string(rune('A'+n))), false
	}}
	var mu sync.Mutex
	fail := false
	m, err := New(Config{Spec: spec(60000), Driver: d, Store: store.New(t.TempDir()),
		Context: func(context.Context, string) (TurnContext, error) {
			mu.Lock()
			defer mu.Unlock()
			if fail { // what comes with an error is never used to replace
				return TurnContext{Replace: true, Messages: []provider.Message{{Role: "user", Text: "half a manifest"}, {Role: "assistant", Text: "Understood."}}}, errors.New("no manifest")
			}
			return TurnContext{System: "\nTASK NOTE", Replace: true, Messages: []provider.Message{
				{Role: "user", Text: "<manifest>records</manifest>"}, {Role: "assistant", Text: "Understood."}}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	send := func(s string) provider.Request {
		t.Helper()
		if err := m.Send(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		until(t, m, EventTurnDone)
		waitState(t, m, Idle)
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.reqs[len(d.reqs)-1]
	}

	// A first turn has no history: nothing to replace, so the context
	// isn't added either.
	first := send("the task prompt")
	if len(first.Messages) != 1 || first.Messages[0].Text != "the task prompt" || strings.Contains(first.System, "TASK NOTE") {
		t.Fatalf("first turn %+v", first.Messages)
	}

	send("a person's note")
	third := send("rejected: smaller")
	msgs := third.Messages
	if len(msgs) != 5 {
		t.Fatalf("%d messages: %+v", len(msgs), msgs)
	}
	short := msgs[0].Text
	for _, want := range []string{"the task prompt", "a person's note"} {
		if !strings.Contains(short, want) {
			t.Errorf("the shortened history lacks %q:\n%s", want, short)
		}
	}
	// The last reply is the moon's own turn, never inside a user message.
	if msgs[0].Role != "user" || msgs[1].Role != "assistant" || !strings.HasSuffix(msgs[1].Text, "long reply B") {
		t.Errorf("the last reply isn't the moon's own turn: %+v", msgs[:2])
	}
	for _, msg := range msgs {
		if msg.Role == "user" && strings.Contains(msg.Text, "long reply") {
			t.Errorf("a reply was sent as a user message: %q", msg.Text)
		}
	}
	if strings.Contains(short, "long reply A") || strings.Contains(msgs[1].Text, "long reply A") {
		t.Error("an earlier reply other than the last was sent")
	}
	if msgs[2].Text != "<manifest>records</manifest>" || msgs[4].Text != "rejected: smaller" || !strings.Contains(third.System, "TASK NOTE") {
		t.Errorf("%+v", msgs)
	}

	// The context fails: the whole history, as without it.
	mu.Lock()
	fail = true
	mu.Unlock()
	full := send("fourth")
	var all []string
	for _, msg := range full.Messages {
		all = append(all, msg.Text)
	}
	joined := strings.Join(all, "\n")
	if !strings.Contains(joined, "long reply A") || strings.Contains(joined, "<earlier_message") || strings.Contains(joined, "half a manifest") || len(full.Messages) != 7 {
		t.Errorf("fallback isn't the whole history: %d messages", len(full.Messages))
	}
}

// A shortened history that wouldn't fit the context window isn't used: the
// turn compacts and sends its history as without a context, and what was
// meant to replace it isn't added.
func TestReplaceThatDoesntFitCompacts(t *testing.T) {
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) { return text("ok"), false }}
	big := strings.Repeat("x", 4000)
	m, err := New(Config{Spec: spec(1000), Driver: d, Store: store.New(t.TempDir()),
		Context: func(context.Context, string) (TurnContext, error) {
			return TurnContext{Replace: true, Messages: []provider.Message{{Role: "user", Text: big}, {Role: "assistant", Text: "Understood."}}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"one", "two"} {
		if err := m.Send(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		until(t, m, EventTurnDone)
		waitState(t, m, Idle)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	last := d.reqs[len(d.reqs)-1]
	for _, msg := range last.Messages {
		if strings.Contains(msg.Text, "<earlier_message") || msg.Text == big {
			t.Fatal("a shortened history past the window, or its context, was sent")
		}
	}
}

// The full history compacts once it is over the limit, also while each
// shortened turn fits: it is what a turn falls back to when the manifest
// fails, so it must never grow past the window (code review of #130).
func TestReplaceStillCompactsTheFullHistory(t *testing.T) {
	d := &fakeDriver{reply: func(int, provider.Request) ([]provider.Event, bool) {
		return text(strings.Repeat("r", 1200)), false // about 300 tokens a reply
	}}
	m, err := New(Config{Spec: spec(1000), Driver: d, Store: store.New(t.TempDir()),
		Context: func(context.Context, string) (TurnContext, error) {
			return TurnContext{Replace: true, Messages: []provider.Message{{Role: "user", Text: "<manifest>records</manifest>"}, {Role: "assistant", Text: "Understood."}}}, nil
		}})
	if err != nil {
		t.Fatal(err)
	}
	compacted := false
	for i := range 5 {
		if err := m.Send(context.Background(), fmt.Sprintf("turn %d", i)); err != nil {
			t.Fatal(err)
		}
		for _, e := range until(t, m, EventTurnDone) {
			compacted = compacted || e.Kind == EventCompacted
		}
		waitState(t, m, Idle)
	}
	if !compacted {
		t.Fatal("the full history grew past the limit without compacting")
	}
	// It is checked before each turn, so at most the limit (800) plus the
	// turn just added (about 305); without compacting it is over 1,500.
	if n := m.contextTokens(""); n > 800+310 {
		t.Errorf("the full history is %d tokens", n)
	}
}

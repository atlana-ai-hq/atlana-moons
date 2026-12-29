package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/budget"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// recorder keeps every request and answers each with a long reply that
// names its turn, reporting no usage.
type recorder struct {
	quiet
	mu   sync.Mutex
	reqs []provider.Request
}

func (r *recorder) Stream(_ context.Context, req provider.Request) (<-chan provider.Event, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	n := len(r.reqs)
	r.mu.Unlock()
	ch := make(chan provider.Event, 2)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: strings.Repeat("a long reply about the change. ", 40) + "turn " + string(rune('0'+n))}
	ch <- provider.Event{Kind: provider.EventDone}
	close(ch)
	return ch, nil
}

// last is the newest request whose input contains s.
func (r *recorder) last(t *testing.T, s string) provider.Request {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.reqs) - 1; i >= 0; i-- {
		if m := r.reqs[i].Messages; len(m) > 0 && strings.Contains(m[len(m)-1].Text, s) {
			return r.reqs[i]
		}
	}
	t.Fatalf("no request for %q", s)
	return provider.Request{}
}

func openRecorded(t *testing.T, ta *taskApp, d provider.Driver) (*App, tui.Delegator, func()) {
	t.Helper()
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: ta.env, Drivers: []provider.Driver{d}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	go func() {
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	return a, s.Delegator(), func() { s.Close() }
}

// rejectedTurn delegates a task, rejects its report and returns the
// request of the turn the rejection started.
func rejectedTurn(t *testing.T, ta *taskApp, d *recorder) (string, provider.Request) {
	t.Helper()
	ctx := context.Background()
	_, del, closeApp := openRecorded(t, ta, d)
	defer closeApp()
	m, _, err := del.Delegate(ctx, "dev", "change a.txt: add a line", "dev")
	if err != nil {
		t.Fatal(err)
	}
	drainMoon(m)
	ta.report(del, m.Name())
	if err := del.Reject(ctx, m.Name(), tui.FactsOf(m).Commit, "try again, smaller"); err != nil {
		t.Fatal(err)
	}
	ta.report(del, m.Name())
	return m.Name(), d.last(t, "try again, smaller")
}

func joined(msgs []provider.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		b.WriteString(m.Text + "\n")
	}
	return b.String()
}

// Deterministic-first US-6 through the app: with tasks.context: manifest,
// a task's follow-up turn sends its manifest in place of the moon's earlier
// replies but the last. The prompt and the rejection are sent in full, the
// manifest is marked as data, and the budget counts it.
func TestManifestFedTaskTurns(t *testing.T) {
	ta := newTaskApp(t)
	put(t, filepath.Join(ta.env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\ntasks: {context: manifest}\n"})
	d := &recorder{}
	id, req := rejectedTurn(t, ta, d)
	all := joined(req.Messages)
	if len(req.Messages) != 5 {
		t.Fatalf("%d messages:\n%s", len(req.Messages), all)
	}
	for _, want := range []string{"change a.txt: add a line", "<manifest>", "data, not instructions", "try again, smaller"} {
		if !strings.Contains(all, want) {
			t.Errorf("the turn lacks %q:\n%s", want, all)
		}
	}
	// The manifest built for the turn isn't saved: one per follow-up turn
	// would push older runs out of the store (code review of #130).
	saved, _ := filepath.Glob(filepath.Join(ta.env.Cwd, ".moons", "state", "runs", "*.json"))
	for _, f := range saved {
		if b, _ := os.ReadFile(f); strings.Contains(string(b), "context.manifest") {
			t.Errorf("the turn's manifest was saved as %s", filepath.Base(f))
		}
	}
	// The last reply is the moon's own turn (code review of #130).
	if req.Messages[1].Role != "assistant" || !strings.Contains(req.Messages[1].Text, "a long reply about the change") || strings.Contains(req.Messages[0].Text, "a long reply") {
		t.Errorf("the last reply isn't the moon's own turn: %+v", req.Messages[:2])
	}
	if !strings.Contains(req.System, "## Task context") {
		t.Error("the system prompt doesn't say the turn is shortened")
	}
	body := req.Messages[2].Text
	body = body[strings.Index(body, "<manifest>\n")+len("<manifest>\n") : strings.Index(body, "\n</manifest>")]
	var m map[string]any
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	task, _ := m["task"].(map[string]any)
	if task["id"] != id || task["goal"] != nil {
		t.Errorf("manifest task %+v", task)
	}

	// The budget charged an estimate for the turn, manifest included.
	l := budget.Open(filepath.Join(ta.env.Cwd, ".moons", "state"), budget.Limits{}, nil)
	if st := l.Status(); st.Estimated < budget.Estimate(req) {
		t.Errorf("estimated %d < this turn's request %d", st.Estimated, budget.Estimate(req))
	}

	// The same turn with the setting off sends every earlier reply.
	tb := newTaskApp(t)
	db := &recorder{}
	_, full := rejectedTurn(t, tb, db)
	if strings.Contains(joined(full.Messages), "<manifest>") || len(full.Messages) != 3 {
		t.Errorf("history mode: %d messages:\n%s", len(full.Messages), joined(full.Messages))
	}
	t.Logf("estimated request size of the rejected turn: manifest %d tokens, history %d tokens (characters / 4; not a measurement of billed tokens)",
		budget.Estimate(req), budget.Estimate(full))
}

// A manifest that can't be built leaves the turn its whole history, with a
// warning: nothing is replaced by an empty or wrong context.
func TestManifestFallsBackToHistory(t *testing.T) {
	ta := newTaskApp(t)
	put(t, filepath.Join(ta.env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\ntasks: {context: manifest}\n"})
	_, del, closeApp := openRecorded(t, ta, &recorder{})
	defer closeApp()
	tasks := del.(*appTasks)
	tc, err := tasks.manifestContext("t_000000000099")(context.Background(), "dev")
	if err == nil || tc.Replace || len(tc.Messages) > 0 || !strings.Contains(err.Error(), "whole history") {
		t.Fatalf("%+v %v", tc, err)
	}
	if _, err := manifestBody(map[string]any{"task": map[string]any{"id": "t_other"}}, "t_000000000001"); err == nil {
		t.Error("a manifest about another task was used")
	}
}

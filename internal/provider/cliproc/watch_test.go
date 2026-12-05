package cliproc

import (
	"bufio"
	"context"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

func short(t *testing.T, quiet, first time.Duration) {
	t.Helper()
	q, f := QuietAfter, FirstOutputLimit
	QuietAfter, FirstOutputLimit = quiet, first
	t.Cleanup(func() { QuietAfter, FirstOutputLimit = q, f })
}

// lines sends each stdout line as text and finishes on "done".
func lines(r io.Reader, send func(provider.Event)) bool {
	sc := bufio.NewScanner(r)
	for sc.Scan() {
		if sc.Text() == "done" {
			send(provider.Event{Kind: provider.EventDone})
			return true
		}
		send(provider.Event{Kind: provider.EventTextDelta, Text: sc.Text()})
	}
	return false
}

func collect(t *testing.T, ch <-chan provider.Event) []provider.Event {
	t.Helper()
	var evs []provider.Event
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e, ok := <-ch:
			if !ok {
				return evs
			}
			evs = append(evs, e)
		case <-deadline:
			t.Fatal("the stream never ended")
		}
	}
}

// A CLI that prints nothing (out of credit, retrying quietly) gets a
// "still waiting" line, then is stopped with an error that says what to check.
func TestSilentCLIWarnsThenStops(t *testing.T) {
	short(t, 60*time.Millisecond, 400*time.Millisecond)
	cmd := exec.Command("sh", "-c", "echo 'Error 402: payment required, retrying' >&2; sleep 30")
	start := time.Now()
	ch, err := Start(context.Background(), Spec{Name: "fakecli", Cmd: cmd, Parse: lines, Hint: "Check the model."})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, ch)
	if time.Since(start) > 5*time.Second {
		t.Fatalf("took %s: the process wasn't stopped", time.Since(start))
	}
	var warned bool
	var last provider.Event
	for _, e := range evs {
		if e.Kind == provider.EventWarning && strings.Contains(e.Text, "still waiting") {
			warned = true
			if !strings.Contains(e.Text, "402") {
				t.Errorf("warning without the stderr line: %q", e.Text)
			}
		}
		last = e
	}
	if !warned {
		t.Fatalf("no still-waiting warning in %v", evs)
	}
	if last.Kind != provider.EventError || !strings.Contains(last.Err.Message, "gave no answer") ||
		!strings.Contains(last.Err.Message, "402") || !strings.Contains(last.Err.Message, "Check the model.") {
		t.Fatalf("last event: %+v", last)
	}
}

// A CLI that answers, even slowly after its first output, is never stopped.
func TestSlowButAnsweringCLIIsNotStopped(t *testing.T) {
	short(t, 60*time.Millisecond, 300*time.Millisecond)
	cmd := exec.Command("sh", "-c", "echo hello; sleep 0.6; echo done")
	ch, err := Start(context.Background(), Spec{Name: "fakecli", Cmd: cmd, Parse: lines})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, ch)
	for _, e := range evs {
		if e.Kind == provider.EventError {
			t.Fatalf("stopped a CLI that answered: %+v", e.Err)
		}
	}
	if evs[len(evs)-1].Kind != provider.EventDone {
		t.Fatalf("no done: %v", evs)
	}
}

// Cancelling still sends no error, even while the watchdog runs.
func TestCancelSendsNoError(t *testing.T) {
	short(t, 50*time.Millisecond, time.Minute)
	ctx, cancel := context.WithCancel(context.Background())
	ch, err := Start(ctx, Spec{Name: "fakecli", Cmd: exec.Command("sh", "-c", "sleep 30"), Parse: lines})
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(150*time.Millisecond, cancel)
	for _, e := range collect(t, ch) {
		if e.Kind == provider.EventError {
			t.Fatalf("error after cancel: %+v", e.Err)
		}
	}
}

// A Diagnose hook that finds the cause stops the CLI at once with it.
func TestDiagnoseStopsEarly(t *testing.T) {
	short(t, 40*time.Millisecond, time.Minute)
	start := time.Now()
	ch, err := Start(context.Background(), Spec{Name: "fakecli", Cmd: exec.Command("sh", "-c", "sleep 30"), Parse: lines,
		Diagnose: func(time.Time) *provider.Error {
			return &provider.Error{Code: provider.CodeQuotaExceeded, Message: "fakecli can't use m: Free usage limit reached."}
		}})
	if err != nil {
		t.Fatal(err)
	}
	evs := collect(t, ch)
	if time.Since(start) > 5*time.Second {
		t.Fatalf("took %s", time.Since(start))
	}
	last := evs[len(evs)-1]
	if last.Kind != provider.EventError || last.Err.Code != provider.CodeQuotaExceeded || !strings.Contains(last.Err.Message, "Free usage") {
		t.Fatalf("last: %+v", last)
	}
}

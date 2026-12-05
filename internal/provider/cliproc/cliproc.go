// Package cliproc runs a provider CLI as a streaming subprocess: its own
// process group, SIGTERM then SIGKILL on cancel, and a stderr tail for errors.
// It is shared by the CLI drivers other than claudecli.
package cliproc

import (
	"context"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// KillGrace is how long a cancelled CLI gets after SIGTERM before SIGKILL.
const KillGrace = 3 * time.Second

// Silence limits for a CLI that prints nothing (a provider out of credit or
// rate-limited, retrying quietly): a "still waiting" line every QuietAfter,
// and a stop with an error when nothing at all came in FirstOutputLimit.
// They are long because a CLI may run a local model that first loads into
// memory; a known provider error is caught sooner by Spec.Diagnose.
var (
	QuietAfter       = 60 * time.Second
	FirstOutputLimit = 5 * time.Minute
)

// Runner runs a command and returns its standard output.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// Commander builds the command to run; tests replace it to replay fixtures.
type Commander func(name string, args ...string) *exec.Cmd

// Parser reads the CLI's stdout, sends events, and reports whether the reply
// finished normally (so a clean exit without it is a parse error).
type Parser func(r io.Reader, send func(provider.Event)) bool

// Spec is one streaming run.
type Spec struct {
	Name    string    // the CLI's name for messages, e.g. "grok"
	Cmd     *exec.Cmd // built but not started; Stdin may be set
	Parse   Parser
	Cleanup func() // runs after the process exits (temp files); may be nil
	// Classify picks the error code for a failed exit from the stderr tail;
	// nil means provider_unavailable.
	Classify func(stderr string) provider.Code
	// Hint says what to check when the CLI gives no answer, e.g. its model
	// and credit; "" uses a generic hint.
	Hint string
	// Diagnose, when set, looks outside stdout (a log file) for why the CLI
	// is silent, counting only what happened since the run started. A
	// non-nil error stops the CLI at once and ends the turn with it.
	Diagnose func(since time.Time) *provider.Error
}

// activity records when the CLI last printed to stdout.
type activity struct {
	r    io.Reader
	last atomic.Int64 // unix nanoseconds; 0 = nothing yet
}

func (a *activity) Read(p []byte) (int, error) {
	n, err := a.r.Read(p)
	if n > 0 {
		a.last.Store(time.Now().UnixNano())
	}
	return n, err
}

// Start runs the command and streams its events until it exits. Cancelling
// ctx stops the whole process group and sends no error event.
func Start(ctx context.Context, s Spec) (<-chan provider.Event, error) {
	cmd := s.Cmd
	var stderr Tail
	cmd.Stderr = &stderr
	setProcessGroup(cmd)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cleanup(s)
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cleanup(s)
		return nil, &provider.Error{Code: provider.CodeUnavailable, Message: err.Error()}
	}

	out := make(chan provider.Event, 64)
	stopped := make(chan struct{})
	var timedOut atomic.Bool
	var diagnosed atomic.Pointer[provider.Error]
	go func() {
		select {
		case <-ctx.Done():
			terminate(cmd)
			select {
			case <-stopped:
			case <-time.After(KillGrace):
				kill(cmd)
			}
		case <-stopped:
		}
	}()

	// send is shared by the parser and the watchdog; it drops events once
	// the channel is closed.
	var mu sync.Mutex
	closed := false
	send := func(e provider.Event) {
		mu.Lock()
		defer mu.Unlock()
		if closed {
			return
		}
		select {
		case out <- e:
		case <-ctx.Done():
		}
	}

	act := &activity{r: stdout}
	start := time.Now()
	go watch(ctx, s, cmd, act, start, QuietAfter, FirstOutputLimit, &stderr, stopped, &timedOut, &diagnosed, send)

	go func() {
		done := s.Parse(act, send)
		_, _ = io.Copy(io.Discard, stdout)
		werr := cmd.Wait()
		close(stopped)
		cleanup(s)
		switch {
		case ctx.Err() != nil:
		case diagnosed.Load() != nil:
			d := diagnosed.Load()
			send(ErrEvent(d.Code, d.Message))
		case timedOut.Load():
			send(ErrEvent(provider.CodeUnavailable, noAnswer(s, time.Since(start), stderr.String())))
		case done:
		case werr != nil:
			code := provider.CodeUnavailable
			if s.Classify != nil {
				code = s.Classify(stderr.String())
			}
			send(ErrEvent(code, i18n.Sprintf("%s exited: %v: %s", s.Name, werr, stderr.String())))
		default:
			send(ErrEvent(provider.CodeStreamParse, i18n.Sprintf("%s ended without a result", s.Name)))
		}
		mu.Lock()
		closed = true
		close(out)
		mu.Unlock()
	}()
	return out, nil
}

// watch tells the user when the CLI has been silent, and stops it when it
// printed nothing at all within FirstOutputLimit.
func watch(ctx context.Context, s Spec, cmd *exec.Cmd, act *activity, start time.Time, quiet, first time.Duration, stderr *Tail, stopped <-chan struct{}, timedOut *atomic.Bool, diagnosed *atomic.Pointer[provider.Error], send func(provider.Event)) {
	tick := quiet / 4
	if tick <= 0 {
		tick = time.Second
	}
	t := time.NewTicker(tick)
	defer t.Stop()
	warned := start
	for {
		select {
		case <-stopped:
			return
		case <-ctx.Done():
			return
		case now := <-t.C:
			last := start
			if ns := act.last.Load(); ns != 0 {
				last = time.Unix(0, ns)
			}
			if act.last.Load() == 0 && s.Diagnose != nil {
				if d := s.Diagnose(start); d != nil {
					diagnosed.Store(d)
					stop(cmd, stopped)
					return
				}
			}
			if act.last.Load() == 0 && now.Sub(start) >= first {
				timedOut.Store(true)
				stop(cmd, stopped)
				return
			}
			if now.Sub(last) >= quiet && now.Sub(warned) >= quiet {
				warned = now
				msg := i18n.Sprintf("%s hasn't answered for %s; still waiting (Esc cancels)", s.Name, now.Sub(last).Round(time.Second))
				if line := lastLine(stderr.String()); line != "" {
					msg += i18n.Sprintf(". Last from %s: %s", s.Name, line)
				}
				send(provider.Event{Kind: provider.EventWarning, Text: msg})
			}
		}
	}
}

// stop ends the CLI: SIGTERM, then SIGKILL after KillGrace.
func stop(cmd *exec.Cmd, stopped <-chan struct{}) {
	terminate(cmd)
	select {
	case <-stopped:
	case <-time.After(KillGrace):
		kill(cmd)
	}
}

// noAnswer is the error for a CLI stopped for printing nothing.
func noAnswer(s Spec, after time.Duration, stderr string) string {
	msg := i18n.Sprintf("%s gave no answer in %s and was stopped.", s.Name, after.Round(time.Second))
	if line := lastLine(stderr); line != "" {
		msg += " " + i18n.Sprintf("Last from %s: %s.", s.Name, line)
	}
	hint := s.Hint
	if hint == "" {
		hint = i18n.Sprintf("Run `%s` yourself to see what it says, and check its login, model and quota.", s.Name)
	}
	return msg + " " + hint
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func cleanup(s Spec) {
	if s.Cleanup != nil {
		s.Cleanup()
	}
}

// ErrEvent builds an error event.
func ErrEvent(code provider.Code, msg string) provider.Event {
	return provider.Event{Kind: provider.EventError, Err: &provider.Error{Code: code, Message: msg}}
}

// Tail keeps the last 2 KiB written to it (a CLI's stderr). It is safe to
// read while the CLI is still writing (the watchdog does).
type Tail struct {
	mu sync.Mutex
	b  []byte
}

func (t *Tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = t.b[len(t.b)-2048:]
	}
	return len(p), nil
}

func (t *Tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}

// Prompt renders the conversation as one text prompt for a single-turn CLI run.
func Prompt(msgs []provider.Message) string {
	if len(msgs) == 1 {
		return msgs[0].Text
	}
	var b strings.Builder
	b.WriteString("<conversation>\n")
	for _, m := range msgs[:len(msgs)-1] {
		b.WriteString("<" + m.Role + ">\n" + m.Text + "\n</" + m.Role + ">\n")
	}
	b.WriteString("</conversation>\n\nReply to this latest message from the user:\n\n")
	b.WriteString(msgs[len(msgs)-1].Text)
	return b.String()
}

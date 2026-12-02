// Package cliproc runs a provider CLI as a streaming subprocess: its own
// process group, SIGTERM then SIGKILL on cancel, and a stderr tail for errors.
// It is shared by the CLI drivers other than claudecli.
package cliproc

import (
	"context"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// KillGrace is how long a cancelled CLI gets after SIGTERM before SIGKILL.
const KillGrace = 3 * time.Second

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

	go func() {
		defer close(out)
		send := func(e provider.Event) {
			select {
			case out <- e:
			case <-ctx.Done():
			}
		}
		done := s.Parse(stdout, send)
		_, _ = io.Copy(io.Discard, stdout)
		werr := cmd.Wait()
		close(stopped)
		cleanup(s)
		switch {
		case ctx.Err() != nil:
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
	}()
	return out, nil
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

// Tail keeps the last 2 KiB written to it (a CLI's stderr).
type Tail struct{ b []byte }

func (t *Tail) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 2048 {
		t.b = t.b[len(t.b)-2048:]
	}
	return len(p), nil
}

func (t *Tail) String() string { return strings.TrimSpace(string(t.b)) }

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

// Package scripts runs a moon's declared token-saving scripts before the
// model call, so the model reads a few lines of output instead of doing the
// work itself.
//
// Rules:
//   - Only scripts declared in moon.yaml run; nothing the model writes is ever
//     executed.
//   - A script runs with exec.CommandContext, cwd = the project root. Its
//     program is resolved against the moon folder. No shell is used unless
//     `run` starts with `sh -c` (or `bash -c`).
//   - The timeout and the output cap always hold: output is stripped of ANSI
//     codes, invalid UTF-8 is replaced, and output past max_output_bytes is
//     cut to head + tail around a "[truncated N bytes]" marker.
//   - A failure or a timeout is data in Result, never a crash.
//   - The first run of a script, and any run after its definition or file
//     changed, asks an Approver; approved hashes are stored (see Gate).
package scripts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// Script is a declared script, as loaded from moon.yaml.
type Script = moonspec.Script

// StderrTailBytes is how much of stderr a Result keeps.
const StderrTailBytes = 2048

// Default limits, used when a Script leaves them at zero.
const (
	DefaultTimeout        = 60 * time.Second
	DefaultMaxOutputBytes = 16384
)

// Result is what a script run produced.
type Result struct {
	ExitCode   int
	Stdout     string // sanitized and trimmed to the cap
	StderrTail string // sanitized last StderrTailBytes of stderr
	Truncated  bool
	TimedOut   bool
	Canceled   bool // the caller gave up before it finished
	NotStarted bool // the program couldn't be started; StderrTail says why
	Duration   time.Duration
}

// Failed reports whether the script didn't finish with exit code 0.
func (r Result) Failed() bool { return r.TimedOut || r.ExitCode != 0 }

// Runner runs scripts for one moon.
type Runner struct {
	Root    string // project root: the working directory of every script
	MoonDir string // the moon folder: relative programs resolve against it
	// Getenv reads the app's environment for the allowlisted variables
	// (os.Getenv when nil).
	Getenv func(string) string
}

// EnvAllowlist is the only environment a script gets: never API keys.
var EnvAllowlist = []string{"PATH", "HOME", "LANG", "TERM", "TMPDIR"}

// Environ returns the allowlisted environment for a script.
func (r Runner) Environ() []string {
	get := r.Getenv
	if get == nil {
		get = os.Getenv
	}
	env := []string{}
	for _, k := range EnvAllowlist {
		if v := get(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// Command returns the program and arguments a script runs. For `sh -c`
// scripts the rest of the line is passed to the shell as one argument.
func (r Runner) Command(run string) (string, []string, error) {
	f := strings.Fields(run)
	if len(f) == 0 {
		return "", nil, errors.New("empty run")
	}
	if isShell(run) {
		rest := strings.TrimSpace(run[strings.Index(run, "-c")+2:])
		return f[0], []string{"-c", unquote(rest)}, nil
	}
	if filepath.IsAbs(f[0]) {
		return "", nil, fmt.Errorf("path %q must be relative to the moon folder", f[0])
	}
	return filepath.Join(r.MoonDir, f[0]), f[1:], nil
}

func isShell(run string) bool {
	f := strings.Fields(run)
	return len(f) >= 2 && (f[0] == "sh" || f[0] == "bash") && f[1] == "-c"
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// Run executes s and returns what happened. It never returns an error: a
// script that can't start has ExitCode -1 and the reason in StderrTail.
func (r Runner) Run(ctx context.Context, s Script) Result {
	start := time.Now()
	timeout := time.Duration(s.TimeoutS) * time.Second
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	limit := s.MaxOutputBytes
	if limit <= 0 {
		limit = DefaultMaxOutputBytes
	}
	prog, args, err := r.Command(s.Run)
	if err != nil {
		return Result{ExitCode: -1, NotStarted: true, StderrTail: err.Error(), Duration: time.Since(start)}
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out := &Capture{head: limit, tail: limit}
	errOut := &Capture{tail: StderrTailBytes}
	end := Proc{Prog: prog, Args: args, Dir: r.Root, Env: r.Environ(), Stdout: out, Stderr: errOut}.Run(ctx)

	res := Result{ExitCode: end.Code, TimedOut: end.TimedOut, Canceled: end.Canceled, NotStarted: end.NotStarted, Duration: time.Since(start)}
	res.Stdout, res.Truncated = out.trimmed(limit)
	res.StderrTail = Sanitize(errOut.kept())
	if end.Err != nil && !res.TimedOut {
		res.StderrTail = strings.TrimSpace(res.StderrTail + "\n" + end.Err.Error())
	}
	return res
}

// Proc is one program to run with nothing but the environment it is given, no
// input and no shell. It is stopped with its children when the context ends.
type Proc struct {
	Prog           string
	Args           []string
	Dir            string
	Env            []string
	Stdout, Stderr io.Writer
}

// End is how a Proc ended.
type End struct {
	Code       int // -1 when it has no exit code, or was stopped
	TimedOut   bool
	Canceled   bool
	NotStarted bool
	Err        error // a failure other than an exit code
}

// Run runs p until it ends or ctx does.
func (p Proc) Run(ctx context.Context) End {
	cmd := exec.CommandContext(ctx, p.Prog, p.Args...)
	cmd.Dir, cmd.Env = p.Dir, p.Env
	if cmd.Env == nil {
		cmd.Env = []string{} // nil would pass the app's own environment on
	}
	setProcessGroup(cmd)
	cmd.WaitDelay = time.Second // don't wait forever on children holding the pipes
	cmd.Stdout, cmd.Stderr = p.Stdout, p.Stderr
	err := cmd.Run()

	end := End{TimedOut: errors.Is(ctx.Err(), context.DeadlineExceeded)}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		end.Code = exit.ExitCode()
	default:
		end.Code, end.Err = -1, err
	}
	end.Canceled = err != nil && errors.Is(ctx.Err(), context.Canceled)
	end.NotStarted = cmd.Process == nil && !end.TimedOut && !end.Canceled
	if end.TimedOut && end.Code == 0 {
		end.Code = -1
	}
	return end
}

// Capture keeps the first head bytes and the last tail bytes written to it,
// and counts the rest, so memory stays bounded whatever the script prints.
type Capture struct {
	head, tail int
	h, t       []byte
	total      int
}

// NewCapture keeps the first head and the last tail bytes.
func NewCapture(head, tail int) *Capture { return &Capture{head: head, tail: tail} }

// Cut reports whether something written wasn't kept.
func (c *Capture) Cut() bool { return c.total > len(c.h)+len(c.t) }

// Bytes is what was kept, as written. With Cut, a piece is missing between
// head and tail.
func (c *Capture) Bytes() []byte { return c.kept() }

// Text is the sanitized output, cut to about limit bytes around a marker.
func (c *Capture) Text(limit int) (text string, cut bool) { return c.trimmed(limit) }

func (c *Capture) Write(p []byte) (int, error) {
	c.total += len(p)
	q := p
	if room := c.head - len(c.h); room > 0 {
		n := min(room, len(q))
		c.h = append(c.h, q[:n]...)
		q = q[n:]
	}
	if len(q) > 0 && c.tail > 0 {
		c.t = append(c.t, q...)
		if len(c.t) > c.tail {
			c.t = append(c.t[:0], c.t[len(c.t)-c.tail:]...)
		}
	}
	return len(p), nil
}

func (c *Capture) kept() []byte { return append(append([]byte(nil), c.h...), c.t...) }

// trimmed returns the sanitized output, cut to head + marker + tail when it
// is longer than limit bytes.
func (c *Capture) trimmed(limit int) (string, bool) {
	if c.total <= len(c.h)+len(c.t) {
		// Everything was kept: sanitize first, then measure.
		s := Sanitize(c.kept())
		if len(s) <= limit {
			return s, false
		}
		return cut(s[:limit/2], s[len(s)-limit/2:], len(s)-2*(limit/2)), true
	}
	head := Sanitize(c.h)
	tail := Sanitize(c.t)
	if len(head) > limit/2 {
		head = head[:limit/2]
	}
	if len(tail) > limit/2 {
		tail = tail[len(tail)-limit/2:]
	}
	return cut(head, tail, c.total-len(head)-len(tail)), true
}

func cut(head, tail string, dropped int) string {
	head = strings.ToValidUTF8(head, "")
	tail = strings.ToValidUTF8(tail, "")
	return fmt.Sprintf("%s\n[truncated %d bytes]\n%s", head, dropped, tail)
}

var ansiRE = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[@-Z\\-_]`)

// Sanitize strips ANSI escape codes, replaces invalid UTF-8 with U+FFFD and
// drops other control characters except newline and tab.
func Sanitize(b []byte) string {
	b = ansiRE.ReplaceAll(b, nil)
	b = bytes.ReplaceAll(b, []byte("\r\n"), []byte("\n"))
	var sb strings.Builder
	sb.Grow(len(b))
	for len(b) > 0 {
		r, n := utf8.DecodeRune(b)
		switch {
		case r == utf8.RuneError && n <= 1:
			sb.WriteRune(utf8.RuneError)
		case r == '\n' || r == '\t':
			sb.WriteRune(r)
		case r < 0x20 || r == 0x7f:
		default:
			sb.WriteRune(r)
		}
		b = b[n:]
	}
	return sb.String()
}

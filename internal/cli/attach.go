package cli

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
)

// attach is `moons attach [user@host] [--root dir]` and `moons attach
// --stdio` (US-16). It drives a `moons serve` from this terminal; leaving
// (/detach, ctrl+c) keeps the server running.
func (a *App) attach(args []string) int {
	fs := flag.NewFlagSet("attach", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	root := fs.String("root", "", i18n.T("the project folder on the server (default: the current one)"))
	stdio := fs.Bool("stdio", false, i18n.T("bridge stdin and stdout to the local server (what ssh runs)"))
	auto := fs.Bool("auto-approve", false, "")
	ui := a.uiFlag(fs)
	host, rest := splitFirst(args)
	if err := fs.Parse(rest); err != nil || fs.NArg() > 0 || (*stdio && host != "") {
		a.errorf(i18n.T("usage: moons attach [user@host] [--root dir] [--ui classic|mission] | moons attach --stdio [--root dir]"))
		return ExitInvalid
	}
	if *auto { // a run flag of the server (US-41)
		a.errorf(i18n.T("attach can't turn on --auto-approve: start the server with moons serve --auto-approve"))
		return ExitInvalid
	}
	if !a.setUI(*ui) {
		return ExitInvalid
	}
	if *stdio {
		if !a.rootFlag(*root) {
			return ExitInvalid
		}
		return a.attachStdio()
	}
	log, closeLog := a.logger()
	defer closeLog()

	var rw io.ReadWriteCloser
	var stderr *lockedBuf
	label := host
	if host == "" {
		if !a.rootFlag(*root) {
			return ExitInvalid
		}
		c, err := net.Dial("unix", a.socketPath())
		if err != nil {
			a.errorf(i18n.T("no server runs for this project; start one with `moons serve`"))
			return ExitError
		}
		rw = c
		label, _ = os.Hostname()
	} else {
		if strings.HasPrefix(host, "-") || strings.ContainsAny(host, " \t\n'\"`;|&$") {
			a.errorf(i18n.Sprintf("%q isn't a host (use user@host)", host))
			return ExitInvalid
		}
		var err error
		rw, stderr, err = a.ssh(host, *root)
		if err != nil {
			a.errorf(err.Error())
			return ExitError
		}
	}
	rem, err := session.Dial(rw, "moons attach", label)
	if err != nil {
		msg := err.Error()
		if stderr != nil && strings.TrimSpace(stderr.String()) != "" {
			msg += "\n" + strings.TrimSpace(stderr.String())
		}
		a.errorf(termtext.Clean(msg))
		return ExitError
	}
	defer rem.Close()
	code := a.runOn(rem, log)
	if err := rem.Err(); err != nil {
		if errors.Is(err, session.ErrClosed) {
			msg := i18n.T("the connection to the server was lost; if the server still runs, its work goes on: attach again to see it")
			if stderr != nil && strings.TrimSpace(stderr.String()) != "" {
				msg += "\n" + termtext.Clean(strings.TrimSpace(stderr.String()))
			}
			a.errorf(msg)
			return ExitError
		}
		a.errorf(i18n.Sprintf("the connection to the server was lost: %v", termtext.Clean(err.Error())))
		return ExitError
	}
	if code == ExitOK {
		fmt.Fprintln(a.Stdout, i18n.T("detached; the server keeps running"))
	}
	return code
}

// sshConn is ssh's stdin and stdout as one stream.
type sshConn struct {
	io.Reader
	io.WriteCloser
	cmd *exec.Cmd
}

func (s *sshConn) Close() error {
	s.WriteCloser.Close()
	if s.cmd.Process != nil {
		_ = s.cmd.Process.Kill()
	}
	_ = s.cmd.Wait()
	return nil
}

// ssh runs `ssh -T -- host moons attach --stdio [--root dir]` with the
// user's own ssh, keys and config. Nothing about the login is stored.
func (a *App) ssh(host, root string) (io.ReadWriteCloser, *lockedBuf, error) {
	remote := "moons attach --stdio"
	if root != "" {
		remote += " --root " + shellQuote(root)
	}
	command := a.Env.Command
	if command == nil {
		command = exec.Command
	}
	cmd := command("ssh", "-T", "--", host, remote)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, nil, err
	}
	tail := &lockedBuf{}
	cmd.Stderr = tail
	if err := cmd.Start(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, nil, i18n.New("ssh isn't installed")
		}
		return nil, nil, err
	}
	return &sshConn{Reader: out, WriteCloser: in, cmd: cmd}, tail, nil
}

// shellQuote quotes s for the remote shell.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// attachStdio copies stdin to the local server's socket and its answers to
// stdout. When no server runs it answers with a refusal the client shows.
func (a *App) attachStdio() int {
	c, err := net.Dial("unix", a.socketPath())
	if err != nil {
		host, _ := os.Hostname()
		msg := i18n.Sprintf("no server runs for %s on %s; start one there with `moons serve`", a.Env.Cwd, host)
		fmt.Fprintf(a.Stdout, "{\"v\":%d,\"type\":%q,\"err\":%q}\n", session.Version, session.TypeRefused, msg)
		return ExitError
	}
	defer c.Close()
	go func() {
		if a.Stdin != nil {
			_, _ = io.Copy(c, a.Stdin)
		}
		if uc, ok := c.(*net.UnixConn); ok {
			_ = uc.CloseWrite()
		}
	}()
	_, _ = io.Copy(a.Stdout, c)
	return ExitOK
}

// lockedBuf keeps what ssh printed on stderr (written from exec's goroutine).
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.b.Len() > 8192 {
		l.b.Reset()
	}
	return l.b.Write(p)
}

func (l *lockedBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

package cli

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// socketPath is the project's server socket (US-16):
// $XDG_RUNTIME_DIR/atlana-moons/<hash>.sock, else under the state dir.
func (a *App) socketPath() string { return a.socketOf(a.Env.Cwd) }

func (a *App) socketOf(root string) string {
	dir := ""
	if a.Env.Getenv != nil {
		if x := a.Env.Getenv("XDG_RUNTIME_DIR"); x != "" {
			dir = filepath.Join(x, "atlana-moons")
		}
	}
	if dir == "" {
		dir = filepath.Join(a.Env.LogDir, "run")
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		abs = root
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(dir, hex.EncodeToString(sum[:])[:12]+".sock")
}

// dialServer connects to the project's server. A server that a workspace
// started is named after the project's real folder, so that one is tried when
// this folder was reached through a link.
func (a *App) dialServer() (net.Conn, error) {
	c, err := net.DialTimeout("unix", a.socketPath(), 2*time.Second)
	if err == nil {
		return c, nil
	}
	real, rerr := filepath.EvalSymlinks(a.Env.Cwd)
	if rerr != nil || real == a.Env.Cwd {
		return nil, err
	}
	if c, rerr := net.DialTimeout("unix", a.socketOf(real), 2*time.Second); rerr == nil {
		return c, nil
	}
	return nil, err
}

// rootFlag applies --root to the working directory.
func (a *App) rootFlag(root string) bool {
	if root == "" {
		return true
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		a.errorf(err.Error())
		return false
	}
	if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
		a.errorf(i18n.Sprintf("%s isn't a folder", root))
		return false
	}
	a.Env.Cwd = abs
	return true
}

// serve is `moons serve [--root dir]`: the project's moons, channels and
// groups with no TUI, for `moons attach`. It listens only on a Unix socket.
func (a *App) serve(args []string) int {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	root := fs.String("root", "", i18n.T("the project folder (default: the current one)"))
	auto := fs.Bool("auto-approve", false, i18n.T("answer every approval yes for this run"))
	of := fs.String("workspace", "", i18n.T("internal: the workspace folder that starts this server"))
	project := fs.String("project", "", i18n.T("internal: the project of that workspace"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons serve [--root dir] [--auto-approve]"))
		return ExitInvalid
	}
	a.autoApprove = a.autoApprove || *auto
	var target *workspace.Project
	if *of != "" {
		if a.autoApprove || *root != "" {
			a.errorf(i18n.T("a workspace doesn't take --auto-approve"))
			return ExitInvalid
		}
		var ok bool
		if target, ok = a.ownProject(*of, *project); !ok {
			return ExitInvalid
		}
		a.Env.Cwd = target.Dir
	} else if !a.rootFlag(*root) {
		return ExitInvalid
	}
	log, closeLog := a.logger()
	defer closeLog()

	path := a.socketPath()
	if err := prepareSocketDir(filepath.Dir(path)); err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	if c, err := net.Dial("unix", path); err == nil {
		c.Close()
		a.errorf(i18n.Sprintf("a server already runs for this project (%s)", path))
		return ExitError
	}
	if err := removeStaleSocket(path); err != nil { // left by a server that died
		a.errorf(err.Error())
		return ExitError
	}

	if target != nil {
		if !a.holdRepository(target) {
			return ExitError
		}
		defer a.hold.Close()
	} else {
		release, ok := a.shareRepository(log)
		if !ok {
			return ExitError
		}
		defer release()
	}
	sess, ok := a.localSession(log)
	if !ok {
		return ExitError
	}
	if target != nil && a.goalsShared { // an older moons, which doesn't know the lock
		sess.Close()
		a.errorf(i18n.T("another moons is open in this project; close it first"))
		return ExitError
	}
	ln, err := listenPrivate(path)
	if err != nil {
		sess.Close()
		a.errorf(err.Error())
		return ExitError
	}
	if err := os.Chmod(path, 0o600); err != nil {
		ln.Close()
		sess.Close()
		a.errorf(err.Error())
		return ExitError
	}

	ctx := a.ServeContext
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	if target != nil {
		var end context.CancelFunc
		ctx, end = context.WithCancel(ctx)
		defer end()
		a.serveForWorkspace(ctx, end, log)
	}
	srv := &session.Server{Sess: sess, Log: log}
	srv.Start(ctx)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				if err := srv.Serve(ctx, c); err != nil {
					log.Warn("client", "err", err.Error())
				}
			}()
		}
	}()
	log.Info("serving", "socket", path, "moons", len(sess.MoonList))
	if target != nil {
		fmt.Fprintln(a.Stdout, i18n.Sprintf("serving %d moons; open them with: moons attach --root %s", len(sess.MoonList), shellQuote(target.Dir)))
	} else {
		fmt.Fprintln(a.Stdout, i18n.Sprintf("serving %d moons on %s; attach with `moons attach`", len(sess.MoonList), path))
	}

	<-ctx.Done()
	// Stop: cancel running turns, close the session (state is saved as it
	// goes), remove the socket.
	ln.Close()
	for _, m := range sess.MoonList {
		m.Cancel()
	}
	sess.Close()
	_ = os.Remove(path)
	log.Info("stopped")
	fmt.Fprintln(a.Stdout, i18n.T("server stopped"))
	return ExitOK
}

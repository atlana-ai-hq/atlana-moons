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

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
)

// socketPath is the project's server socket (US-16):
// $XDG_RUNTIME_DIR/atlana-moons/<hash>.sock, else under the state dir.
func (a *App) socketPath() string {
	dir := ""
	if a.Env.Getenv != nil {
		if x := a.Env.Getenv("XDG_RUNTIME_DIR"); x != "" {
			dir = filepath.Join(x, "atlana-moons")
		}
	}
	if dir == "" {
		dir = filepath.Join(a.Env.LogDir, "run")
	}
	abs, err := filepath.Abs(a.Env.Cwd)
	if err != nil {
		abs = a.Env.Cwd
	}
	sum := sha256.Sum256([]byte(abs))
	return filepath.Join(dir, hex.EncodeToString(sum[:])[:12]+".sock")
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
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons serve [--root dir] [--auto-approve]"))
		return ExitInvalid
	}
	a.autoApprove = a.autoApprove || *auto
	if !a.rootFlag(*root) {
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

	release, ok := a.shareRepository(log)
	if !ok {
		return ExitError
	}
	defer release()
	sess, ok := a.localSession(log)
	if !ok {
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
	fmt.Fprintln(a.Stdout, i18n.Sprintf("serving %d moons on %s; attach with `moons attach`", len(sess.MoonList), path))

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

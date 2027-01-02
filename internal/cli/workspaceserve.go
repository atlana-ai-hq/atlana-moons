package cli

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// How long `moons workspace serve` waits for a project to start, and how often
// a project's server looks whether the repository is still the workspace's.
const (
	projectStart = 60 * time.Second
	holdEvery    = 2 * time.Second
)

// workspaceDir is the folder --root names.
func (a *App) workspaceDir(root string) string {
	if root == "" {
		return a.Env.Cwd
	}
	if filepath.IsAbs(root) {
		return filepath.Clean(root)
	}
	return filepath.Join(a.Env.Cwd, root)
}

func (a *App) resolver() workspace.Resolver {
	return workspace.Resolver{LookPath: a.Env.LookPath, Getenv: a.Env.Getenv}
}

// openWorkspace finds the projects of the workspace in dir, or says what is
// wrong with its file.
func (a *App) openWorkspace(dir string) ([]*workspace.Project, bool) {
	w, issues := moonspec.LoadWorkspace(dir)
	if len(issues) > 0 {
		for _, is := range issues {
			a.errorf(termtext.Clean(is.String()))
		}
		return nil, false
	}
	found, err := a.resolver().Resolve(context.Background(), dir, w)
	if err != nil {
		a.errorf(err.Error())
		return nil, false
	}
	return found, true
}

// inProject is this App in p's folder.
func (a *App) inProject(p *workspace.Project) *App {
	there := *a
	there.Env.Cwd = p.Dir
	return &there
}

// whyNot is the first reason p can't be used.
func whyNot(p *workspace.Project) string {
	if p.OK() {
		return ""
	}
	is := p.Issues[0]
	return strings.TrimPrefix(is.Field, "projects."+p.ID+".") + ": " + is.Message
}

// workspaceServe is `moons workspace serve` (US-55): one `moons serve` process
// for each project that can be used and has moons. They share nothing, so a
// mistake or a crash in one stays there.
func (a *App) workspaceServe(args []string) int {
	flags := flag.NewFlagSet("workspace serve", flag.ContinueOnError)
	flags.SetOutput(a.Stderr)
	root := flags.String("root", "", i18n.T("the workspace folder (default: the current one)"))
	auto := flags.Bool("auto-approve", false, "")
	if err := flags.Parse(args); err != nil || flags.NArg() > 0 {
		a.errorf(i18n.T("usage: moons workspace serve [--root dir]"))
		return ExitInvalid
	}
	if *auto || a.autoApprove {
		a.errorf(i18n.T("a workspace doesn't take --auto-approve"))
		return ExitInvalid
	}
	dir := a.workspaceDir(*root)
	found, ok := a.openWorkspace(dir)
	if !ok {
		return ExitInvalid
	}
	ctx := a.ServeContext
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()

	out := &lines{w: a.Stdout}
	running := map[string]*projectServer{}
	for _, p := range found {
		why := a.cantServe(dir, p)
		if why == "" {
			s, err := a.startProject(dir, p, out)
			if err == nil {
				running[p.ID] = s
				continue
			}
			why = err.Error()
		}
		out.say(p.ID, i18n.Sprintf("left out: %s", why))
	}
	ended := make(chan *projectServer, len(running))
	var starting sync.WaitGroup
	for _, s := range running {
		go func() { <-s.done; ended <- s }()
		starting.Add(1)
		go func() { defer starting.Done(); s.wait(ctx) }()
	}
	starting.Wait()
	up := 0
	for _, s := range running {
		if s.up {
			up++
			continue
		}
		select {
		case <-s.done: // it said why itself
		default:
			if ctx.Err() == nil {
				out.say(s.id, i18n.T("it is taking long to start; see `moons workspace tasks` later"))
			}
		}
	}
	if ctx.Err() == nil && up > 0 {
		out.say("", i18n.Sprintf("%d of %d projects are running; Ctrl+C stops them all", up, len(found)))
	}
	driving, stopDriving := context.WithCancel(ctx)
	drove := make(chan struct{})
	some := len(running) > 0
	go func() {
		defer close(drove)
		if some {
			a.driveGoals(driving, dir, found, func(text string) { out.say("", text) })
		}
	}()
	// A start under way is answered before the projects stop.
	defer func() { stopDriving(); <-drove }()
	for ctx.Err() == nil && len(running) > 0 {
		select {
		case <-ctx.Done():
		case s := <-ended:
			delete(running, s.id)
			if ctx.Err() == nil && s.up {
				out.say(s.id, i18n.T("it stopped; the other projects go on. `moons workspace serve` in another terminal starts it again"))
			}
		}
	}
	if ctx.Err() == nil {
		out.say("", i18n.T("no project is running"))
		return ExitError
	}
	stopDriving()
	<-drove
	stopProjects(slices.Collect(maps.Values(running)), out)
	out.say("", i18n.T("workspace stopped"))
	return ExitOK
}

// cantServe says why p is left out; "" when it can start.
func (a *App) cantServe(dir string, p *workspace.Project) string {
	if why := whyNot(p); why != "" {
		return why
	}
	there := a.inProject(p)
	state, ok := there.projectState(true)
	if !ok {
		return i18n.T("its moon files can't be read")
	}
	if len(state.Moons) == 0 {
		return i18n.T("it has no moons")
	}
	// An older moons doesn't know the lock, but its server can be reached, by
	// the folder's name here or its real one.
	named := *a
	named.Env.Cwd = filepath.Join(dir, filepath.FromSlash(p.Declared.Path))
	if there.serving() || named.serving() {
		return i18n.T("a moons server already runs there")
	}
	return ""
}

// projectServer is the process that serves one project.
type projectServer struct {
	id    string
	cmd   *exec.Cmd
	stdin io.Closer // closing it ends the process, also when this one dies
	done  chan struct{}
	up    bool // it answered; set by wait
	alive func() bool
}

func (a *App) startProject(dir string, p *workspace.Project, out *lines) (*projectServer, error) {
	command := a.ServeCommand
	if command == nil {
		command = func(args ...string) (*exec.Cmd, error) {
			self, err := os.Executable()
			if err != nil {
				return nil, err
			}
			return exec.Command(self, args...), nil
		}
	}
	lang := "en"
	if i18n.Current() == i18n.Portuguese {
		lang = "pt-BR"
	}
	cmd, err := command("--lang", lang, "serve", "--workspace", dir, "--project", p.ID)
	if err != nil {
		return nil, err
	}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	w := out.of(p.ID)
	cmd.Dir, cmd.Stdout, cmd.Stderr = p.Dir, w, w
	cmd.WaitDelay = 5 * time.Second // for what it started and left with its output
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &projectServer{id: p.ID, cmd: cmd, stdin: stdin, done: make(chan struct{}), alive: a.inProject(p).serving}
	go func() { _ = cmd.Wait(); w.flush(); close(s.done) }()
	return s, nil
}

// wait returns once the server answers, has ended, or took too long.
func (s *projectServer) wait(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, projectStart)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.done:
			return
		case <-time.After(50 * time.Millisecond):
			if s.alive() {
				s.up = true
				return
			}
		}
	}
}

// stopProjects asks each server to stop and waits for it to save its work.
// Only processes this command started are ever killed.
func stopProjects(list []*projectServer, out *lines) {
	for _, s := range list {
		_ = s.stdin.Close()
	}
	late := time.After(shutdownWait + 5*time.Second)
	for _, s := range list {
		select {
		case <-s.done:
		case <-late:
			late = time.After(0)
			out.say(s.id, i18n.T("it didn't stop in time and was ended"))
			_ = s.cmd.Process.Kill()
			<-s.done
		}
	}
}

// ownProject is the project this server was started for.
func (a *App) ownProject(dir, id string) (*workspace.Project, bool) {
	w, issues := moonspec.LoadWorkspace(dir)
	for _, is := range issues {
		a.errorf(termtext.Clean(is.String()))
	}
	if len(issues) > 0 {
		return nil, false
	}
	p, ok := w.Projects[id]
	if !ok {
		a.errorf(i18n.Sprintf("there is no project %s in this workspace", id))
		return nil, false
	}
	// Only this one: `workspace serve` compared them with each other, and the
	// lock refuses the same repository twice in any case.
	one := *w
	one.Projects = map[string]moonspec.WorkspaceProject{id: p}
	found, err := a.resolver().Resolve(context.Background(), dir, &one)
	if err != nil {
		a.errorf(err.Error())
		return nil, false
	}
	if why := whyNot(found[0]); why != "" {
		a.errorf(termtext.Clean(why))
		return nil, false
	}
	return found[0], true
}

// holdRepository takes p's repository for the workspace. Here a lock that
// can't work is a refusal (ADR 0013).
func (a *App) holdRepository(p *workspace.Project) bool {
	h, err := a.resolver().Hold(context.Background(), a.Env.LogDir, p)
	if errors.Is(err, workspace.ErrBusy) {
		a.errorf(i18n.T("moons is open in this project, or another workspace has it; close it first"))
		return false
	}
	if err != nil {
		a.errorf(termtext.Clean(err.Error()))
		return false
	}
	a.hold = h
	return true
}

// serveForWorkspace ends the server with the workspace, whose end of stdin
// closes even when it was killed, and when the repository is lost.
func (a *App) serveForWorkspace(ctx context.Context, end func(), log *slog.Logger) {
	if a.Stdin != nil {
		go func() { _, _ = io.Copy(io.Discard, a.Stdin); end() }()
	}
	go a.hold.Watch(ctx, holdEvery, func(err error) {
		log.Error("lost the repository", "err", err.Error())
		a.errorf(termtext.Clean(err.Error()))
		end()
	})
}

// lines writes whole lines of several projects, each with its name.
type lines struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lines) say(id, text string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if id != "" {
		text = id + ": " + text
	}
	fmt.Fprintln(l.w, termtext.Clean(text))
}

func (l *lines) of(id string) *projectLines { return &projectLines{l: l, id: id} }

type projectLines struct {
	l    *lines
	id   string
	mu   sync.Mutex
	rest []byte
}

func (p *projectLines) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.rest = append(p.rest, b...)
	for {
		line, rest, ok := bytes.Cut(p.rest, []byte("\n"))
		if !ok && len(p.rest) < 64<<10 {
			return len(b), nil
		}
		p.l.say(p.id, string(line))
		p.rest = append([]byte(nil), rest...)
		if !ok {
			return len(b), nil
		}
	}
}

func (p *projectLines) flush() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.rest) > 0 {
		p.l.say(p.id, string(p.rest))
		p.rest = nil
	}
}

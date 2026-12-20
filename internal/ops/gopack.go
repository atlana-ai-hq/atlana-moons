package ops

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// GoPack is the ID of the Go pack: go.test, go.build and go.vet.
const GoPack = "go"

const (
	goTimeout = 10 * time.Minute
	logHead   = 256 << 10
	logTail   = 768 << 10
	maxDiags  = 50
)

func (d Deps) goOps() ([]Operation, error) {
	lim := Limits{TimeoutMS: goTimeout.Milliseconds(), MaxOutputBytes: 64 << 10}
	// moons can't keep a test off the network, so running tests needs both.
	test, err := New(Definition{
		ID: "go.test", Version: 1, Summary: "run Go tests and report what passed, failed, was skipped or never finished",
		Needs: []Capability{Test, Network}, Limits: lim,
	}, d.goTest)
	if err != nil {
		return nil, err
	}
	build, err := New(Definition{
		ID: "go.build", Version: 1, Summary: "compile Go packages and keep no result",
		Needs: []Capability{Build}, Limits: lim,
	}, func(_ context.Context, in goInput) (Job, *Outcome) { return d.goCheck("build", in) })
	if err != nil {
		return nil, err
	}
	vet, err := New(Definition{
		ID: "go.vet", Version: 1, Summary: "run go vet on Go packages",
		Needs: []Capability{Build}, Limits: lim,
	}, func(_ context.Context, in goInput) (Job, *Outcome) { return d.goCheck("vet", in) })
	return []Operation{test, build, vet}, err
}

type goInput struct {
	Task     string `json:"task,omitempty"`     // run in this task's worktree
	Module   string `json:"module,omitempty"`   // the folder with go.mod; the project's without it
	Packages string `json:"packages,omitempty"` // patterns like ./... ./internal/x, separated by spaces
	Head     string `json:"head,omitempty"`     // refuse to run on another commit than this
}

type goTestInput struct {
	Task       string `json:"task,omitempty"`
	Module     string `json:"module,omitempty"`
	Packages   string `json:"packages,omitempty"`
	Head       string `json:"head,omitempty"`
	Run        string `json:"run,omitempty"` // go test's -run: a pattern for test names
	Race       bool   `json:"race,omitempty"`
	AllowSkips bool   `json:"allow_skips,omitempty"` // skipped tests don't spoil a success
}

// goArgs are the arguments of each command, without the packages.
func goArgs(kind string, in goTestInput) []string {
	switch kind {
	case "test":
		// -count=1: a result from go's cache isn't a run. The timeout is
		// below the operation's, so go can say which test hung.
		args := []string{"test", "-json", "-count=1", "-timeout=9m"}
		if in.Race {
			args = append(args, "-race")
		}
		if in.Run != "" {
			args = append(args, "-run="+in.Run)
		}
		return args
	case "build":
		return []string{"build", "-o", os.DevNull}
	}
	return []string{kind}
}

func goCommands() []string {
	var out []string
	for _, k := range []string{"test", "build", "vet"} {
		out = append(out, "go "+strings.Join(append(goArgs(k, goTestInput{}), "./..."), " "))
	}
	return append(out, goSettings...)
}

// goSettings win over the user's `go env -w` file. Nothing is downloaded, the
// installed toolchain is the one that runs, and no flag from outside, such as
// -toolexec, applies.
var goSettings = []string{"GOPROXY=off", "GOTOOLCHAIN=local", "GOFLAGS=-buildvcs=false"}

// goEnv is what go gets: where its caches are, and no other variable.
func (d Deps) goEnv() []string {
	env := append(scripts.Runner{Getenv: d.Getenv}.Environ(), goSettings...)
	for _, k := range []string{"GOPATH", "GOMODCACHE", "GOCACHE", "XDG_CACHE_HOME", "XDG_CONFIG_HOME"} {
		if v := d.Getenv(k); v != "" {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// GoOutput is the output of the Go pack's operations.
type GoOutput struct {
	GoVersion string   `json:"go_version"`
	Module    string   `json:"module"` // the folder, "." for the project's
	Packages  []string `json:"packages"`
	// The rest is go.test's.
	PackagesPassed  int       `json:"packages_passed,omitempty"`
	PackagesFailed  int       `json:"packages_failed,omitempty"`
	PackagesNoTests int       `json:"packages_without_tests,omitempty"`
	Skipped         []TestRef `json:"skipped,omitempty"` // at most 50
	// Rerun is the input that runs only what failed.
	Rerun *goTestInput `json:"rerun,omitempty"`
}

// TestRef names a test.
type TestRef struct {
	Package string `json:"package"`
	Test    string `json:"test"`
}

// goRun is one prepared go command.
type goRun struct {
	in   goTestInput
	dir  string // where it runs
	prog string
	pkgs []string
	mod  string // the module's path
	task string
	out  GoOutput
	g    *gitinspect.Inspector // nil outside git
	snap *Snapshot
}

var pkgRE = regexp.MustCompile(`^\.(/[A-Za-z0-9_.\-]+)*$`)

func goPackages(s string) ([]string, bool) {
	list := strings.Fields(s)
	if len(list) == 0 {
		return []string{"./..."}, true
	}
	for _, p := range list {
		if !pkgRE.MatchString(p) || slices.Contains(strings.Split(p, "/"), "..") {
			return nil, false
		}
	}
	return list, len(list) <= 100
}

// start checks everything that can refuse the run. Nothing of the project has
// been executed when it does.
func (d Deps) start(ctx context.Context, in goTestInput) (*goRun, *Outcome) {
	no := func(code, msg string) (*goRun, *Outcome) {
		o := fail(Blocked, code, msg)
		o.TaskID = in.Task
		return nil, &o
	}
	pkgs, ok := goPackages(in.Packages)
	if !ok {
		return no(CodeInvalidInput, i18n.T("packages must be patterns below the module, like ./... or ./internal/x"))
	}
	if _, err := regexp.Compile(in.Run); err != nil || len(in.Run) > 4000 || strings.ContainsAny(in.Run, "\x00\n\r") {
		return no(CodeInvalidInput, i18n.T("run must be a valid pattern for test names"))
	}
	if in.Module == "" {
		in.Module = "."
	}
	if !filepath.IsLocal(in.Module) || path.Clean(in.Module) != in.Module {
		return no(CodeInvalidInput, i18n.T("module must be a folder inside the project"))
	}
	p, err := d.Pack(GoPack)
	if err != nil {
		var e *Error
		if errors.As(err, &e) {
			return no(e.Code, e.Message)
		}
		return no(CodePackNotEnabled, err.Error())
	}
	on, err := d.PackEnabled(p)
	if err != nil {
		return no(CodePackNotEnabled, err.Error())
	}
	if !on {
		return no(CodePackNotEnabled, i18n.T("the Go pack isn't on for this project, or it or your Go changed since: a person has to run `moons op enable go` in a terminal"))
	}
	sc, refused := d.scope(ctx, in.Task)
	if refused != nil {
		return nil, refused
	}
	if sc.dir == "" {
		return no(CodeTaskNotLocal, i18n.Sprintf("task %s has no worktree here to run in", in.Task))
	}
	r := &goRun{in: in, prog: p.Program, pkgs: pkgs, task: in.Task}
	r.dir = filepath.Join(sc.dir, filepath.FromSlash(in.Module))
	// A link could lead out of the project.
	real, err1 := filepath.EvalSymlinks(r.dir)
	root, err2 := filepath.EvalSymlinks(sc.dir)
	if err1 != nil || err2 != nil || real != filepath.Join(root, filepath.FromSlash(in.Module)) {
		return no(CodeModuleNotFound, i18n.Sprintf("there is no Go module in %q", in.Module))
	}
	fi, err := os.Lstat(filepath.Join(real, "go.mod"))
	if err != nil || !fi.Mode().IsRegular() {
		return no(CodeModuleNotFound, i18n.Sprintf("there is no Go module in %q", in.Module))
	}
	r.dir = real
	if b, err := os.ReadFile(filepath.Join(real, "go.mod")); err == nil {
		r.mod, _ = goMod(b)
	}

	g, err := gitinspect.Open(ctx, sc.dir, d.LookPath, d.Getenv)
	var ge *gitinspect.Error
	switch {
	case err == nil:
		s, _, err := snapshot(ctx, g)
		if err != nil {
			o := gitOutcome(ctx, err)
			o.Status = Blocked
			return nil, &o
		}
		r.g, r.snap = g, &s
	case ctx.Err() != nil:
		o := stopped(ctx)
		return nil, &o
	case errors.As(err, &ge) && (ge.Code == gitinspect.CodeNotAGitRepo || ge.Code == gitinspect.CodeGitMissing):
		// No snapshot then, and the result has none.
	default:
		return no(gitinspect.CodeInspectError, err.Error())
	}
	if in.Head != "" && (r.snap == nil || r.snap.Head != in.Head) {
		got := ""
		if r.snap != nil {
			got = r.snap.Head
		}
		o := stale(in.Head, got)
		o.Snapshot, o.TaskID = r.snap, in.Task
		return nil, &o
	}

	v := scripts.NewCapture(1024, 0)
	end := scripts.Proc{Prog: r.prog, Args: []string{"env", "GOVERSION"}, Dir: r.dir, Env: d.goEnv(), Stdout: v}.Run(ctx)
	if ctx.Err() != nil {
		o := stopped(ctx)
		return nil, &o
	}
	if end.Code != 0 {
		return no(CodeToolchain, i18n.T("this Go installation doesn't work: `go env GOVERSION` failed"))
	}
	ver, _ := v.Text(200)
	r.out = GoOutput{GoVersion: strings.TrimSpace(ver), Module: in.Module, Packages: pkgs}
	return r, nil
}

// finish adds what every Go result has, and withdraws a success when the files
// changed while it ran: it would be about no state in particular.
func (r *goRun) finish(ctx context.Context, o Outcome, end scripts.End, log *scripts.Capture) Outcome {
	o.TaskID, o.Snapshot, o.Output = r.task, r.snap, r.out
	if !end.NotStarted && !end.TimedOut && !end.Canceled {
		o.ExitCode = &end.Code
	}
	text, cut := log.Text(logHead + logTail)
	text, redacted := redact(text)
	o.Log = &Log{Bytes: len(text), Truncated: cut, Redacted: redacted, Text: text}
	if len(o.Diagnostics) > maxDiags {
		o.Diagnostics, o.Truncated = o.Diagnostics[:maxDiags], true
	}
	for i := range o.Diagnostics {
		m, _ := redact(scripts.Sanitize([]byte(o.Diagnostics[i].Message)))
		o.Diagnostics[i].Message = m
	}
	switch {
	case end.NotStarted:
		o.Status, o.Err = Blocked, &Error{CodeMissingDependency, i18n.T("go couldn't start")}
	case end.TimedOut:
		o.Status, o.Err = TimedOut, &Error{CodeTimedOut, i18n.T("the operation took too long")}
	case end.Canceled:
		o.Status, o.Err = Cancelled, &Error{CodeCancelled, i18n.T("the operation was cancelled")}
	}
	if o.Status == Success && r.g != nil {
		after, _, err := snapshot(ctx, r.g)
		if err != nil || after != *r.snap {
			o.Status, o.Err = Unknown, &Error{CodeSnapshotChanged, i18n.T("the project's files changed while this ran, so the result is about no state in particular")}
		}
	}
	return o
}

// refused recognizes go saying that it can't work here at all.
func refused(text string) *Error {
	switch {
	case strings.Contains(text, "GOTOOLCHAIN=local") && strings.Contains(text, "requires go"):
		return &Error{CodeToolchain, i18n.T("the module asks for a newer Go than the installed one, and moons doesn't download toolchains")}
	case strings.Contains(text, "GOPROXY=off"):
		return &Error{CodeMissingDependency, i18n.T("a module it needs isn't in the local cache, and moons doesn't download: run `go mod download` yourself")}
	}
	return nil
}

// goCheck is go.build and go.vet.
func (d Deps) goCheck(kind string, in goInput) (Job, *Outcome) {
	return Job{Run: func(ctx context.Context) Outcome {
		r, no := d.start(ctx, goTestInput{Task: in.Task, Module: in.Module, Packages: in.Packages, Head: in.Head})
		if no != nil {
			return *no
		}
		log := scripts.NewCapture(logHead, logTail)
		end := scripts.Proc{Prog: r.prog, Args: append(goArgs(kind, r.in), r.pkgs...), Dir: r.dir, Env: d.goEnv(),
			Stdout: log, Stderr: log}.Run(ctx)
		text := scripts.Sanitize(log.Bytes())
		o := Outcome{Status: Success}
		code, msg := CodeBuildFailed, i18n.T("the packages don't compile")
		if kind == "vet" {
			code, msg = CodeVetFailed, i18n.T("go vet found problems")
		}
		switch {
		case end.Code == 0 && strings.Contains(text, "matched no packages"), strings.Contains(text, "no packages to vet"):
			o = fail(Unknown, CodeNoPackages, i18n.T("the patterns match no packages, so nothing was checked"))
		case end.Code != 0:
			o = fail(Failed, code, msg)
			if e := refused(text); e != nil {
				o = Outcome{Status: Blocked, Err: e}
			}
			if o.Diagnostics = compilerDiagnostics(code, text, r.dir); len(o.Diagnostics) == 0 {
				o.Diagnostics = []Diagnostic{{Code: code, Message: tail(text, 2000)}}
			}
		}
		return r.finish(ctx, o, end, log)
	}}, nil
}

var goLineRE = regexp.MustCompile(`^(?:vet: )?([^\s:][^:]*\.(?:go|s|c|h|cc|cpp|mod)):(\d+)(?::\d+)?: (.*)$`)

// compilerDiagnostics reads "# package" and "file:line:col: message" lines.
func compilerDiagnostics(code, text, dir string) []Diagnostic {
	var out []Diagnostic
	pkg := ""
	for _, l := range strings.Split(text, "\n") {
		if p, ok := strings.CutPrefix(l, "# "); ok {
			pkg, _, _ = strings.Cut(strings.Trim(p, "[]"), " ")
			continue
		}
		if m := goLineRE.FindStringSubmatch(l); m != nil {
			n, _ := strconv.Atoi(m[2])
			out = append(out, Diagnostic{Code: code, Package: pkg, File: relFile(dir, m[1]), Line: n, Message: m[3]})
			continue
		}
		if strings.HasPrefix(l, "\t") && len(out) > 0 && len(out[len(out)-1].Message) < 1000 {
			out[len(out)-1].Message += "\n" + strings.TrimSpace(l)
		}
	}
	return out
}

// relFile is a file as seen from the module, and only its name when it is
// somewhere else on this machine.
func relFile(dir, name string) string {
	name = filepath.FromSlash(name)
	if filepath.IsAbs(name) {
		rel, err := filepath.Rel(dir, name)
		if err != nil || !filepath.IsLocal(rel) {
			return filepath.Base(name)
		}
		name = rel
	}
	return filepath.ToSlash(filepath.Clean(name))
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		s = "…" + strings.ToValidUTF8(s[len(s)-n:], "")
	}
	return s
}

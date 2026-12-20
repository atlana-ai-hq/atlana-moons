package ops

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

func (d Deps) goTest(_ context.Context, in goTestInput) (Job, *Outcome) {
	return Job{Run: func(ctx context.Context) Outcome {
		r, no := d.start(ctx, in)
		if no != nil {
			return *no
		}
		ev := newTestEvents()
		stderr := scripts.NewCapture(64<<10, 64<<10)
		end := scripts.Proc{Prog: r.prog, Args: append(goArgs("test", r.in), r.pkgs...), Dir: r.dir, Env: d.goEnv(),
			Stdout: ev, Stderr: stderr}.Run(ctx)
		ev.close()
		_, _ = ev.log.Write(stderr.Bytes())
		o := r.judge(ev, end.Code, scripts.Sanitize(stderr.Bytes()))
		return r.finish(ctx, o, end, ev.log)
	}}, nil
}

// judge turns the events and the exit code into a verdict. Only a run where
// every test it started passed is a success: a skipped test, a package with no
// result or a line that can't be read isn't a pass.
func (r *goRun) judge(ev *testEvents, code int, stderr string) Outcome {
	n := ev.counts
	n.Unfinished = len(ev.open)
	r.out.PackagesPassed, r.out.PackagesFailed, r.out.PackagesNoTests = ev.pkgPassed, len(ev.pkgFailed), ev.pkgNoTests
	r.out.Skipped = ev.skipped[:min(maxDiags, len(ev.skipped))]
	ran := n.Passed+n.Failed+n.Skipped+n.Unfinished > 0

	o := Outcome{Status: Success}
	build := stderr + "\n" + ev.build.String()
	if code != 0 {
		o.Diagnostics = r.testDiagnostics(ev, build)
		r.out.Rerun = r.rerun(ev)
		switch e := refused(build); {
		case e != nil && !ran:
			o.Status, o.Err = Blocked, e
		case !ran && strings.Contains(stderr, "no packages to test"):
			o.Status, o.Err = Unknown, &Error{CodeNoPackages, i18n.T("the patterns match no packages, so nothing was checked")}
		case n.Failed > 0:
			o.Status, o.Err = Failed, &Error{CodeTestsFailed, i18n.Sprintf("%d test(s) failed", n.Failed)}
		case e != nil:
			o.Status, o.Err = Failed, e
		case ev.buildFailed || len(o.Diagnostics) > 0 && o.Diagnostics[0].Code == CodeBuildFailed:
			o.Status, o.Err = Failed, &Error{CodeBuildFailed, i18n.T("the packages don't compile")}
		default:
			o.Status, o.Err = Failed, &Error{CodeTestsFailed, i18n.Sprintf("go test ended with exit code %d", code)}
		}
	} else {
		switch {
		case ev.unread > 0 || n.Unfinished > 0 || len(ev.pkgOpen) > 0 || n.Failed > 0 || len(ev.pkgFailed) > 0:
			o.Status, o.Err = Unknown, &Error{CodeTestsIncomplete, i18n.T("go test ended well, but its report isn't complete")}
		case n.Passed == 0:
			o.Status, o.Err = Unknown, &Error{CodeNoTests, i18n.T("no test passed, because none ran")}
		case n.Skipped > 0 && !r.in.AllowSkips:
			o.Status, o.Err = Unknown, &Error{CodeTestsSkipped, i18n.Sprintf("%d test(s) were skipped; set allow_skips if that is fine", n.Skipped)}
		}
	}
	if ran {
		o.Counts = &n
	}
	o.Truncated = len(ev.skipped) > maxDiags
	return o
}

func (r *goRun) testDiagnostics(ev *testEvents, build string) []Diagnostic {
	var out []Diagnostic
	for _, f := range ev.failed {
		// A parent fails with its subtest, and says less.
		if slices.ContainsFunc(ev.failed, func(o failedTest) bool {
			return o.Package == f.Package && strings.HasPrefix(o.Test, f.Test+"/")
		}) {
			continue
		}
		g := Diagnostic{Code: "test_failed", Package: f.Package, Test: f.Test, Message: f.text}
		if m := testLineRE.FindStringSubmatch(f.text); m != nil {
			g.File = m[1]
			g.Line, _ = strconv.Atoi(m[2])
		}
		out = append(out, g)
	}
	out = append(out, compilerDiagnostics(CodeBuildFailed, build, r.dir)...)
	for _, p := range ev.pkgFailed {
		if !slices.ContainsFunc(out, func(g Diagnostic) bool { return g.Package == p.Package }) {
			out = append(out, Diagnostic{Code: "package_failed", Package: p.Package, Message: p.text})
		}
	}
	for _, t := range ev.unfinished() {
		out = append(out, Diagnostic{Code: "test_unfinished", Package: t.Package, Test: t.Test})
	}
	if len(out) == 0 && strings.TrimSpace(build) != "" {
		out = append(out, Diagnostic{Code: "go_error", Message: tail(build, 2000)})
	}
	return out
}

// rerun selects the top-level tests that failed. It is nil when a package
// failed on its own, since no selection covers that.
func (r *goRun) rerun(ev *testEvents) *goTestInput {
	var pkgs, names []string
	for _, f := range ev.failed {
		top, _, _ := strings.Cut(f.Test, "/")
		names = append(names, regexp.QuoteMeta(top))
		rel, ok := strings.CutPrefix(f.Package, r.mod)
		if !ok || rel != "" && rel[0] != '/' {
			return nil
		}
		pkgs = append(pkgs, "."+rel)
	}
	for _, p := range ev.pkgFailed {
		if !slices.ContainsFunc(ev.failed, func(f failedTest) bool { return f.Package == p.Package }) {
			return nil
		}
	}
	slices.Sort(pkgs)
	slices.Sort(names)
	pkgs, names = slices.Compact(pkgs), slices.Compact(names)
	in := r.in
	in.Packages, in.Run = strings.Join(pkgs, " "), "^("+strings.Join(names, "|")+")$"
	if _, ok := goPackages(in.Packages); len(names) == 0 || !ok || len(in.Run) > 4000 {
		return nil
	}
	if in.Module == "." {
		in.Module = ""
	}
	in.Head = "" // the fix is another commit
	return &in
}

var testLineRE = regexp.MustCompile(`(?m)^\s*([^\s:]+\.go):(\d+): `)

// testEvent is a line of `go test -json` (go doc test2json).
type testEvent struct {
	Action      string
	Package     string
	ImportPath  string // of build-output and build-fail
	Test        string
	Output      string
	FailedBuild string
}

type failedTest struct {
	TestRef
	text string
}

// testEvents reads the events as they come and keeps only what a result
// needs, so a run with endless output takes little memory.
type testEvents struct {
	line []byte
	skip bool // the rest of a line that is too long

	counts      Counts
	open        map[TestRef]*scripts.Capture
	pkgOpen     map[string]*scripts.Capture
	failed      []failedTest
	skipped     []TestRef
	pkgPassed   int
	pkgNoTests  int
	pkgFailed   []failedTest
	buildFailed bool
	build       strings.Builder // what the compiler said, at most 64 KiB
	unread      int             // lines that aren't events
	log         *scripts.Capture
}

const maxEventLine = 1 << 20

func newTestEvents() *testEvents {
	return &testEvents{open: map[TestRef]*scripts.Capture{}, pkgOpen: map[string]*scripts.Capture{}, log: scripts.NewCapture(logHead, logTail)}
}

func (t *testEvents) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		part := p
		if i >= 0 {
			part = p[:i]
		}
		if !t.skip {
			if len(t.line)+len(part) > maxEventLine {
				t.skip, t.line = true, t.line[:0]
				t.unread++
			} else {
				t.line = append(t.line, part...)
			}
		}
		if i < 0 {
			break
		}
		if !t.skip {
			t.event(t.line)
		}
		t.line, t.skip = t.line[:0], false
		p = p[i+1:]
	}
	return n, nil
}

// close takes a last line without a newline: the stream was cut.
func (t *testEvents) close() {
	if len(t.line) > 0 && !t.skip {
		t.event(t.line)
	}
	t.line = nil
}

func (t *testEvents) event(line []byte) {
	if len(bytes.TrimSpace(line)) == 0 {
		return
	}
	var e testEvent
	if json.Unmarshal(line, &e) != nil || e.Action == "" {
		t.unread++
		_, _ = t.log.Write(append(bytes.Clone(line), '\n'))
		return
	}
	if e.Output != "" {
		_, _ = t.log.Write([]byte(e.Output))
	}
	switch e.Action {
	case "build-output":
		if t.build.Len() < 64<<10 {
			t.build.WriteString(e.Output)
		}
		return
	case "build-fail":
		t.buildFailed = true
		return
	}
	if e.Test == "" {
		t.pkg(e)
		return
	}
	ref := TestRef{e.Package, e.Test}
	switch e.Action {
	case "run":
		t.open[ref] = scripts.NewCapture(4096, 4096)
	case "output":
		if c := t.open[ref]; c != nil && !framing(e.Output) {
			_, _ = c.Write([]byte(e.Output))
		}
	case "pass", "fail", "skip":
		c, started := t.open[ref]
		if !started {
			t.unread++ // a result for a test that never started
			return
		}
		delete(t.open, ref)
		switch e.Action {
		case "pass":
			t.counts.Passed++
		case "skip":
			t.counts.Skipped++
			t.skipped = append(t.skipped, ref)
		default:
			t.counts.Failed++
			text, _ := c.Text(2000)
			t.failed = append(t.failed, failedTest{ref, strings.TrimSpace(text)})
		}
	}
}

func (t *testEvents) pkg(e testEvent) {
	switch e.Action {
	case "start":
		t.pkgOpen[e.Package] = scripts.NewCapture(1024, 4096)
	case "output":
		if c := t.pkgOpen[e.Package]; c != nil {
			_, _ = c.Write([]byte(e.Output))
		}
	case "pass", "fail", "skip":
		c := t.pkgOpen[e.Package]
		delete(t.pkgOpen, e.Package)
		switch e.Action {
		case "pass":
			t.pkgPassed++
		case "skip": // no test files
			t.pkgNoTests++
		default:
			text := ""
			if c != nil {
				text, _ = c.Text(2000)
			}
			t.buildFailed = t.buildFailed || e.FailedBuild != ""
			t.pkgFailed = append(t.pkgFailed, failedTest{TestRef{Package: e.Package}, strings.TrimSpace(text)})
		}
	}
}

func (t *testEvents) unfinished() []TestRef {
	var out []TestRef
	for r := range t.open {
		out = append(out, r)
	}
	slices.SortFunc(out, func(a, b TestRef) int {
		return cmp.Or(cmp.Compare(a.Package, b.Package), cmp.Compare(a.Test, b.Test))
	})
	return out
}

// framing is go's own lines around a test's output.
func framing(s string) bool {
	s = strings.TrimLeft(s, " ")
	return strings.HasPrefix(s, "=== ") || strings.HasPrefix(s, "--- ")
}

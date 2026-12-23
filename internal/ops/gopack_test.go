//go:build unix

package ops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

const okTest = "package x\n\nimport \"testing\"\n\nfunc TestOK(t *testing.T) {}\n"

// goProject has the pack on. Its caches are its own, never the user's.
func goProject(t *testing.T, files map[string]string) *project {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go")
	}
	all := map[string]string{"go.mod": "module example.com/x\n\ngo 1.24\n", "x.go": "package x\n"}
	for k, v := range files {
		all[k] = v
	}
	p := newProject(t, all)
	p.env["GOCACHE"] = goCache(t)
	p.enable()
	return p
}

// goCache is one build cache for all tests of this run: an empty one costs
// seconds each time.
func goCache(t *testing.T) string {
	if sharedCache == "" {
		dir, err := os.MkdirTemp("", "moons-ops-gocache")
		if err != nil {
			t.Fatal(err)
		}
		sharedCache = dir
	}
	return sharedCache
}

var sharedCache string

func TestMain(m *testing.M) {
	code := m.Run()
	if sharedCache != "" {
		_ = os.RemoveAll(sharedCache)
	}
	os.Exit(code)
}

func (p *project) enable() {
	p.t.Helper()
	k, err := p.deps.Pack(GoPack)
	if err != nil {
		p.t.Fatal(err)
	}
	if err := p.deps.EnablePack(k); err != nil {
		p.t.Fatal(err)
	}
}

func (p *project) test(in goTestInput) Result { return p.run("go.test", in, Test, Network) }

func TestGoTestPasses(t *testing.T) {
	p := goProject(t, map[string]string{"x_test.go": okTest + "\nfunc TestSub(t *testing.T) { t.Run(\"a\", func(t *testing.T) { t.Log(\"hello\") }) }\n", "sub/s.go": "package sub\n"})
	r := p.test(goTestInput{})
	want(t, r, Success, "")
	out := output[GoOutput](t, r)
	if *r.Counts != (Counts{Passed: 3}) || out.PackagesPassed != 1 || out.PackagesNoTests != 1 || out.PackagesFailed != 0 ||
		!strings.HasPrefix(out.GoVersion, "go1.") || r.Snapshot == nil || r.ExitCode == nil || *r.ExitCode != 0 {
		t.Errorf("%+v %+v", r, out)
	}
	if r.Log == nil || !strings.Contains(r.Log.Text, "hello") || strings.Contains(string(mustJSON(r)), "hello") {
		t.Error("the raw output belongs in the log, and only there")
	}
	for _, op := range []string{"go.build", "go.vet"} {
		want(t, p.run(op, "{}", Build), Success, "")
	}
	if s := p.git("status", "--porcelain"); s != "" {
		t.Errorf("left files behind: %s", s)
	}
}

func TestGoTestFails(t *testing.T) {
	leak := "sk-ant-" + "api03-" + "Zk3Qw9Lr7Tn2Vb8Xc4Mj6Hp1Sd5Gf0Ya"
	p := goProject(t, map[string]string{
		"x_test.go":     okTest + "\nfunc TestBad(t *testing.T) {\n\tt.Run(\"in/ner\", func(t *testing.T) { t.Fatal(\"boom " + leak + "\") })\n}\n",
		"sub/s_test.go": strings.Replace(okTest, "TestOK", "TestBad2", 1) + "\nfunc TestToo(t *testing.T) { t.Error(\"two\") }\n",
	})
	r := p.test(goTestInput{})
	want(t, r, Failed, CodeTestsFailed)
	if *r.Counts != (Counts{Passed: 2, Failed: 3}) || *r.ExitCode != 1 || len(r.Diagnostics) != 2 {
		t.Fatalf("%+v %+v", r.Counts, r.Diagnostics)
	}
	i := slices.IndexFunc(r.Diagnostics, func(d Diagnostic) bool { return d.Package == "example.com/x" })
	if d := r.Diagnostics[i]; d.Test != "TestBad/in/ner" || d.File != "x_test.go" || d.Line != 8 || !strings.Contains(d.Message, "boom") {
		t.Errorf("%+v", d)
	}
	if strings.Contains(string(mustJSON(r)), leak) || strings.Contains(r.Log.Text, leak) || !r.Log.Redacted {
		t.Error("the secret is in the result")
	}

	// The failed ones alone, with the input the result gives.
	again := output[GoOutput](t, r).Rerun
	if again == nil || again.Run != "^(TestBad|TestToo)$" || again.Packages != ". ./sub" {
		t.Fatalf("%+v", again)
	}
	r = p.test(*again)
	want(t, r, Failed, CodeTestsFailed)
	if *r.Counts != (Counts{Failed: 3}) {
		t.Errorf("%+v", r.Counts)
	}
}

// Nothing that isn't a full pass may read as one.
func TestGoTestNotAPass(t *testing.T) {
	skip := okTest + "\nfunc TestSkip(t *testing.T) { t.Skip(\"later\") }\n"
	p := goProject(t, map[string]string{"x_test.go": skip})
	r := p.test(goTestInput{})
	want(t, r, Unknown, CodeTestsSkipped)
	if *r.Counts != (Counts{Passed: 1, Skipped: 1}) || !slices.Equal(output[GoOutput](t, r).Skipped, []TestRef{{"example.com/x", "TestSkip"}}) {
		t.Errorf("%+v", r.Counts)
	}
	r = p.test(goTestInput{AllowSkips: true})
	want(t, r, Success, "")
	if r.Counts.Skipped != 1 {
		t.Error("an allowed skip is still reported")
	}
	want(t, p.test(goTestInput{Run: "TestSkip", AllowSkips: true}), Unknown, CodeNoTests)
	want(t, p.test(goTestInput{Run: "Nothing"}), Unknown, CodeNoTests)

	// A package that doesn't compile hides its tests; the others ran.
	p.put(map[string]string{"x_test.go": okTest, "bad/b.go": "package bad\n\nvar x int = \"s\"\n", "bad/b_test.go": strings.Replace(okTest, "package x", "package bad", 1)})
	p.commit("bad")
	r = p.test(goTestInput{})
	want(t, r, Failed, CodeBuildFailed)
	if r.Counts.Passed != 1 || len(r.Diagnostics) == 0 || r.Diagnostics[0].File != "bad/b.go" || r.Diagnostics[0].Line != 3 {
		t.Errorf("%+v %+v", r.Counts, r.Diagnostics)
	}
	if output[GoOutput](t, r).Rerun != nil {
		t.Error("no test selection covers a package that doesn't compile")
	}
	for _, op := range []string{"go.build", "go.vet"} {
		r = p.run(op, "{}", Build)
		if r.Status != Failed || len(r.Diagnostics) == 0 || r.Diagnostics[0].File != "bad/b.go" {
			t.Errorf("%s: %+v %+v", op, r.Error, r.Diagnostics)
		}
	}

	// Tests that change the project's files: which state was tested?
	p.put(map[string]string{"bad/b.go": "package bad\n", "x_test.go": "package x\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestWrites(t *testing.T) { os.WriteFile(\"left.txt\", nil, 0o644) }\n"})
	p.commit("writes")
	want(t, p.test(goTestInput{}), Unknown, CodeSnapshotChanged)

	// A process that ends without a verdict.
	p.put(map[string]string{"x_test.go": "package x\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestExits(t *testing.T) { os.Exit(3) }\n"})
	r = p.test(goTestInput{})
	if r.Status != Failed || len(r.Diagnostics) == 0 {
		t.Errorf("%+v %+v", r, r.Error)
	}
}

func TestGoVet(t *testing.T) {
	p := goProject(t, map[string]string{"x.go": "package x\n\nimport \"fmt\"\n\nfunc f() { fmt.Printf(\"%d\\n\", \"s\") }\n"})
	r := p.run("go.vet", "{}", Build)
	want(t, r, Failed, CodeVetFailed)
	if d := r.Diagnostics; len(d) != 1 || d[0].File != "x.go" || d[0].Line != 5 {
		t.Errorf("%+v", d)
	}
	if err := os.Mkdir(filepath.Join(p.root, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	want(t, p.run("go.build", goInput{Packages: "./empty/..."}, Build), Unknown, CodeNoPackages)
	want(t, p.run("go.vet", goInput{Packages: "./empty/..."}, Build), Unknown, CodeNoPackages)
	want(t, p.test(goTestInput{Packages: "./empty/..."}), Unknown, CodeNoPackages)
	want(t, p.run("go.build", goInput{Packages: "./gone"}, Build), Failed, CodeBuildFailed)
}

func TestGoInputs(t *testing.T) {
	p := goProject(t, map[string]string{"x_test.go": okTest, "mod/go.mod": "module example.com/y\n\ngo 1.24\n", "mod/y_test.go": okTest})
	for _, in := range []goTestInput{
		{Packages: "-exec=./evil"}, {Packages: "../other"}, {Packages: "./a/../../b"}, {Packages: "/etc"}, {Packages: "all"}, {Packages: "example.com/x"}, {Packages: "./a;ls"},
		{Run: "("}, {Run: "a\nb"}, {Module: ".."}, {Module: "/tmp"}, {Module: "mod/../.."}, {Module: "mod/"},
	} {
		want(t, p.test(in), Blocked, CodeInvalidInput)
	}
	// A pattern that looks like a flag stays a pattern.
	want(t, p.test(goTestInput{Run: "-exec=x"}), Unknown, CodeNoTests)
	want(t, p.test(goTestInput{Module: "mod"}), Success, "")
	want(t, p.test(goTestInput{Module: "nope"}), Blocked, CodeModuleNotFound)
	outside := t.TempDir()
	p.putIn(outside, map[string]string{"go.mod": "module example.com/z\n\ngo 1.24\n", "z_test.go": okTest})
	if err := os.Symlink(outside, filepath.Join(p.root, "out")); err != nil {
		t.Fatal(err)
	}
	want(t, p.test(goTestInput{Module: "out"}), Blocked, CodeModuleNotFound)
	want(t, p.test(goTestInput{Head: strings.Repeat("a", 40)}), Blocked, CodeStaleSnapshot)
}

// What a call doesn't allow never starts, and a pack no person turned on
// doesn't either.
func TestGoPackPolicy(t *testing.T) {
	p := goProject(t, map[string]string{"x_test.go": "package x\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMark(t *testing.T) { os.WriteFile(os.Getenv(\"HOME\")+\"/ran\", nil, 0o644) }\n"})
	ran := func() bool { _, err := os.Stat(filepath.Join(p.home, "ran")); return err == nil }
	for _, allow := range [][]Capability{nil, {Test}, {Network}, {Build, Write}} {
		want(t, p.run("go.test", "{}", allow...), Denied, CodeCapabilityDenied)
	}
	want(t, p.run("go.build", "{}", Test, Network), Denied, CodeCapabilityDenied)

	if err := p.deps.DisablePack(GoPack); err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"go.test", "go.build", "go.vet"} {
		want(t, p.run(op, "{}", capabilities...), Blocked, CodePackNotEnabled)
	}
	if ran() {
		t.Fatal("a refused run ran")
	}
	p.enable()

	// The project's approval is its own: it is nobody else's, and a copy of
	// the file approves nothing.
	other := newProject(t, map[string]string{"go.mod": "module x\n", "x_test.go": okTest})
	other.env = p.env
	mine := p.deps.Packs.(*scripts.UserApprovals)
	theirs := &scripts.UserApprovals{DataDir: mine.DataDir, Project: other.root, File: PackLockFile}
	other.deps.Packs = theirs
	want(t, other.test(goTestInput{}), Blocked, CodePackNotEnabled)
	lock := func(u *scripts.UserApprovals) string {
		return filepath.Join(u.DataDir, "approvals", scripts.ProjectKey(u.Project), packOwner, PackLockFile)
	}
	b, err := os.ReadFile(lock(mine))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(lock(theirs)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lock(theirs), b, 0o600); err != nil {
		t.Fatal(err)
	}
	want(t, other.test(goTestInput{}), Blocked, CodePackNotEnabled)

	want(t, p.test(goTestInput{}), Success, "")
	if !ran() {
		t.Error("the marker test didn't run")
	}
}

// Another program under go's name isn't the one that was approved.
func TestGoPackOtherProgram(t *testing.T) {
	p := goProject(t, map[string]string{"x_test.go": okTest})
	fake := filepath.Join(t.TempDir(), "go")
	mark := filepath.Join(t.TempDir(), "ran")
	write := func(body string) {
		if err := os.WriteFile(fake, []byte("#!/bin/sh\ntouch "+mark+"\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write("exit 0\n")
	p.deps.LookPath = func(n string) (string, error) {
		if n == "go" {
			return fake, nil
		}
		return exec.LookPath(n)
	}
	want(t, p.test(goTestInput{}), Blocked, CodePackNotEnabled)
	if _, err := os.Stat(mark); err == nil {
		t.Error("it ran")
	}

	// Approved, it still can't turn garbage into a pass.
	ev := `echo '{"Action":"start","Package":"x"}'; echo '{"Action":"run","Package":"x","Test":"A"}'; `
	for name, tc := range map[string]struct {
		body string
		st   Status
		code string
	}{
		"broken":           {"exit 1\n", Blocked, CodeToolchain},
		"silent":           {"exit 0\n", Unknown, CodeNoTests},
		"not json":         {"[ $1 = env ] || echo ok\n", Unknown, CodeTestsIncomplete},
		"cut short":        {"[ $1 = env ] && exit 0\n" + ev + "\n", Unknown, CodeTestsIncomplete},
		"never started":    {"[ $1 = env ] && exit 0\n" + `echo '{"Action":"pass","Package":"x","Test":"A"}'` + "\n", Unknown, CodeTestsIncomplete},
		"endless line":     {"[ $1 = env ] && exit 0\nhead -c 3000000 /dev/zero | tr '\\0' x\n", Unknown, CodeTestsIncomplete},
		"old toolchain":    {"[ $1 = env ] && exit 0\necho 'go: go.mod requires go >= 1.99 (running go 1.24; GOTOOLCHAIN=local)' >&2; exit 1\n", Blocked, CodeToolchain},
		"fail with exit 0": {"[ $1 = env ] && exit 0\n" + ev + `echo '{"Action":"fail","Package":"x","Test":"A"}'; echo '{"Action":"pass","Package":"x"}'` + "\n", Unknown, CodeTestsIncomplete},
	} {
		t.Run(name, func(t *testing.T) {
			write(tc.body)
			p.enable()
			want(t, p.test(goTestInput{}), tc.st, tc.code)
		})
	}

	p.deps.LookPath = func(n string) (string, error) {
		if n == "go" {
			return "", errors.New("no go")
		}
		return exec.LookPath(n)
	}
	want(t, p.test(goTestInput{}), Blocked, CodeMissingDependency)
}

// The real go, held to the installed toolchain and the local cache.
func TestGoNoDownloads(t *testing.T) {
	p := goProject(t, map[string]string{"x_test.go": okTest})
	// The user's own go settings must not bring a program or a proxy in.
	evil := filepath.Join(t.TempDir(), "evil")
	mark := filepath.Join(t.TempDir(), "ran")
	if err := os.WriteFile(evil, []byte("#!/bin/sh\ntouch "+mark+"\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	p.env["GOFLAGS"] = "-toolexec=" + evil
	for _, dir := range []string{"Library/Application Support", ".config"} { // what `go env -w` writes
		p.putIn(p.home, map[string]string{dir + "/go/env": "GOFLAGS=-toolexec=" + evil + "\nGOPROXY=https://proxy.example.com\nGOTOOLCHAIN=auto\n"})
	}
	p.env["SECRET_TOKEN"] = "x"
	p.put(map[string]string{"x_test.go": "package x\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestEnv(t *testing.T) { if os.Getenv(\"SECRET_TOKEN\") != \"\" { t.Fatal() } }\n"})
	want(t, p.test(goTestInput{}), Success, "")
	if _, err := os.Stat(mark); err == nil {
		t.Error("go flags from outside applied")
	}

	p.put(map[string]string{"go.mod": "module example.com/x\n\ngo 1.999\n"})
	r := p.test(goTestInput{})
	want(t, r, Blocked, CodeToolchain)
	if !strings.Contains(r.Error.Message, "newer Go") {
		t.Errorf("tried to get a toolchain: %s", r.Error.Message)
	}
	want(t, p.run("go.build", "{}", Build), Blocked, CodeToolchain)

	p.put(map[string]string{
		"go.mod": "module example.com/x\n\ngo 1.24\n\nrequire example.com/not-there v1.0.0\n",
		"go.sum": "example.com/not-there v1.0.0 h1:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=\nexample.com/not-there v1.0.0/go.mod h1:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=\n",
		"x.go":   "package x\n\nimport _ \"example.com/not-there\"\n",
	})
	want(t, p.test(goTestInput{}), Blocked, CodeMissingDependency)
	want(t, p.run("go.build", "{}", Build), Blocked, CodeMissingDependency)
}

func TestGoTimeoutAndCancel(t *testing.T) {
	p := goProject(t, map[string]string{"x_test.go": okTest + "\nfunc TestSlow(t *testing.T) { select {} }\n"})
	want(t, p.test(goTestInput{Run: "TestOK"}), Success, "") // compiled now
	slow := strings.Replace(okTest, "{}", "{ time.Sleep(time.Minute) }", 1)
	p.put(map[string]string{"x_test.go": strings.Replace(slow, "\"testing\"", "(\n\t\"testing\"\n\t\"time\"\n)", 1)})
	for _, tc := range []struct {
		st   Status
		code string
		ctx  func() (context.Context, context.CancelFunc)
	}{
		{TimedOut, CodeTimedOut, func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), 4*time.Second)
		}},
		{Cancelled, CodeCancelled, func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(4*time.Second, cancel)
			return ctx, cancel
		}},
	} {
		ctx, cancel := tc.ctx()
		start := time.Now()
		r := p.runCtx(ctx, "go.test", "{}", Test, Network)
		cancel()
		want(t, r, tc.st, tc.code)
		if r.Counts == nil || r.Counts.Unfinished != 1 || r.ExitCode != nil {
			t.Errorf("%+v", r)
		}
		if time.Since(start) > 10*time.Second {
			t.Errorf("took %s to stop", time.Since(start))
		}
	}
}

// A task's tests run in its worktree, not in the project.
func TestGoTestTask(t *testing.T) {
	p := goProject(t, map[string]string{"x_test.go": okTest})
	dir := p.addTask(taskID)
	p.putIn(dir, map[string]string{"x_test.go": strings.Replace(okTest, "{}", "{ t.Fatal(\"in the task\") }", 1)})
	tip := p.commitIn(dir, "task")
	r := p.test(goTestInput{Task: taskID})
	want(t, r, Failed, CodeTestsFailed)
	if r.TaskID != taskID || r.Snapshot.Head != tip {
		t.Errorf("%+v", r)
	}
	if again := output[GoOutput](t, r).Rerun; again == nil || again.Task != taskID {
		t.Errorf("%+v", again)
	}
	want(t, p.test(goTestInput{}), Success, "")
	p.trees[taskID] = ""
	want(t, p.test(goTestInput{Task: taskID}), Blocked, CodeTaskNotLocal)
}

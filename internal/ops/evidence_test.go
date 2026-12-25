//go:build unix

package ops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/evidence"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// saving makes the project keep its runs, as the app does.
func (p *project) saving() *evidence.Store {
	s := &evidence.Store{Dir: filepath.Join(p.root, ".moons", "state"), Seal: &scripts.UserApprovals{DataDir: p.t.TempDir(), Project: p.root}}
	p.deps.Runs = s
	return s
}

// made keeps a run with the given result, as if its operation had just run on
// the project's files.
func (p *project) made(op string, input string, o Outcome) string {
	p.t.Helper()
	list, err := Builtin(p.deps)
	if err != nil {
		p.t.Fatal(err)
	}
	d := &Dispatcher{Runs: p.deps.Runs}
	res := Result{SchemaVersion: 1, Operation: op, RunID: newRunID(), Status: o.Status, Error: o.Err, TaskID: o.TaskID,
		Snapshot: o.Snapshot, Counts: o.Counts, Diagnostics: o.Diagnostics, Truncated: o.Truncated, Log: o.Log, Output: o.Output}
	for _, x := range list {
		if x.ID == op {
			res.Definition = x.Digest()
		}
	}
	if o.Snapshot == nil {
		now, no := p.deps.current(context.Background(), o.TaskID)
		if no != nil {
			p.t.Fatalf("%+v", no.Err)
		}
		res.Snapshot = now
	}
	d.keep(json.RawMessage(input), &res, "")
	if res.NotSaved != "" {
		p.t.Fatal(res.NotSaved)
	}
	return res.RunID
}

func (p *project) bundle(in bundleInput) (Result, BundleOutput) {
	p.t.Helper()
	r := p.run("report.bundle", in)
	if r.Output == nil {
		return r, BundleOutput{}
	}
	if n := len(r.Output.(json.RawMessage)); n > bundleBytes {
		p.t.Errorf("a bundle of %d bytes", n)
	}
	return r, output[BundleOutput](p.t, r)
}

func (b BundleOutput) codes() string {
	var out []string
	for _, x := range b.Blockers {
		out = append(out, x.Kind+":"+x.Code)
	}
	return strings.Join(out, " ")
}

func TestRunsAreSaved(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	r := p.run("git.summary", "{}")
	want(t, r, Success, "")
	if len(r.Artifacts) != 1 || r.Artifacts[0].ID != r.RunID || !r.Artifacts[0].Complete {
		t.Fatalf("%+v", r.Artifacts)
	}
	// Saving doesn't change the state the run is about.
	if again := p.run("git.summary", "{}"); again.Snapshot.Dirty || *again.Snapshot != *r.Snapshot {
		t.Errorf("%+v, then %+v", r.Snapshot, again.Snapshot)
	}
	got := p.run("run.read", readInput{Run: r.RunID})
	want(t, got, Success, "")
	out := output[ReadOutput](t, got)
	var saved Result
	if err := json.Unmarshal([]byte(out.Text), &saved); err != nil || saved.RunID != r.RunID || !out.Complete || out.Operation != "git.summary" {
		t.Errorf("%v %+v", err, out)
	}
	if got.Artifacts != nil {
		t.Error("reading a run was saved too")
	}
	want(t, p.run("run.read", readInput{Run: r.RunID, Log: true}), Blocked, CodeNoLog)
	want(t, p.run("run.read", readInput{Run: "op_000000000000"}), Blocked, CodeRunNotFound)
	for _, bad := range []string{"../../task", "op_1", "x"} {
		want(t, p.run("run.read", readInput{Run: bad}), Blocked, CodeInvalidInput)
	}

	// A refused run is kept as one; an unknown operation isn't.
	if r = p.run("git.diff", diffInput{Base: "nope"}); r.Status != Blocked || len(r.Artifacts) != 1 {
		t.Errorf("%+v", r)
	}
	if r = p.run("no.such", "{}"); r.Artifacts != nil {
		t.Errorf("%+v", r)
	}
}

type brokenStore struct{}

func (brokenStore) Put(string, evidence.Meta, []byte) error { return errors.New("disk full") }
func (brokenStore) Get(string) ([]byte, time.Time, error) {
	return nil, time.Time{}, evidence.ErrNotFound
}
func (brokenStore) Newest(int) ([]evidence.Entry, int, error)  { return nil, 0, errors.New("disk full") }
func (brokenStore) List() ([]evidence.Entry, error)            { return nil, nil }
func (brokenStore) Find(string, time.Duration) (string, error) { return "", nil }

func TestNotSaved(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.deps.Runs = brokenStore{}
	r := p.run("git.summary", "{}")
	want(t, r, Success, "")
	if r.Artifacts != nil || r.NotSaved != "disk full" {
		t.Errorf("%+v %q", r.Artifacts, r.NotSaved)
	}
	b, _ := p.bundle(bundleInput{Runs: r.RunID})
	want(t, b, Unknown, CodeEvidenceIncomplete)
}

func TestSavedRunsAreRedacted(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	s := p.saving()
	leak := "sk-ant-" + "api03-" + "Zk3Qw9Lr7Tn2Vb8Xc4Mj6Hp1Sd5Gf0Ya"
	id := p.made("go.test", `{"run":"`+leak+`"}`, Outcome{Status: Success, Output: map[string]any{leak: []any{leak, 1}}})
	b, err := os.ReadFile(filepath.Join(s.Dir, "runs", id+".json"))
	if err != nil || strings.Contains(string(b), leak) {
		t.Errorf("%v: the secret was saved", err)
	}
	want(t, p.run("run.read", readInput{Run: id}), Success, "")
}

// A long log comes back whole, and one that was cut says so.
func TestReadLog(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	text := strings.Repeat("a line of output\n", 10_000)
	id := p.made("go.test", "{}", Outcome{Status: Success, Log: &Log{Bytes: len(text), Text: text}})
	got, off := "", 0
	for {
		out := output[ReadOutput](t, p.run("run.read", readInput{Run: id, Log: true, Offset: off}))
		if got += out.Text; !out.Complete || out.Bytes != len(text) {
			t.Fatalf("%v %d", out.Complete, out.Bytes)
		}
		if off = out.NextOffset; off == 0 {
			break
		}
	}
	if got != text {
		t.Errorf("%d of %d bytes", len(got), len(text))
	}
	id = p.made("go.test", "{}", Outcome{Status: Success, Log: &Log{Text: "head … tail", Truncated: true}})
	r := p.run("run.read", readInput{Run: id, Log: true})
	if out := output[ReadOutput](t, r); out.Complete || !r.Truncated {
		t.Errorf("%+v", out)
	}
}

func TestBundle(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	s := p.saving()
	ok := Outcome{Status: Success, Counts: &Counts{Passed: 3}}
	test, vet := p.made("go.test", "{}", ok), p.made("go.vet", "{}", Outcome{Status: Success})
	sum := p.run("git.summary", "{}").RunID

	r, b := p.bundle(bundleInput{Runs: test + " " + vet + " " + sum, Require: "go.test go.vet"})
	want(t, r, Success, "")
	if !b.Complete || len(b.Runs) != 3 || b.TotalBlockers != 0 || b.Runs[0].Counts.Passed != 3 || r.Snapshot == nil || r.Artifacts != nil {
		t.Errorf("%+v", b)
	}

	diags := []Diagnostic{{Code: "test_failed", Test: "TestA", Message: "boom"}, {Code: "test_failed", Test: "TestB"}}
	bad := p.made("go.test", "{}", Outcome{Status: Failed, Err: &Error{Code: CodeTestsFailed}, Diagnostics: diags})
	elsewhere := Outcome{Status: Success, Snapshot: &Snapshot{Repository: "other"}}
	for _, tc := range []struct {
		name, runs, require string
		st                  Status
		codes               string
	}{
		{"a failure", vet + " " + bad, "", Failed, "failed:test_failed failed:test_failed"},
		{"a failure comes first", "op_000000000000 " + bad, "", Failed, "failed:test_failed failed:test_failed incomplete:run_not_found"},
		{"a failed run was still run", bad, "go.test", Failed, "failed:test_failed failed:test_failed"},
		{"not there", "op_000000000000", "", Unknown, "incomplete:run_not_found"},
		{"not run", vet, "go.test", Unknown, "incomplete:run_missing"},
		{"only a part", p.made("go.test", `{"run":"TestA"}`, ok), "go.test", Unknown, "incomplete:run_missing"},
		{"some packages", p.made("go.test", `{"packages":"./a"}`, ok), "go.test", Unknown, "incomplete:run_missing"},
		{"skips accepted", p.made("go.test", `{"allow_skips":true}`, ok), "go.test", Unknown, "incomplete:run_missing"},
		{"skipped tests", p.made("go.test", "{}", Outcome{Status: Unknown, Err: &Error{Code: CodeTestsSkipped}}), "", Unknown, "incomplete:tests_skipped"},
		{"timed out", p.made("go.test", "{}", Outcome{Status: TimedOut, Err: &Error{Code: CodeTimedOut}}), "", Unknown, "incomplete:timed_out"},
		{"refused", p.made("go.test", "{}", Outcome{Status: Denied, Err: &Error{Code: CodeCapabilityDenied}, Snapshot: nil}), "", Unknown, "incomplete:capability_denied"},
		{"refused before a snapshot", p.made("go.test", "{}", Outcome{Status: Blocked, Err: &Error{Code: CodePackNotEnabled}, Snapshot: &Snapshot{}}), "", Unknown, "incomplete:stale_snapshot"},
		{"cut result", p.made("go.test", "{}", Outcome{Status: Success, Truncated: true}), "", Unknown, "incomplete:evidence_cut"},
		{"cut log", p.made("go.test", "{}", Outcome{Status: Success, Log: &Log{Truncated: true}}), "", Unknown, "incomplete:evidence_cut"},
		{"another repository", p.made("go.test", "{}", elsewhere), "", Unknown, "incomplete:stale_snapshot"},
		{"an operation that is gone", p.made("go.lint", "{}", ok), "", Unknown, "incomplete:other_definition"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, b := p.bundle(bundleInput{Runs: tc.runs, Require: tc.require})
			if r.Status != tc.st || b.codes() != tc.codes || b.Complete != !strings.Contains(tc.codes, "incomplete") {
				t.Errorf("%s, complete %v, %q; want %s %q", r.Status, b.Complete, b.codes(), tc.st, tc.codes)
			}
		})
	}

	for name, in := range map[string]bundleInput{
		"no runs":     {Runs: " "},
		"a path":      {Runs: "../x"},
		"twice":       {Runs: vet + " " + vet},
		"too many":    {Runs: strings.Repeat(vet+" ", maxBundle+1)},
		"unknown":     {Runs: vet, Require: "go.nope"},
		"require own": {Runs: vet, Require: "run.read"},
	} {
		t.Run(name, func(t *testing.T) { want(t, p.run("report.bundle", in), Blocked, CodeInvalidInput) })
	}

	// Someone edits a failure into a success.
	f := filepath.Join(s.Dir, "runs", bad+".json")
	raw, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(strings.ReplaceAll(string(raw), `"failed"`, `"success"`)), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, b := p.bundle(bundleInput{Runs: bad}); r.Status != Unknown || b.codes() != "incomplete:run_invalid" {
		t.Errorf("%s %q", r.Status, b.codes())
	}

	// Too old to count.
	s.Now = func() time.Time { return time.Now().Add(evidence.MaxAge + time.Hour) }
	if r, b := p.bundle(bundleInput{Runs: vet}); r.Status != Unknown || b.codes() != "incomplete:run_expired" {
		t.Errorf("%s %q", r.Status, b.codes())
	}
	s.Now = nil

	// Any change of the files makes all of it old, the failure included.
	head := r.Snapshot.Head
	want(t, p.run("report.bundle", bundleInput{Runs: vet, Head: head}), Success, "")
	p.put(map[string]string{"a": "2\n"})
	if r, b := p.bundle(bundleInput{Runs: test + " " + vet}); r.Status != Unknown || b.codes() != "incomplete:stale_snapshot incomplete:stale_snapshot" {
		t.Errorf("%s %q", r.Status, b.codes())
	}
	p.commit("next")
	want(t, p.run("report.bundle", bundleInput{Runs: vet, Head: head}), Blocked, CodeStaleSnapshot)
}

// Overflow is said, never silent.
func TestBundleFits(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	var diags []Diagnostic
	for range maxDiags {
		diags = append(diags, Diagnostic{Code: "test_failed", Package: strings.Repeat("p", 100), Message: strings.Repeat("é<", 1000)})
	}
	var runs []string
	for range maxBundle {
		runs = append(runs, p.made("go.test", `{"run":"`+strings.Repeat("x", 250)+`"}`, Outcome{Status: Failed, Diagnostics: diags}))
	}
	start := time.Now()
	r, b := p.bundle(bundleInput{Runs: strings.Join(runs, " ")})
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("a full bundle took %v", d)
	}
	want(t, r, Failed, CodeChecksFailed)
	if !r.Truncated || b.TotalBlockers != maxBundle*maxDiags || len(b.Blockers) == 0 || len(b.Blockers) >= b.TotalBlockers || len(b.Runs) != maxBundle {
		t.Errorf("truncated %v, %d of %d blockers, %d runs", r.Truncated, len(b.Blockers), b.TotalBlockers, len(b.Runs))
	}
}

func TestBundleTask(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	dir := p.addTask(taskID)
	p.putIn(dir, map[string]string{"b": "b\n"})
	p.commitIn(dir, "work")
	in := `{"task":"` + taskID + `"}`
	run := p.run("git.summary", in).RunID
	want(t, p.run("report.bundle", bundleInput{Runs: run, Task: taskID}), Success, "")
	// It says nothing about the project or another task.
	if r, b := p.bundle(bundleInput{Runs: run}); r.Status != Unknown || b.codes() != "incomplete:other_scope" {
		t.Errorf("%s %q", r.Status, b.codes())
	}
	// The same commit, when the worktree is gone.
	p.git("worktree", "remove", "--force", dir)
	p.trees[taskID] = ""
	want(t, p.run("report.bundle", bundleInput{Runs: run, Task: taskID}), Success, "")
	want(t, p.run("report.bundle", bundleInput{Runs: run, Task: taskID2}), Blocked, CodeTaskNotFound)
}

// Outside git nothing ties a run to the files.
func TestBundleNoGit(t *testing.T) {
	p := newProject(t, nil)
	if err := os.RemoveAll(filepath.Join(p.root, ".git")); err != nil {
		t.Fatal(err)
	}
	p.saving()
	r := p.run("project.validate", "{}")
	b, out := p.bundle(bundleInput{Runs: r.RunID})
	if b.Status == Success || !strings.Contains(out.codes(), "incomplete:"+CodeNoSnapshot) {
		t.Errorf("%s %q", b.Status, out.codes())
	}
}

// Uncommitted files: the commit stays the same, and what was checked doesn't.
func TestBundleDirty(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	p.put(map[string]string{"a": "two\n"})
	run := p.made("go.vet", "{}", Outcome{Status: Success})
	r, b := p.bundle(bundleInput{Runs: run})
	want(t, r, Success, "")
	if !r.Snapshot.Dirty {
		t.Errorf("%+v %+v", r.Snapshot, b)
	}
	p.put(map[string]string{"a": "three\n"})
	if r, b := p.bundle(bundleInput{Runs: run}); r.Status != Unknown || b.codes() != "incomplete:stale_snapshot" {
		t.Errorf("%s %q", r.Status, b.codes())
	}
}

//go:build unix

package ops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// again runs op asking for reuse, and says whether it was reused.
func (p *project) again(op string, in any) (Result, bool) {
	p.t.Helper()
	p.reuse = true
	defer func() { p.reuse = false }()
	r := p.run(op, in)
	if r.Reuse == nil {
		p.t.Fatalf("no answer about reuse: %+v", r)
	}
	return r, r.Reuse.Hit
}

func TestReuse(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	first, hit := p.again("git.summary", "{}")
	if hit || first.Reuse.Why != "" {
		t.Fatalf("the first run was reused: %+v", first.Reuse)
	}
	second, hit := p.again("git.summary", "{}")
	if !hit || second.Reuse.From != first.RunID || second.RunID == first.RunID || string(mustJSON(second.Output)) != string(mustJSON(first.Output)) {
		t.Fatalf("%+v", second.Reuse)
	}
	// Without asking, it runs.
	if r := p.run("git.summary", "{}"); r.Reuse != nil {
		t.Errorf("%+v", r.Reuse)
	}
	// Another input is another key.
	if _, hit := p.again("git.summary", `{ }`); hit {
		t.Error("other input bytes were reused")
	}
	p.put(map[string]string{"b": "1\n"})
	p.commit("b")
	p.again("git.diff", diffInput{Base: first.Snapshot.Head, Path: "b"})
	if r, hit := p.again("git.diff", diffInput{Base: first.Snapshot.Head, Path: "a"}); hit {
		t.Errorf("another file's diff was reused: %+v", r.Reuse)
	}

	for name, change := range map[string]func(){
		"a commit":       func() { p.put(map[string]string{"a": "2\n"}); p.commit("next") },
		"another branch": func() { p.git("checkout", "-q", "-b", "other") },
		"git's settings": func() { p.git("config", "core.abbrev", "12") },
		"the attributes": func() { p.put(map[string]string{".git/info/attributes": "a -diff\n"}) },
		"the user's git": func() {
			if err := os.WriteFile(filepath.Join(p.home, ".gitconfig"), []byte("[diff]\n\tnoprefix = true\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			p.again("git.summary", "{}") // what there is now is saved
			if _, hit := p.again("git.summary", "{}"); !hit {
				t.Fatal("not reused before the change")
			}
			change()
			if r, hit := p.again("git.summary", "{}"); hit {
				t.Errorf("reused after %s: %+v", name, r.Reuse)
			}
		})
	}

	// Uncommitted files: never.
	p.put(map[string]string{"a": "dirty\n"})
	if r, hit := p.again("git.summary", "{}"); hit || !strings.Contains(r.Reuse.Why, "uncommitted") {
		t.Errorf("%+v", r.Reuse)
	}
	if r, hit := p.again("git.summary", "{}"); hit {
		t.Errorf("%+v", r.Reuse)
	}
}

func TestReuseDiff(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	p.git("checkout", "-q", "-b", "work")
	p.put(map[string]string{"a": "2\n"})
	p.commit("work")
	in := diffInput{Base: "main", Path: "a"}
	p.again("git.diff", in)
	if _, hit := p.again("git.diff", in); !hit {
		t.Fatal("not reused")
	}
	// main moves: the name is the same, the commit isn't.
	p.git("checkout", "-q", "main")
	p.put(map[string]string{"b": "b\n"})
	p.commit("main")
	p.git("checkout", "-q", "work")
	if _, hit := p.again("git.diff", in); hit {
		t.Error("reused after the base moved")
	}
}

// Only what is known not to depend on anything else is reused.
func TestReuseRefused(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	for _, op := range []string{"project.inventory", "project.validate", "plan.context"} {
		r, _ := p.again(op, "{}")
		r2, hit := p.again(op, "{}")
		if hit || r2.Reuse.Why == "" || r.Reuse.Hit {
			t.Errorf("%s: %+v", op, r2.Reuse)
		}
	}
	// A failure or a refusal is never kept for reuse.
	for _, in := range []diffInput{{Base: "nope"}, {Path: "not-changed"}} {
		for range 2 {
			if r, hit := p.again("git.diff", in); hit {
				t.Errorf("%+v", r.Reuse)
			}
		}
	}
	// No store, no reuse, and the run still answers.
	p.deps.Runs = nil
	if r, hit := p.again("git.summary", "{}"); hit || r.Status != Success {
		t.Errorf("%+v", r)
	}
}

// A changed definition is another operation: its old results don't count.
func TestReuseOtherDefinition(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	p.again("git.summary", "{}")
	if _, hit := p.again("git.summary", "{}"); !hit {
		t.Fatal("not reused")
	}
	list, err := Builtin(p.deps)
	if err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{ProjectID: "p", Runs: p.deps.Runs}
	for i := range list {
		if list[i].ID == "git.summary" {
			list[i].Limits.MaxOutputBytes++
		}
	}
	if err := d.Register(list...); err != nil {
		t.Fatal(err)
	}
	if r := d.Run(context.Background(), Request{Operation: "git.summary", Input: []byte("{}"), Allow: []Capability{Read}, Reuse: true}); r.Reuse.Hit {
		t.Errorf("reused across definitions: %+v", r.Reuse)
	}
}

func TestReuseIsNotEvidence(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	s := p.saving()
	first, _ := p.again("git.diff", "{}")
	second, hit := p.again("git.diff", "{}")
	if !hit {
		t.Fatal("not reused")
	}
	want(t, p.run("report.bundle", bundleInput{Runs: first.RunID, Require: "git.diff"}), Success, "")
	r, b := p.bundle(bundleInput{Runs: second.RunID, Require: "git.diff"})
	if r.Status != Unknown || b.codes() != "incomplete:reused_result incomplete:run_missing" {
		t.Errorf("%s %q", r.Status, b.codes())
	}
	// Too old to stand for a new run, and still evidence.
	s.Now = func() time.Time { return time.Now().Add(reuseAge + time.Minute) }
	if _, hit := p.again("git.diff", "{}"); hit {
		t.Error("an old result was reused")
	}
	s.Now = nil

	// An edited result is never reused.
	third, _ := p.again("git.summary", "{}")
	f := filepath.Join(s.Dir, "runs", third.RunID+".json")
	raw, err := os.ReadFile(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte(strings.Replace(string(raw), `"main"`, `"evil"`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, hit := p.again("git.summary", "{}"); hit {
		t.Errorf("an edited result was reused: %+v", r.Reuse)
	}
}

func TestReuseTask(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	dir := p.addTask(taskID)
	p.putIn(dir, map[string]string{"b": "b\n"})
	p.commitIn(dir, "work")
	in := summaryInput{Task: taskID}
	p.again("git.summary", in)
	if _, hit := p.again("git.summary", in); !hit {
		t.Fatal("not reused")
	}
	// The record changed, not the files.
	k := p.tasks[taskID]
	k.Status = "approved"
	p.tasks[taskID] = k
	if _, hit := p.again("git.summary", in); hit {
		t.Error("reused after the task's record changed")
	}
	// The project moved on: the task is now behind it.
	p.again("git.summary", in)
	p.put(map[string]string{"c": "c\n"})
	p.commit("project")
	if _, hit := p.again("git.summary", in); hit {
		t.Error("reused after the project's commit changed")
	}
}

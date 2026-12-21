package moonspec

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFlow(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

const flowHead = "apiVersion: moons/v1\nkind: workflow\nname: ship\n"

func TestLoadWorkflow(t *testing.T) {
	root := t.TempDir()
	writeFlow(t, WorkflowsDir(root), "ship.yaml", flowHead+`max_parallel: 2
steps:
  - id: test
    op: go.test
    input: {packages: ["./..."], count: 1}
    allow: [test, network]
  - id: fix
    task: moon-dev
    prompt: fix what failed
    needs: [test]
    retries: 1
  - id: ok
    gate: Ship it?
    needs: [fix]
    require: [test]
`)
	all, issues := LoadWorkflows(root)
	w := all["ship"]
	if len(issues) != 0 || w == nil {
		t.Fatalf("%v", issues)
	}
	if w.Parallel() != 2 || w.Steps[0].Kind() != "op" || w.Steps[1].Kind() != "task" || w.Steps[2].Kind() != "gate" {
		t.Errorf("%+v", w)
	}
	if in := string(w.Steps[0].InputJSON()); in != `{"count":1,"packages":["./..."]}` {
		t.Errorf("input %s", in)
	}
	if a := w.Ancestors("ok"); !a["test"] || !a["fix"] || a["ok"] {
		t.Errorf("ancestors %v", a)
	}
	if d := w.Digest(); d == "" || d != w.Digest() {
		t.Error("digest")
	}
	if none, issues := LoadWorkflows(t.TempDir()); len(none) != 0 || issues != nil {
		t.Error("no folder is no workflows")
	}
}

func TestWorkflowRefusals(t *testing.T) {
	for _, c := range []struct{ name, steps, want string }{
		{"cycle", "  - {id: a, op: git.diff, needs: [c]}\n  - {id: b, op: git.diff, needs: [a]}\n  - {id: c, op: git.diff, needs: [b]}\n", "go in a circle"},
		{"self", "  - {id: a, op: git.diff, needs: [a]}\n", "isn't another step"},
		{"unknown need", "  - {id: a, op: git.diff, needs: [zz]}\n", "isn't another step"},
		{"duplicate", "  - {id: a, op: git.diff}\n  - {id: a, op: git.summary}\n", "appears twice"},
		{"two kinds", "  - {id: a, op: git.diff, gate: \"ok?\"}\n", "exactly one of"},
		{"no kind", "  - {id: a}\n", "exactly one of"},
		{"task without prompt", "  - {id: a, task: moon-dev}\n", "needs a prompt"},
		{"input on a gate", "  - {id: a, gate: \"ok?\", input: {x: 1}}\n", "only for an op step"},
		{"require on an op", "  - {id: a, op: git.diff, require: [a]}\n", "only for a gate"},
		{"require not before", "  - {id: a, op: git.diff}\n  - {id: g, gate: \"ok?\", require: [a]}\n", "isn't an op step this gate needs"},
		{"require a task", "  - {id: a, task: moon-dev, prompt: p}\n  - {id: g, gate: \"ok?\", needs: [a], require: [a]}\n", "isn't an op step this gate needs"},
		{"retried gate", "  - {id: g, gate: \"ok?\", retries: 1}\n", "isn't retried"},
		{"too many retries", "  - {id: a, op: git.diff, retries: 9}\n", ""},
		{"bad capability", "  - {id: a, op: git.diff, allow: [root]}\n", ""},
		{"unknown field", "  - {id: a, op: git.diff, shell: rm -rf /}\n", ""},
		{"too parallel", "  - {id: a, op: git.diff}\nmax_parallel: 50\n", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := writeFlow(t, t.TempDir(), "ship.yaml", flowHead+"steps:\n"+c.steps)
			w, issues := LoadWorkflow(f)
			if w != nil || len(issues) == 0 || issues[0].Code != CodeWorkflowInvalid {
				t.Fatalf("accepted: %v", issues)
			}
			all := ""
			for _, i := range issues {
				all += i.Message + "\n"
			}
			if !strings.Contains(all, c.want) {
				t.Errorf("%s", all)
			}
		})
	}
	// Twenty-one steps is too many.
	var b strings.Builder
	for i := range 21 {
		b.WriteString("  - {id: s" + string(rune('a'+i)) + ", op: git.diff}\n")
	}
	if w, _ := LoadWorkflow(writeFlow(t, t.TempDir(), "ship.yaml", flowHead+"steps:\n"+b.String())); w != nil {
		t.Error("21 steps accepted")
	}
	// The file's name must be the workflow's.
	root := t.TempDir()
	writeFlow(t, WorkflowsDir(root), "other.yaml", flowHead+"steps:\n  - {id: a, op: git.diff}\n")
	if all, issues := LoadWorkflows(root); len(all) != 0 || len(issues) != 1 || !strings.Contains(issues[0].Message, "other.yaml") {
		t.Errorf("%v %v", all, issues)
	}
}

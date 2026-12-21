//go:build unix

package ops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/evidence"
)

func (p *project) manifest(since string) (Result, ManifestOutput) {
	p.t.Helper()
	r := p.run("context.manifest", manifestInput{Task: taskID, Since: since})
	if r.Output == nil {
		p.t.Fatalf("%+v %+v", r, r.Error)
	}
	return r, output[ManifestOutput](p.t, r)
}

func gapCodes(m ManifestOutput) string {
	var out []string
	for _, g := range m.Missing {
		out = append(out, g.Code+":"+g.Operation)
	}
	return strings.Join(out, " ")
}

func TestManifest(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n", ".moons/moons/dev/moon.yaml": moonYAML("dev", "role: worker\naccess: write\n")})
	p.saving()
	dir := p.addTask(taskID)
	k := p.tasks[taskID]
	k.Prompt = "fix the installer\x1b[31m"
	p.tasks[taskID] = k
	p.putIn(dir, map[string]string{"b": "b\n"})
	p.commitIn(dir, "work")

	r, m := p.manifest("")
	want(t, r, Unknown, CodeEvidenceIncomplete)
	if m.Task.Goal != "fix the installer" || !m.Task.GoalComplete || !m.Task.Worktree || m.Constraints.Role != "worker" || m.Constraints.Access != "write" ||
		m.Constraints.Digest == "" || m.TotalEvidence != 0 || gapCodes(m) != "run_missing:git.diff" || r.TaskID != taskID || r.Snapshot == nil {
		t.Fatalf("%+v %q", m, gapCodes(m))
	}

	// With a diff of the current files, nothing is missing.
	diff := p.run("git.diff", diffInput{Task: taskID}).RunID
	p.run("git.summary", "{}") // the project's, not the task's
	r, m = p.manifest("")
	want(t, r, Success, "")
	if m.TotalEvidence != 1 || m.Evidence[0].Run != diff || len(m.Missing) != 0 {
		t.Fatalf("%+v", m)
	}
	first := r.RunID

	// Rebuilt by another process from the records alone: the same manifest.
	p.deps.Runs = &evidence.Store{Dir: filepath.Join(p.root, ".moons", "state"), Seal: p.deps.Runs.(*evidence.Store).Seal}
	_, again := p.manifest("")
	if string(mustJSON(again)) != string(mustJSON(m)) {
		t.Errorf("%s\n%s", mustJSON(again), mustJSON(m))
	}
	r, m = p.manifest(first)
	if m.Delta == nil || !m.Delta.Unchanged {
		t.Fatalf("%+v", m.Delta)
	}

	// The task goes on: a commit, a new limit, a new goal.
	p.putIn(dir, map[string]string{"b": "c\n", "d": "d\n"})
	head := p.commitIn(dir, "more")
	p.put(map[string]string{".moons/moons/dev/moon.yaml": moonYAML("dev", "role: worker\naccess: read\n")})
	k.Prompt, k.Status = "fix the installer and its tests", "running"
	p.tasks[taskID] = k
	r, m = p.manifest(first)
	d := m.Delta
	if d == nil || d.Unchanged || d.HeadTo != head || d.TotalFiles != 2 || strings.Join(d.Files, " ") != "b d" || d.StatusFrom != "reported" ||
		!d.GoalChanged || !d.ConstraintsChanged || strings.Join(d.GoneEvidence, " ") != diff || len(d.NewEvidence) != 0 {
		t.Fatalf("%+v", d)
	}
	if gapCodes(m) != "run_missing:git.diff" || m.OlderRuns != 1 {
		t.Errorf("%q %d", gapCodes(m), m.OlderRuns)
	}
	second := r.RunID
	diff2 := p.run("git.diff", diffInput{Task: taskID}).RunID
	if _, m = p.manifest(second); strings.Join(m.Delta.NewEvidence, " ") != diff2 || m.Delta.HeadFrom != "" {
		t.Errorf("%+v", m.Delta)
	}

	// An earlier manifest that is gone, edited, or of something else gives no
	// delta, and says to use the whole one.
	if err := os.Remove(filepath.Join(p.root, ".moons", "state", "runs", first+".json")); err != nil {
		t.Fatal(err)
	}
	for since, code := range map[string]string{first: CodeRunNotFound, diff2: CodeOtherScope} {
		if _, m := p.manifest(since); m.Delta != nil || !strings.Contains(gapCodes(m), code) {
			t.Errorf("%s: %+v %q", since, m.Delta, gapCodes(m))
		}
	}
	want(t, p.run("context.manifest", manifestInput{Task: taskID, Since: "../x"}), Blocked, CodeInvalidInput)
	want(t, p.run("context.manifest", manifestInput{Task: taskID2}), Blocked, CodeTaskNotFound)
	want(t, p.run("context.manifest", "{}"), Blocked, CodeInvalidInput)
}

// A long goal is cut and said to be cut; a task without a worktree or a moon
// says what that leaves unknown.
func TestManifestGaps(t *testing.T) {
	p := newProject(t, map[string]string{"a": "1\n"})
	p.saving()
	dir := p.addTask(taskID)
	k := p.tasks[taskID]
	k.Prompt = strings.Repeat("goal ", 2000)
	p.tasks[taskID] = k
	p.git("worktree", "remove", "--force", dir)
	p.trees[taskID] = ""
	r, m := p.manifest("")
	want(t, r, Unknown, CodeEvidenceIncomplete)
	if m.Task.GoalComplete || m.Task.GoalBytes != 10000 || len(m.Task.Goal) > maxGoal+4 || !r.Truncated ||
		gapCodes(m) != "evidence_cut: task_not_local: moon_not_found: run_missing:git.diff" {
		t.Errorf("%q %+v", gapCodes(m), m.Task)
	}
}

func moonYAML(name, extra string) string {
	return "apiVersion: moons/v1\nname: " + name + "\nprovider: claude\n" + extra + "context:\n  max_tokens: 60000\n  compact_at: 0.8\ngoals:\n  purpose: Works on tasks.\n  tasks: [Fix things]\n"
}

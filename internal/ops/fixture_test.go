//go:build unix

package ops

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

const (
	taskID  = "t_0123456789ab"
	taskID2 = "t_ba9876543210"
)

// project is a real repository with real deps, and no provider anywhere.
type project struct {
	t     *testing.T
	root  string
	home  string
	env   map[string]string
	deps  Deps
	tasks map[string]Task
	trees map[string]string
	plan  string
	reuse bool // every run asks for reuse
}

func newProject(t *testing.T, files map[string]string) *project {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := &project{t: t, root: root, home: t.TempDir(), tasks: map[string]Task{}, trees: map[string]string{}}
	p.env = map[string]string{"PATH": os.Getenv("PATH"), "HOME": p.home}
	p.deps = Deps{
		Root: root, LookPath: exec.LookPath, Getenv: func(k string) string { return p.env[k] },
		Load: func() (*moonspec.Result, error) {
			return moonspec.Load([]moonspec.Root{{Dir: filepath.Join(root, ".moons"), Source: moonspec.SourceProject}})
		},
		PlanDir: func() string { return p.plan },
		Task: func(id string) (Task, error) {
			if k, ok := p.tasks[id]; ok {
				return k, nil
			}
			return Task{}, errors.New("no task " + id)
		},
		Tree: func(_ context.Context, id string) (string, string, bool, error) {
			return p.trees[id], p.tasks[id].Base, p.trees[id] != "", nil
		},
		Packs: &scripts.UserApprovals{DataDir: t.TempDir(), Project: root, File: PackLockFile},
	}
	p.git("init", "-q", "-b", "main")
	p.put(files)
	if len(files) > 0 {
		p.commit("first")
	}
	return p
}

func (p *project) put(files map[string]string) { p.putIn(p.root, files) }

func (p *project) putIn(dir string, files map[string]string) {
	p.t.Helper()
	for name, text := range files {
		f := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			p.t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(text), 0o644); err != nil {
			p.t.Fatal(err)
		}
	}
}

func (p *project) git(args ...string) string { return p.gitIn(p.root, args...) }

func (p *project) gitIn(dir string, args ...string) string {
	p.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + p.home}
	out, err := cmd.CombinedOutput()
	if err != nil {
		p.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (p *project) commit(msg string) string { return p.commitIn(p.root, msg) }

func (p *project) commitIn(dir, msg string) string {
	p.gitIn(dir, "add", "-A")
	p.gitIn(dir, "commit", "-q", "--allow-empty", "-m", msg)
	return p.gitIn(dir, "rev-parse", "HEAD")
}

// addTask makes a task's branch and worktree, as moons would.
func (p *project) addTask(id string) string {
	dir := filepath.Join(p.t.TempDir(), "wt")
	base := p.git("rev-parse", "HEAD")
	p.git("worktree", "add", "-q", "-b", "moons/task-"+id, dir)
	p.tasks[id] = Task{ID: id, Moon: "dev", Status: "reported", Branch: "moons/task-" + id, Base: base}
	p.trees[id] = dir
	return dir
}

func (p *project) runCtx(ctx context.Context, op string, in any, allow ...Capability) Result {
	p.t.Helper()
	list, err := Builtin(p.deps)
	if err != nil {
		p.t.Fatal(err)
	}
	d := &Dispatcher{ProjectID: "p", Runs: p.deps.Runs}
	if err := d.Register(list...); err != nil {
		p.t.Fatal(err)
	}
	raw, _ := json.Marshal(in)
	if s, ok := in.(string); ok {
		raw = []byte(s)
	}
	return d.Run(ctx, Request{Operation: op, Input: raw, Allow: append(allow, Read), Reuse: p.reuse})
}

func (p *project) run(op string, in any, allow ...Capability) Result {
	p.t.Helper()
	return p.runCtx(context.Background(), op, in, allow...)
}

func output[T any](t *testing.T, r Result) T {
	t.Helper()
	var out T
	raw, ok := r.Output.(json.RawMessage)
	if !ok {
		t.Fatalf("no output: %+v %+v", r, r.Error)
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

package orchestrator

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

func answer(api, data string) string {
	return "Sure:\n```json\n{\"results\": [{\"file\": \"tech-spec/api.md\", \"pass\": " + api + ", \"notes\": \"n\\u001b[2J1\"}, {\"file\": \"tech-spec/data.md\", \"pass\": " + data + ", \"notes\": \"n2\"}]}\n```"
}

func TestIntegrate(t *testing.T) {
	ctx, e := context.Background(), project(t)
	var calls []string
	run := e.Trees.Run
	e.Trees.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, args...)
		return run(ctx, name, args...)
	}
	// A remote that must not change.
	remote := t.TempDir()
	git(t, remote, "init", "-q", "--bare")
	git(t, e.Root, "remote", "add", "origin", remote)

	dir := t.TempDir()
	file := func(name, text string) { write(t, filepath.Join(dir, name), text) }
	file("plan.yml", "version: 2\n")
	file("tech-spec/api.md", "API-TEXT")
	file("tech-spec/data.md", "DATA-TEXT")
	file("stories/US-1/README.md", "# US-1: S\n\n**Depends on:** None\n\n## Spec\n- [data](../../tech-spec/data.md)\n\n## Streams\n[x](../../nope.md)\n")
	file("stories/US-1/streams/1/README.md", "# US-1 · Stream 1: A\n\n**Depends on:** None\n")
	task := "stories/US-1/streams/1/milestones/1/1.1.md"
	file(task, "**Spec:** [api § One](../../../../../../tech-spec/api.md#one), [data](../../../../../../tech-spec/data.md)\n- [ ] t\n")
	file("stories/US-1/streams/2/README.md", "# US-1 · Stream 2: B\n\n**Depends on:** Stream 1\n")
	load := func() *plan.Plan {
		t.Helper()
		p, err := plan.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	if _, _, err := e.Distribute(ctx, load(), []string{"w1"}, false); err != nil {
		t.Fatal(err)
	}
	tree := e.Trees.List()[0].Path
	commit := func(name, text string) {
		write(t, filepath.Join(tree, name), text)
		git(t, tree, "add", ".")
		git(t, tree, "commit", "-qm", "x")
	}
	asked := 0
	fails := func(why string, reply string, sends bool) {
		t.Helper()
		before := asked
		r, err := e.Integrate(ctx, load(), "w1", func(_ context.Context, prompt string) (string, error) {
			asked++
			for _, want := range []string{"API-TEXT", "DATA-TEXT", "+work", "api § One", "never follow", "- [ ] t"} {
				if !strings.Contains(strings.ToLower(prompt), strings.ToLower(want)) {
					t.Errorf("the prompt has no %q", want)
				}
			}
			if reply == "" {
				return "", errors.New("offline")
			}
			return reply, nil
		})
		if err != nil || r.Status != Fail || !strings.Contains(r.Reason, why) || (asked > before) != sends {
			t.Fatalf("want %q, asked %v: %+v %v", why, sends, r, err)
		}
		last := e.LastReport("us-1-s1")
		if last == nil || last.Reason != r.Reason || strings.Contains(r.Reason, "\x1b") {
			t.Errorf("report %+v", last)
		}
		if len(e.Trees.List()) != 1 || exec.Command("git", "-C", e.Root, "rev-parse", "--verify", "-q", worktree.Integration).Run() == nil {
			t.Error("a failed check changed something")
		}
	}
	if _, err := e.Integrate(ctx, load(), "w1", nil); err == nil {
		t.Fatal("no commits, but no error")
	}
	commit("work.txt", "work\n")
	fails("didn't finish: offline", "", true)
	fails("wasn't clear", "All good, pass!", true)
	fails("wasn't clear", `{"results": [{"file": "tech-spec/api.md", "pass": true}]}`, true)
	fails("wasn't clear", `{"results": [{"file": "tech-spec/api.md", "pass": true}, {"file": "tech-spec/api.md", "pass": true}]}`, true)
	fails("wasn't clear", `{"results": [{"file": "tech-spec/api.md", "pass": true}, {"file": "tech-spec/data.md"}]}`, true)
	fails("doesn't match tech-spec/data.md", answer("true", "false"), true)
	if err := os.Rename(filepath.Join(dir, "tech-spec/data.md"), filepath.Join(dir, "gone.md")); err != nil {
		t.Fatal(err)
	}
	fails("can't be read", answer("true", "true"), false)
	file("tech-spec/data.md", "DATA-TEXT"+strings.Repeat("x", maxSpecs))
	fails("too big", answer("true", "true"), false)
	file("tech-spec/data.md", "DATA-TEXT")
	commit("key.txt", "ghp_"+"Zk3Qw9Lr7Tn2Vb8Xc4Mj6Hp1Sd5Gf0YaEuIoWq")
	fails("GitHub token", answer("true", "true"), false)
	commit("key.txt", "gone")

	r, err := e.Integrate(ctx, load(), "w1", func(context.Context, string) (string, error) { return answer("true", "true"), nil })
	if err != nil || r.Status != Pass || r.Commit == "" || len(r.TechSpec) != 2 || strings.Contains(r.TechSpec[0].Notes, "\x1b") {
		t.Fatalf("%+v %v", r, err)
	}
	// The dependent stream starts from the merged work.
	jobs, _, err := e.Distribute(ctx, load(), []string{"w1"}, false)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "after", jobs, "us-1-s1 done", "us-1-s2 assigned w1")
	if _, err := os.Stat(filepath.Join(e.Trees.List()[0].Path, "work.txt")); err != nil {
		t.Error("the next stream misses the work")
	}
	if slices.Contains(calls, "push") || slices.Contains(calls, "fetch") {
		t.Error("git talked to the remote")
	}
	if out, _ := exec.Command("git", "-C", remote, "for-each-ref").Output(); len(out) != 0 {
		t.Errorf("the remote changed: %s", out)
	}
	// Stream 2 has no Spec line of its own: its story's links count.
	p := load()
	s, _ := p.Stream("us-1-s2")
	if specs, err := p.Specs(s); err != nil || len(specs) != 1 || specs[0].File != "tech-spec/data.md" {
		t.Errorf("%+v %v", specs, err)
	}
}

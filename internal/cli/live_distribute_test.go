//go:build live

// Live check of US-47 with the user's own claude login: one stream of a
// tiny plan starts as a task, writes its file, reports, and is merged; the
// stream is then done. It spends a little subscription usage, so it only
// runs with:
//
//	go test -tags live -run TestLiveDistribute -v ./internal/cli
package cli

import (
	"bytes"
	"context"
	"log/slog"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/claudecli"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

func TestLiveDistribute(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "moons")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/moons").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: exec.LookPath, Run: SystemRunner}
	head := "apiVersion: moons/v1\nprovider: claude\nmodel: haiku\ncontext:\n  max_tokens: 60000\n"
	put(t, filepath.Join(env.Cwd, ".moons"), map[string]string{
		"moons/lead/moon.yaml": "name: moon-lead\nrole: orchestrator\n" + head + "goals:\n  purpose: Plans the work.\n  tasks: [plan]\n",
		"moons/dev/moon.yaml":  "name: moon-dev\nrole: worker\naccess: write\n" + head + "goals:\n  purpose: Writes small files.\n  tasks: [write files]\n",
	})
	put(t, env.Cwd, map[string]string{
		"README.md":                                        "a test project\n",
		".plan/plan.yml":                                   "version: 2\n",
		".plan/stories/US-1/README.md":                     "# US-1: Greeting\n\n**Depends on:** None\n",
		".plan/stories/US-1/streams/1/README.md":           "# US-1 · Stream 1: Hello file\n\n**Depends on:** None\n",
		".plan/stories/US-1/streams/1/milestones/1/1.1.md": "- [ ] Create hello.txt at the root whose only line is: hello\n",
	})
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-qm", "start"}} {
		if o, err := exec.Command("git", append([]string{"-C", env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, o)
		}
	}
	var out bytes.Buffer
	drv := &claudecli.Driver{LookPath: exec.LookPath, PermCommand: []string{bin, "permission-mcp"}}
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{drv}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	go func() {
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	for _, m := range s.Moons() {
		go func() {
			for range m.Events() {
			}
		}()
	}
	d := s.Delegator()
	text, err := d.(tui.Distributor).Distribute(context.Background(), false)
	t.Logf("distribute: %s", text)
	if err != nil || !strings.Contains(text, "moon-dev started on stream us-1-s1") {
		t.Fatalf("%v", err)
	}
	timeout := time.After(5 * time.Minute)
	for merged := false; !merged; {
		select {
		case u := <-d.Updates():
			if u.Task != nil {
				go func() {
					for e := range u.Task.Events() {
						if e.Kind == moon.EventPermission {
							e.Perm.Reply(true)
						}
					}
				}()
			}
			if u.Report != nil {
				t.Logf("task %s: %s %s", u.ID, u.Status, strings.TrimSpace(u.Report.Reply))
			}
			if u.Pending {
				if _, err := d.Approve(context.Background(), u.ID, u.Facts.Commit, ""); err != nil {
					t.Fatal(err)
				}
				merged = true
			}
		case <-timeout:
			t.Fatal("the stream's task didn't report a change to merge")
		}
	}
	if b, err := exec.Command("git", "-C", env.Cwd, "ls-files").Output(); err != nil || !strings.Contains(string(b), "hello.txt") {
		t.Errorf("merged files %s %v", b, err)
	}
	// The stream is done once its task is approved.
	for i := 0; i < 100; i++ {
		if text, _ = d.(tui.Distributor).Distribute(context.Background(), true); strings.Contains(text, "nothing was assigned") {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !strings.Contains(text, "nothing was assigned") {
		t.Errorf("after merge: %s", text)
	}
}

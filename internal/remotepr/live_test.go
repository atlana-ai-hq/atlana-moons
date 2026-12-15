//go:build live

package remotepr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// TestLivePR opens a real PR and merges it on green (US-35), on the
// throwaway GitHub repository MOONS_LIVE_PR_REPO (owner/name): its main
// needs a workflow that runs on pull_request. It uses your own gh login
// and git credentials; HOME stays real.
func TestLivePR(t *testing.T) {
	repo := os.Getenv("MOONS_LIVE_PR_REPO")
	if repo == "" {
		t.Skip("set MOONS_LIVE_PR_REPO to a throwaway owner/name")
	}
	work := filepath.Join(t.TempDir(), "work")
	if out, err := exec.Command("gh", "repo", "clone", repo, work).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	git(t, work, "checkout", "-q", "-b", "feature", "--track", "origin/main")
	if err := os.WriteFile(filepath.Join(work, "hello.txt"), []byte(time.Now().String()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "add", ".")
	git(t, work, "commit", "-qm", "Merge task t_live")
	commit := git(t, work, "rev-parse", "HEAD")
	id := "t_" + strings.Repeat("0", 6) + commit[:6]
	c := &chat{}
	state := filepath.Join(t.TempDir(), "state")
	pub := New(Config{Root: work, Remote: moonspec.Remote{PR: true, Merge: moonspec.MergeOnGreen, Base: "main", Wait: "15m"},
		Run: func(ctx context.Context, name string, args ...string) ([]byte, error) {
			return exec.CommandContext(ctx, name, args...).Output()
		},
		LookPath: exec.LookPath, Log: approve.New(state, time.Now), Tell: c.tell, Poll: 10 * time.Second})
	defer pub.Stop()
	url, err := pub.Publish(context.Background(), Work{ID: id, TaskID: id, Title: "moons live PR test", Body: "Opened by TestLivePR.", Commit: commit, Into: "feature"})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("opened %s", url)
	for deadline := time.Now().Add(15 * time.Minute); time.Now().Before(deadline); time.Sleep(5 * time.Second) {
		c.mu.Lock()
		got := strings.Join(c.text, "\n")
		c.mu.Unlock()
		if strings.Contains(got, "merged ") {
			t.Log(got)
			if k := kinds(t, state); k != "push,pr,pr_merge" {
				t.Errorf("log %s", k)
			}
			return
		}
		if strings.Contains(got, "not merging") {
			t.Fatal(got)
		}
	}
	t.Fatal("not merged in 15 minutes")
}

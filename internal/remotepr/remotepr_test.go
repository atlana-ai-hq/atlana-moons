package remotepr

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// project is a checkout on branch feature, whose upstream is origin/develop,
// with one merge commit to publish. origin's URL is rewritten for gh.
type project struct {
	work, bare, commit string
}

func newProject(t *testing.T) project {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GIT_AUTHOR_NAME", "GIT_COMMITTER_NAME"} {
		t.Setenv(k, "t")
	}
	for _, k := range []string{"GIT_AUTHOR_EMAIL", "GIT_COMMITTER_EMAIL"} {
		t.Setenv(k, "t@example.com")
	}
	bare := filepath.Join(t.TempDir(), "origin.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "develop", bare).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	work := t.TempDir()
	git(t, work, "init", "-q", "-b", "develop")
	if err := os.WriteFile(filepath.Join(work, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "add", ".")
	git(t, work, "commit", "-qm", "first")
	git(t, work, "remote", "add", "origin", bare)
	git(t, work, "push", "-q", "-u", "origin", "develop")
	git(t, work, "checkout", "-q", "-b", "feature", "--track", "origin/develop")
	if err := os.WriteFile(filepath.Join(work, "b.txt"), []byte("two\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, work, "add", ".")
	git(t, work, "commit", "-qm", "Merge task t_0123456789ab")
	return project{work: work, bare: bare, commit: git(t, work, "rev-parse", "HEAD")}
}

// gh is a fake gh: it records calls and answers pr view with views, in
// order (the last one repeats).
type gh struct {
	mu       sync.Mutex
	calls    []string
	loggedIn bool
	views    []string
	mergeErr error
	list     string // what pr list answers
}

func (g *gh) run(t *testing.T) func(ctx context.Context, name string, args ...string) ([]byte, error) {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "git" {
			if len(args) > 3 && args[2] == "remote" && args[3] == "get-url" {
				return []byte("git@github.com:acme/widgets.git\n"), nil
			}
			return exec.CommandContext(ctx, name, args...).Output()
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		g.calls = append(g.calls, strings.Join(args, " "))
		switch args[0] + " " + args[1] {
		case "auth status":
			if !g.loggedIn {
				return nil, errors.New("exit status 1")
			}
		case "pr create":
			return []byte("https://github.com/acme/widgets/pull/7\n"), nil
		case "pr view":
			v := g.views[0]
			if len(g.views) > 1 {
				g.views = g.views[1:]
			}
			return []byte(v), nil
		case "pr merge":
			return nil, g.mergeErr
		case "pr list":
			return []byte(g.list), nil
		}
		return nil, nil
	}
}

func (g *gh) called(prefix string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, c := range g.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

type chat struct {
	mu   sync.Mutex
	text []string
}

func (c *chat) tell(_ Work, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.text = append(c.text, text)
}

func (c *chat) wait(t *testing.T, want string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		c.mu.Lock()
		got := strings.Join(c.text, "\n")
		c.mu.Unlock()
		if strings.Contains(got, want) {
			return
		}
	}
	t.Fatalf("chat never said %q: %v", want, c.text)
}

func publisher(t *testing.T, p project, g *gh, r moonspec.Remote) (*Publisher, *chat, string) {
	state := filepath.Join(p.work, ".moons", "state")
	c := &chat{}
	pub := New(Config{Root: p.work, Remote: r, Run: g.run(t),
		LookPath: func(string) (string, error) { return "/usr/bin/gh", nil },
		Log:      approve.New(state, time.Now), Tell: c.tell, Poll: 5 * time.Millisecond})
	t.Cleanup(pub.Stop)
	return pub, c, state
}

func work(p project) Work {
	return Work{ID: "t_0123456789ab", TaskID: "t_0123456789ab", Chat: "moon-a", Title: "add b", Body: "report", Commit: p.commit, Into: "feature"}
}

func kinds(t *testing.T, state string) string {
	t.Helper()
	recs, err := approve.Log(state)
	if err != nil {
		t.Fatal(err)
	}
	var k []string
	for _, r := range recs {
		if r.By != approve.ByAuto {
			t.Errorf("%s by %s", r.Kind, r.By)
		}
		k = append(k, string(r.Kind))
	}
	return strings.Join(k, ",")
}

const green = `{"state":"OPEN","headRefOid":"%s","mergeable":"MERGEABLE","reviewDecision":"","reviewRequests":[],"statusCheckRollup":[{"name":"test","status":"COMPLETED","conclusion":"SUCCESS"},{"context":"ci","state":"SUCCESS"}]}`

func view(format, head string) string { return strings.Replace(format, "%s", head, 1) }

// The work is pushed as moons/pr-<id> into the upstream's branch, and the
// PR opened against it; nothing else moves on the remote.
func TestPublishOpensPR(t *testing.T) {
	p := newProject(t)
	g := &gh{loggedIn: true}
	pub, _, state := publisher(t, p, g, moonspec.Remote{PR: true})
	url, err := pub.Publish(context.Background(), work(p))
	if err != nil || url != "https://github.com/acme/widgets/pull/7" {
		t.Fatalf("%q %v", url, err)
	}
	if got := git(t, p.bare, "rev-parse", "refs/heads/moons/pr-t_0123456789ab"); got != p.commit {
		t.Errorf("branch at %s", got)
	}
	if refs := git(t, p.bare, "for-each-ref", "--format=%(refname)"); refs != "refs/heads/develop\nrefs/heads/moons/pr-t_0123456789ab" {
		t.Errorf("refs %s", refs)
	}
	if !g.called("pr create --repo github.com/acme/widgets --base develop --head moons/pr-t_0123456789ab --title add b") {
		t.Errorf("calls %v", g.calls)
	}
	if g.called("pr merge") || g.called("pr view") {
		t.Error("merged without merge: on_green")
	}
	if k := kinds(t, state); k != "push,pr" {
		t.Errorf("log %s", k)
	}
	// Once per id.
	if url, err := pub.Publish(context.Background(), work(p)); url != "" || err != nil {
		t.Errorf("again: %q %v", url, err)
	}
}

// What stops a PR before anything is pushed.
func TestPublishRefuses(t *testing.T) {
	for _, c := range []struct {
		name, code string
		setup      func(t *testing.T, p project, g *gh, w *Work, pub *Publisher)
	}{
		{"gh missing", CodeGHMissing, func(_ *testing.T, _ project, _ *gh, _ *Work, pub *Publisher) {
			pub.cfg.LookPath = func(string) (string, error) { return "", errors.New("not found") }
		}},
		{"not logged in", CodeGHNotLoggedIn, func(_ *testing.T, _ project, g *gh, _ *Work, _ *Publisher) { g.loggedIn = false }},
		{"on the base", CodePushFailed, func(_ *testing.T, _ project, _ *gh, w *Work, _ *Publisher) { w.Into = "develop" }},
		{"branch exists", CodeBranchExists, func(t *testing.T, p project, _ *gh, _ *Work, _ *Publisher) {
			git(t, p.work, "push", "-q", "origin", "develop:refs/heads/moons/pr-t_0123456789ab")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newProject(t)
			g := &gh{loggedIn: true}
			pub, _, _ := publisher(t, p, g, moonspec.Remote{PR: true})
			w := work(p)
			c.setup(t, p, g, &w, pub)
			before := git(t, p.bare, "for-each-ref", "--format=%(refname) %(objectname)")
			_, err := pub.Publish(context.Background(), w)
			var e *Error
			if !errors.As(err, &e) || e.Code != c.code {
				t.Fatalf("err %v", err)
			}
			if after := git(t, p.bare, "for-each-ref", "--format=%(refname) %(objectname)"); after != before {
				t.Errorf("the remote changed:\n%s", after)
			}
			if g.called("pr create") {
				t.Error("opened a PR")
			}
		})
	}
}

// /remote off: nothing is pushed.
func TestPublishOff(t *testing.T) {
	p := newProject(t)
	g := &gh{loggedIn: true}
	pub, _, _ := publisher(t, p, g, moonspec.Remote{PR: true})
	pub.SetOff(true)
	if url, err := pub.Publish(context.Background(), work(p)); url != "" || err != nil {
		t.Fatalf("%q %v", url, err)
	}
	if len(g.calls) != 0 {
		t.Errorf("calls %v", g.calls)
	}
}

// Merge on green: it waits for pending checks, then merges at the commit
// it pushed.
func TestMergeOnGreen(t *testing.T) {
	p := newProject(t)
	pending := `{"state":"OPEN","headRefOid":"%s","mergeable":"MERGEABLE","reviewRequests":[],"statusCheckRollup":[{"name":"test","status":"IN_PROGRESS"}]}`
	g := &gh{loggedIn: true, views: []string{view(pending, p.commit), view(pending, p.commit), view(green, p.commit)}}
	pub, c, state := publisher(t, p, g, moonspec.Remote{PR: true, Merge: moonspec.MergeOnGreen})
	if _, err := pub.Publish(context.Background(), work(p)); err != nil {
		t.Fatal(err)
	}
	c.wait(t, "merged https://github.com/acme/widgets/pull/7")
	if !g.called("pr merge https://github.com/acme/widgets/pull/7 --merge --match-head-commit " + p.commit) {
		t.Errorf("calls %v", g.calls)
	}
	if k := kinds(t, state); k != "push,pr,pr_merge" {
		t.Errorf("log %s", k)
	}
}

// What never merges.
func TestMergeStops(t *testing.T) {
	for _, c := range []struct {
		name, view, want string
		wait             string
	}{
		{"red check", `{"state":"OPEN","headRefOid":"%s","mergeable":"MERGEABLE","statusCheckRollup":[{"name":"test","status":"COMPLETED","conclusion":"FAILURE"}]}`, "check test is failure", ""},
		{"red status", `{"state":"OPEN","headRefOid":"%s","mergeable":"MERGEABLE","statusCheckRollup":[{"context":"ci","state":"ERROR"}]}`, "check ci is error", ""},
		{"changes requested", `{"state":"OPEN","headRefOid":"%s","mergeable":"MERGEABLE","reviewDecision":"CHANGES_REQUESTED","statusCheckRollup":[{"name":"test","status":"COMPLETED","conclusion":"SUCCESS"}]}`, "asked for changes", ""},
		{"head moved", `{"state":"OPEN","headRefOid":"ffffffffffffffffffffffffffffffffffffffff","mergeable":"MERGEABLE","statusCheckRollup":[]}`, "branch moved", ""},
		{"review pending", `{"state":"OPEN","headRefOid":"%s","mergeable":"MERGEABLE","reviewRequests":[{"login":"ana"}],"statusCheckRollup":[{"name":"test","status":"COMPLETED","conclusion":"SUCCESS"}]}`, CodeWaitExpired, "60ms"},
		{"no checks", `{"state":"OPEN","headRefOid":"%s","mergeable":"MERGEABLE","statusCheckRollup":[]}`, CodeWaitExpired, "60ms"},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newProject(t)
			g := &gh{loggedIn: true, views: []string{view(c.view, p.commit)}}
			pub, ch, state := publisher(t, p, g, moonspec.Remote{PR: true, Merge: moonspec.MergeOnGreen, Wait: c.wait})
			if _, err := pub.Publish(context.Background(), work(p)); err != nil {
				t.Fatal(err)
			}
			ch.wait(t, c.want)
			if g.called("pr merge") {
				t.Error("merged")
			}
			if k := kinds(t, state); k != "push,pr,pr_stop" {
				t.Errorf("log %s", k)
			}
		})
	}
}

// /remote off while a PR waits stops the wait at once.
func TestRemoteOffWhileWaiting(t *testing.T) {
	p := newProject(t)
	pending := `{"state":"OPEN","headRefOid":"%s","mergeable":"MERGEABLE","statusCheckRollup":[{"name":"test","status":"QUEUED"}]}`
	g := &gh{loggedIn: true, views: []string{view(pending, p.commit)}}
	pub, c, _ := publisher(t, p, g, moonspec.Remote{PR: true, Merge: moonspec.MergeOnGreen})
	if _, err := pub.Publish(context.Background(), work(p)); err != nil {
		t.Fatal(err)
	}
	time.Sleep(30 * time.Millisecond)
	pub.SetOff(true)
	c.wait(t, "/remote off")
	if g.called("pr merge") {
		t.Error("merged")
	}
}

// Ecosystem US-2: moons stopped after pushing the branch. The same commit
// on the branch is ours: its PR is found or opened, never a second one.
func TestPublishAfterAStop(t *testing.T) {
	for _, c := range []struct {
		name, list, url string
		created         bool
	}{
		{"no PR yet", "", "https://github.com/acme/widgets/pull/7", true},
		{"PR open", "https://github.com/acme/widgets/pull/5\n", "https://github.com/acme/widgets/pull/5", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := newProject(t)
			g := &gh{loggedIn: true, list: c.list}
			pub, _, state := publisher(t, p, g, moonspec.Remote{PR: true})
			git(t, p.work, "push", "-q", "origin", p.commit+":refs/heads/moons/pr-t_0123456789ab")
			before := git(t, p.bare, "for-each-ref", "--format=%(refname) %(objectname)")
			url, err := pub.Publish(context.Background(), work(p))
			if err != nil || url != c.url {
				t.Fatalf("%q %v", url, err)
			}
			if g.called("pr create") != c.created {
				t.Errorf("calls %v", g.calls)
			}
			if after := git(t, p.bare, "for-each-ref", "--format=%(refname) %(objectname)"); after != before {
				t.Errorf("pushed again:\n%s", after)
			}
			if k := kinds(t, state); k != "pr" {
				t.Errorf("log %s", k)
			}
		})
	}
}

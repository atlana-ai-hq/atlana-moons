// Package remotepr sends approved work out as a pull request (US-35): it
// pushes moons/pr-<id> at the local merge commit, opens a PR with the gh
// CLI, and, when moons.yaml says merge: on_green, merges it on the host
// once every check passed and no person's review is pending.
//
// Only the git and gh CLIs are run. No gh credential or config is read:
// `gh auth status` is used for its exit code only. Nothing is pushed but
// moons/pr-<id>, never with force, never to the base branch.
package remotepr

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// Error codes (tech spec: remote-pr § Errors).
const (
	CodeBranchExists  = "pr_branch_exists"
	CodeGHMissing     = "gh_missing"
	CodeGHNotLoggedIn = "gh_not_logged_in"
	CodePushFailed    = "push_failed"
	CodePRFailed      = "pr_failed"
	CodeMergeRefused  = "merge_refused"
	CodeWaitExpired   = "wait_expired"
)

// Error is a failure with a stable code. None undoes the local merge.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Config builds a Publisher.
type Config struct {
	Root   string // the project folder
	Remote moonspec.Remote
	// Run runs git and gh, as cli.Env's runner.
	Run      func(ctx context.Context, name string, args ...string) ([]byte, error)
	LookPath func(string) (string, error)
	Log      *approve.Queue // approvals.jsonl
	// Tell shows text in the chat that delegated w.
	Tell func(w Work, text string)
	Now  func() time.Time
	Poll time.Duration // between looks at a PR; default 30s
}

// Work is approved work merged locally.
type Work struct {
	ID     string // the task or goal id: the branch is moons/pr-<ID>
	TaskID string
	GoalID string
	Chat   string
	Title  string
	Body   string
	Commit string // the local merge commit
	Into   string // the branch it was merged into
}

// Publisher opens and merges PRs for one project.
type Publisher struct {
	cfg  Config
	off  atomic.Bool
	mu   sync.Mutex
	open map[string]context.CancelFunc // PRs being watched, by URL
	done map[string]bool               // ids published in this run
}

// New returns a publisher; nil when remote: doesn't ask for PRs.
func New(cfg Config) *Publisher {
	if !cfg.Remote.PR {
		return nil
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Poll == 0 {
		cfg.Poll = 30 * time.Second
	}
	return &Publisher{cfg: cfg, open: map[string]context.CancelFunc{}, done: map[string]bool{}}
}

// SetOff stops (true) or lets go on (false) every push, PR and merge for
// this run. Off stops the PRs being watched at once.
func (p *Publisher) SetOff(off bool) {
	p.off.Store(off)
	if !off {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, stop := range p.open {
		stop()
	}
}

// Off reports whether /remote off is on.
func (p *Publisher) Off() bool { return p.off.Load() }

// Status says what remote: does now, for /remote.
func (p *Publisher) Status() string {
	p.mu.Lock()
	n := len(p.open)
	p.mu.Unlock()
	merge := i18n.T("merge on the host: off")
	if p.cfg.Remote.MergeOn() {
		merge = i18n.Sprintf("merge on the host: when green, waiting up to %s", p.cfg.Remote.WaitFor())
	}
	state := i18n.T("on")
	if p.Off() {
		state = i18n.T("off for this run (/remote on)")
	}
	return i18n.Sprintf("remote PRs: %s; push to %s; %s; %d PR(s) waiting to merge", state, p.cfg.Remote.RemoteRepo(), merge, n)
}

// Publish pushes w as moons/pr-<id> and opens its PR; with merge: on_green
// it starts watching it. It returns the PR's URL; "" with a nil error when
// there was nothing to do (off, nothing changed, already published).
func (p *Publisher) Publish(ctx context.Context, w Work) (string, error) {
	if p.Off() || w.Commit == "" {
		return "", nil
	}
	p.mu.Lock()
	if p.done[w.ID] {
		p.mu.Unlock()
		return "", nil
	}
	p.done[w.ID] = true
	p.mu.Unlock()
	if _, err := p.cfg.LookPath("gh"); err != nil {
		return "", &Error{CodeGHMissing, i18n.T("gh isn't installed or isn't on PATH; install the GitHub CLI to open PRs")}
	}
	if _, err := p.cfg.Run(ctx, "gh", "auth", "status"); err != nil {
		return "", &Error{CodeGHNotLoggedIn, i18n.T("gh isn't logged in; run `gh auth login`")}
	}
	repo := p.cfg.Remote.RemoteRepo()
	base, err := p.base(ctx, w.Into)
	if err != nil {
		return "", err
	}
	if w.Into == "" || w.Into == base {
		return "", &Error{CodePushFailed, i18n.Sprintf("the work was merged into %s, the PR's base itself; nothing was pushed. Work on another branch to get PRs", base)}
	}
	slug, err := p.slug(ctx, repo)
	if err != nil {
		return "", err
	}
	branch := "moons/pr-" + w.ID
	// An error is "not there" (exit 2); one that isn't fails at the push.
	there, _ := p.git(ctx, "ls-remote", "--exit-code", "--heads", "--", repo, "refs/heads/"+branch)
	switch f := strings.Fields(there); {
	case len(f) == 0:
		if _, err := p.git(ctx, "push", "--quiet", "--", repo, w.Commit+":refs/heads/"+branch); err != nil {
			return "", &Error{CodePushFailed, i18n.Sprintf("can't push %s to %s: %v", branch, repo, err)}
		}
		p.note(approve.KindPush, w, i18n.Sprintf("push %s to %s", branch, repo), w.Commit)
	case f[0] != w.Commit:
		return "", &Error{CodeBranchExists, i18n.Sprintf("%s already exists on %s at another commit; nothing was pushed", branch, repo)}
	default: // pushed before moons stopped (ecosystem US-2): is its PR open?
		found, err := p.cfg.Run(ctx, "gh", "pr", "list", "--repo", slug, "--head", branch, "--state", "all", "--json", "url", "--jq", ".[0].url")
		if err != nil {
			return "", &Error{CodePRFailed, i18n.Sprintf("%s is already pushed, but gh couldn't list its PRs: %v", branch, err)}
		}
		if url := prURL(string(found)); url != "" {
			p.note(approve.KindPR, w, i18n.Sprintf("found the PR for %s, opened before moons stopped", branch), url)
			if p.cfg.Remote.MergeOn() {
				p.watch(w, url)
			}
			return url, nil
		}
	}
	out, err := p.cfg.Run(ctx, "gh", "pr", "create", "--repo", slug, "--base", base, "--head", branch, "--title", w.Title, "--body", w.Body)
	if err != nil {
		return "", &Error{CodePRFailed, i18n.Sprintf("pushed %s, but gh couldn't open the PR: %v", branch, err)}
	}
	url := prURL(string(out))
	if url == "" {
		return "", &Error{CodePRFailed, i18n.Sprintf("pushed %s, but gh didn't say which PR it opened", branch)}
	}
	p.note(approve.KindPR, w, i18n.Sprintf("open a PR for %s into %s", branch, base), url)
	if p.cfg.Remote.MergeOn() {
		p.watch(w, url)
	}
	return url, nil
}

// base is the PR's base: remote.base, or the upstream of into.
func (p *Publisher) base(ctx context.Context, into string) (string, error) {
	if b := p.cfg.Remote.Base; b != "" {
		return b, nil
	}
	up, err := p.git(ctx, "rev-parse", "--abbrev-ref", "--symbolic-full-name", into+"@{upstream}")
	if err == nil {
		if b, ok := strings.CutPrefix(up, p.cfg.Remote.RemoteRepo()+"/"); ok && b != "" {
			return b, nil
		}
	}
	return "", &Error{CodePushFailed, i18n.Sprintf("%s has no upstream on %s to open a PR into; set remote.base in moons.yaml", into, p.cfg.Remote.RemoteRepo())}
}

var slugRE = regexp.MustCompile(`^(?:https://|ssh://git@|git@)([^/:]+)[/:]([^/]+)/([^/]+?)(?:\.git)?/?$`)

// slug is HOST/OWNER/NAME of the remote, for gh --repo.
func (p *Publisher) slug(ctx context.Context, repo string) (string, error) {
	url, err := p.git(ctx, "remote", "get-url", "--", repo)
	if err != nil {
		return "", &Error{CodePushFailed, i18n.Sprintf("there is no git remote %s in this project", repo)}
	}
	m := slugRE.FindStringSubmatch(url)
	if m == nil {
		return "", &Error{CodePRFailed, i18n.Sprintf("can't tell the GitHub repository of %s", repo)}
	}
	return m[1] + "/" + m[2] + "/" + m[3], nil
}

func (p *Publisher) git(ctx context.Context, args ...string) (string, error) {
	out, err := p.cfg.Run(ctx, "git", append([]string{"-C", p.cfg.Root}, args...)...)
	return strings.TrimSpace(string(out)), err
}

var urlRE = regexp.MustCompile(`https://\S+/pull/\d+`)

func prURL(out string) string { return urlRE.FindString(out) }

func (p *Publisher) note(kind approve.Kind, w Work, summary, note string) {
	if p.cfg.Log != nil {
		_ = p.cfg.Log.Note(kind, w.TaskID, w.GoalID, summary, note)
	}
}

func (p *Publisher) tell(w Work, text string) {
	if p.cfg.Tell != nil {
		p.cfg.Tell(w, text)
	}
}

// Stop stops watching every PR, for when the app quits; they stay open.
func (p *Publisher) Stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, stop := range p.open {
		stop()
	}
}

// pr is what `gh pr view --json` tells about a PR.
type pr struct {
	State          string `json:"state"`
	HeadRefOid     string `json:"headRefOid"`
	Mergeable      string `json:"mergeable"`
	ReviewDecision string `json:"reviewDecision"`
	ReviewRequests []struct {
		Login string `json:"login"`
		Name  string `json:"name"`
		Slug  string `json:"slug"`
	} `json:"reviewRequests"`
	StatusCheckRollup []struct {
		Name       string `json:"name"`
		Context    string `json:"context"`
		Status     string `json:"status"`     // CheckRun
		Conclusion string `json:"conclusion"` // CheckRun
		State      string `json:"state"`      // StatusContext
	} `json:"statusCheckRollup"`
}

// verdict is what to do with a PR now: merge, wait, or stop with why.
func (x pr) verdict(head string) (merge bool, stop string) {
	switch {
	case x.State == "MERGED":
		return false, i18n.T("it was merged by someone else")
	case x.State == "CLOSED":
		return false, i18n.T("it was closed")
	case x.HeadRefOid != head:
		return false, i18n.T("its branch moved after moons pushed it")
	case x.ReviewDecision == "CHANGES_REQUESTED":
		return false, i18n.T("a review asked for changes")
	case x.Mergeable == "CONFLICTING":
		return false, i18n.T("it conflicts with its base")
	}
	if len(x.ReviewRequests) > 0 || x.Mergeable != "MERGEABLE" || len(x.StatusCheckRollup) == 0 {
		return false, "" // a person's review is pending, mergeability unknown, or no checks yet
	}
	for _, c := range x.StatusCheckRollup {
		name := c.Name + c.Context
		switch {
		case c.State != "": // a status
			switch c.State {
			case "SUCCESS":
			case "PENDING", "EXPECTED":
				return false, ""
			default:
				return false, i18n.Sprintf("check %s is %s", name, strings.ToLower(c.State))
			}
		case c.Status != "COMPLETED":
			return false, ""
		default:
			switch c.Conclusion {
			case "SUCCESS", "NEUTRAL", "SKIPPED":
			default:
				return false, i18n.Sprintf("check %s is %s", name, strings.ToLower(c.Conclusion))
			}
		}
	}
	return true, ""
}

// watch looks at the PR every Poll until it can merge it, or stops.
func (p *Publisher) watch(w Work, url string) {
	ctx, cancel := context.WithTimeout(context.Background(), p.cfg.Remote.WaitFor())
	p.mu.Lock()
	p.open[url] = cancel
	p.mu.Unlock()
	go func() {
		defer func() {
			cancel()
			p.mu.Lock()
			delete(p.open, url)
			p.mu.Unlock()
		}()
		stop := func(why string) {
			p.note(approve.KindPRStop, w, i18n.Sprintf("stop waiting to merge %s", url), url+": "+why)
			p.tell(w, i18n.Sprintf("not merging %s: %s. The PR stays open for you.", url, why))
		}
		for {
			if p.Off() {
				stop(i18n.T("/remote off"))
				return
			}
			out, err := p.cfg.Run(ctx, "gh", "pr", "view", url, "--json", "state,headRefOid,mergeable,reviewDecision,reviewRequests,statusCheckRollup")
			if err == nil {
				var x pr
				if json.Unmarshal(out, &x) == nil {
					merge, why := x.verdict(w.Commit)
					if why != "" {
						stop(why)
						return
					}
					if merge {
						if _, err := p.cfg.Run(ctx, "gh", "pr", "merge", url, "--merge", "--match-head-commit", w.Commit); err != nil {
							stop(i18n.Sprintf("gh couldn't merge it: %v", err))
							return
						}
						p.note(approve.KindPRMerge, w, i18n.Sprintf("merge %s", url), url)
						p.tell(w, i18n.Sprintf("merged %s: every check passed", url))
						return
					}
				}
			}
			select {
			case <-ctx.Done():
				switch {
				case p.Off():
					stop(i18n.T("/remote off"))
				case ctx.Err() == context.DeadlineExceeded:
					stop(i18n.Sprintf("its checks didn't all pass within %s (%s)", p.cfg.Remote.WaitFor(), CodeWaitExpired))
				default:
					stop(i18n.T("moons stopped"))
				}
				return
			case <-time.After(p.cfg.Poll):
			}
		}
	}()
}

package ops

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// Limits of one page.
const (
	maxFiles  = 200
	patchPage = 32 << 10
)

func (d Deps) gitOps() ([]Operation, error) {
	lim := Limits{TimeoutMS: 30_000, MaxOutputBytes: 512 << 10}
	summary, err := New(Definition{
		ID: "git.summary", Version: 1, Summary: "show the branch, its commits and the changed files, of the project or a task",
		Needs: []Capability{Read}, Limits: lim,
	}, d.gitSummary)
	if err != nil {
		return nil, err
	}
	diff, err := New(Definition{
		ID: "git.diff", Version: 1, Summary: "list what changed, or page through one file's patch",
		Needs: []Capability{Read}, Limits: lim,
	}, d.gitDiff)
	return []Operation{summary, diff}, err
}

// scope is the folder an operation looks at: the project, or a task's
// worktree.
type scope struct {
	dir  string // "" for a task whose worktree is gone
	task *Task
	base string // the commit the task started from
}

// scope resolves a task ID through moons' own records. An ID is the only way
// to reach a folder other than the project's.
func (d Deps) scope(ctx context.Context, id string) (scope, *Outcome) {
	if id == "" {
		return scope{dir: d.Root}, nil
	}
	no := func(code, msg string) (scope, *Outcome) {
		o := fail(Blocked, code, msg)
		o.TaskID = id
		return scope{}, &o
	}
	t, err := d.Task(id)
	if err != nil {
		return no(CodeTaskNotFound, err.Error())
	}
	dir, base, ok, err := d.Tree(ctx, id)
	if err != nil {
		if ctx.Err() != nil {
			o := stopped(ctx)
			return scope{}, &o
		}
		return no(CodeTaskNotLocal, err.Error())
	}
	if !ok {
		dir = ""
	}
	if base == "" {
		base = t.Base
	}
	return scope{dir: dir, task: &t, base: base}, nil
}

// open starts a Git inspection, or says why it can't.
func (d Deps) open(ctx context.Context, dir string) (*gitinspect.Inspector, *Outcome) {
	in, err := gitinspect.Open(ctx, dir, d.LookPath, d.Getenv)
	if err != nil {
		o := gitOutcome(ctx, err)
		if o.Status == Failed { // nothing was inspected yet
			o.Status = Blocked
		}
		return nil, &o
	}
	return in, nil
}

func gitOutcome(ctx context.Context, err error) Outcome {
	if ctx.Err() != nil {
		return stopped(ctx)
	}
	var e *gitinspect.Error
	if !errors.As(err, &e) {
		return fail(Failed, gitinspect.CodeInspectError, err.Error())
	}
	switch e.Code {
	case gitinspect.CodeUnknownRef, gitinspect.CodeNoCommits, gitinspect.CodeNotChanged:
		return fail(Blocked, e.Code, e.Message)
	}
	return fail(Failed, e.Code, e.Message)
}

func snapshot(ctx context.Context, in *gitinspect.Inspector) (Snapshot, gitinspect.State, error) {
	st, err := in.State(ctx)
	if err != nil {
		return Snapshot{}, st, err
	}
	id, err := in.RepositoryID(ctx)
	return Snapshot{Repository: id, Head: st.Head, Dirty: st.Dirty(), State: st.Digest}, st, err
}

type summaryInput struct {
	Task string `json:"task,omitempty"`
}

// SummaryOutput is git.summary's output. Names in it are untrusted.
type SummaryOutput struct {
	Branch   string `json:"branch"` // "" when detached
	Detached bool   `json:"detached,omitempty"`
	// CompareTo is what Ahead and Behind count against: the branch's upstream
	// as of the last fetch or, for a task, the commit checked out in the
	// project. They are absent when there is nothing to compare with.
	CompareTo  string            `json:"compare_to,omitempty"`
	Ahead      *int              `json:"ahead,omitempty"`
	Behind     *int              `json:"behind,omitempty"`
	Staged     int               `json:"staged"`
	Unstaged   int               `json:"unstaged"`
	Untracked  int               `json:"untracked"`
	Conflicted int               `json:"conflicted"`
	Files      []gitinspect.File `json:"files"` // at most 200
	TotalFiles int               `json:"total_files"`
	Task       *TaskState        `json:"task,omitempty"`
	FiltersOff []string          `json:"filters_off,omitempty"` // see gitinspect.Inspector.Filters
}

// TaskState compares a task's record with its branch.
type TaskState struct {
	ID     string `json:"id"`
	Moon   string `json:"moon"`
	Status string `json:"status"`
	Base   string `json:"base"`
	// Worktree is false when the worktree is gone: only commits are known then.
	Worktree bool `json:"worktree"`
	// RecordedHead is the last commit moons recorded, and Mismatch is set when
	// the branch isn't there.
	RecordedHead string `json:"recorded_head,omitempty"`
	Mismatch     bool   `json:"mismatch"`
}

func (d Deps) gitSummary(_ context.Context, in summaryInput) (Job, *Outcome) {
	reuse := func(ctx context.Context) (string, *Snapshot, string) { return d.gitKey(ctx, in.Task, nil) }
	return Job{Reuse: reuse, Run: func(ctx context.Context) Outcome {
		sc, no := d.scope(ctx, in.Task)
		if no != nil {
			return *no
		}
		main, no := d.open(ctx, d.Root)
		if no != nil {
			return *no
		}
		g := main
		if sc.task != nil && sc.dir != "" {
			if g, no = d.open(ctx, sc.dir); no != nil {
				return *no
			}
		}
		snap, st, err := snapshot(ctx, g)
		if err != nil {
			return gitOutcome(ctx, err)
		}
		out := SummaryOutput{Branch: st.Branch, Detached: st.Branch == "", CompareTo: st.Upstream, Ahead: st.Ahead, Behind: st.Behind}
		o := Outcome{Status: Success, Snapshot: &snap}
		if sc.task != nil {
			o.TaskID = sc.task.ID
			if no := taskSummary(ctx, main, sc, &snap, &st, &out); no != nil {
				return *no
			}
		}
		for _, f := range st.Files {
			switch {
			case f.Untracked:
				out.Untracked++
			case f.Conflicted:
				out.Conflicted++
			default:
				if f.Staged != "" {
					out.Staged++
				}
				if f.Unstaged != "" {
					out.Unstaged++
				}
			}
		}
		out.TotalFiles = len(st.Files)
		out.Files = append([]gitinspect.File{}, st.Files[:min(maxFiles, len(st.Files))]...)
		out.FiltersOff = g.Filters
		o.Output, o.Truncated = out, out.TotalFiles > maxFiles
		return o
	}}, nil
}

// taskSummary fills in what only a task has. Without its worktree the state
// read was the project's, so it is replaced by the branch's.
func taskSummary(ctx context.Context, main *gitinspect.Inspector, sc scope, snap *Snapshot, st *gitinspect.State, out *SummaryOutput) *Outcome {
	bad := func(err error) *Outcome {
		o := gitOutcome(ctx, err)
		o.TaskID = sc.task.ID
		return &o
	}
	target, err := main.State(ctx)
	if err != nil {
		return bad(err)
	}
	if sc.dir == "" {
		tip, no := branchTip(ctx, main, sc)
		if no != nil {
			return no
		}
		*st = gitinspect.State{Head: tip, Branch: sc.task.Branch}
		snap.Head, snap.Dirty, snap.State = tip, false, gitinspect.Digest([]byte(tip))
		out.Branch, out.Detached = sc.task.Branch, false
	}
	out.CompareTo, out.Ahead, out.Behind = "", nil, nil
	if target.Head != "" && st.Head != "" {
		a, b, err := main.Divergence(ctx, target.Head, st.Head)
		if err != nil {
			return bad(err)
		}
		out.CompareTo, out.Ahead, out.Behind = target.Head, &a, &b
	}
	last := sc.task.Last
	out.Task = &TaskState{ID: sc.task.ID, Moon: sc.task.Moon, Status: sc.task.Status, Base: sc.base, Worktree: sc.dir != "", RecordedHead: last,
		Mismatch: last != "" && last != st.Head || last == "" && sc.base != "" && st.Head != sc.base || st.Branch != sc.task.Branch}
	return nil
}

// branchTip is the tip of a task's branch when its worktree is gone.
func branchTip(ctx context.Context, main *gitinspect.Inspector, sc scope) (string, *Outcome) {
	tip, err := main.Commit(ctx, sc.task.Branch)
	if err == nil {
		return tip, nil
	}
	o := gitOutcome(ctx, err)
	if o.Status == Blocked {
		msg := i18n.Sprintf("task %s has no worktree and no branch here", sc.task.ID)
		if sc.task.Host != "" {
			msg = i18n.Sprintf("task %s runs on %s and its branch isn't here", sc.task.ID, sc.task.Host)
		}
		o = fail(Blocked, CodeTaskNotLocal, msg)
	}
	o.TaskID = sc.task.ID
	return "", &o
}

type diffInput struct {
	Task string `json:"task,omitempty"`
	// Base is a local branch or a full SHA to compare the project with, from
	// the commit both share. Without it the project is compared with its own
	// last commit. A task has its own base.
	Base string `json:"base,omitempty"`
	// Uncommitted compares a task's worktree with its last commit.
	Uncommitted bool `json:"uncommitted,omitempty"`
	// Path is one of the listed files; its patch comes in pages.
	Path   string `json:"path,omitempty"`
	Offset int    `json:"offset,omitempty"` // next_offset of the page before
	// Head refuses to run on another commit than this full SHA.
	Head string `json:"head,omitempty"`
}

// DiffOutput is git.diff's output. Names and patches are untrusted.
type DiffOutput struct {
	From string `json:"from"`
	To   string `json:"to"` // "" is the working tree, which can change at any time
	// Files is the index, without a path.
	Files      []gitinspect.Change `json:"files,omitempty"`
	TotalFiles int                 `json:"total_files"`
	Added      int                 `json:"added"`
	Deleted    int                 `json:"deleted"`
	// Untracked counts files a diff can't show; git.summary lists them.
	Untracked  int      `json:"untracked,omitempty"`
	Patch      *Patch   `json:"patch,omitempty"`
	NextOffset int      `json:"next_offset,omitempty"` // of files or of the patch
	FiltersOff []string `json:"filters_off,omitempty"`
}

// Patch is one page of a file's patch.
type Patch struct {
	gitinspect.Change
	Text string `json:"text"`
	// Digest is of the whole patch as git made it, "" when it was cut.
	Digest   string `json:"digest,omitempty"`
	Bytes    int    `json:"bytes"`    // of the whole readable text
	Complete bool   `json:"complete"` // false: it is over 4 MiB and the rest isn't reachable here
	Redacted bool   `json:"redacted,omitempty"`
}

func (d Deps) gitDiff(_ context.Context, in diffInput) (Job, *Outcome) {
	bad := func(msg string) (Job, *Outcome) {
		o := fail(Blocked, CodeInvalidInput, msg)
		return Job{}, &o
	}
	switch {
	case in.Offset < 0:
		return bad(i18n.T("offset can't be negative"))
	case in.Task != "" && in.Base != "":
		return bad(i18n.T("a task has its own base: give task or base, not both"))
	case in.Task == "" && in.Uncommitted:
		return bad(i18n.T("uncommitted is for a task; without base, the project's uncommitted changes are shown"))
	}
	reuse := func(ctx context.Context) (string, *Snapshot, string) {
		return d.gitKey(ctx, in.Task, func(_, g *gitinspect.Inspector) (string, error) {
			if in.Base == "" {
				return "", nil
			}
			return g.Commit(ctx, in.Base) // a branch name can move
		})
	}
	return Job{Reuse: reuse, Run: func(ctx context.Context) Outcome { return d.diff(ctx, in) }}, nil
}

// gitKey is what an answer of git.summary or git.diff depends on: the
// commits and files it looks at, the branch and its upstream, the task's
// record and the project's commit, and git's program and settings. It refuses
// uncommitted files, which can change without git seeing it.
func (d Deps) gitKey(ctx context.Context, task string, more func(main, g *gitinspect.Inspector) (string, error)) (string, *Snapshot, string) {
	no := func(o *Outcome) (string, *Snapshot, string) {
		if o.Err != nil {
			return "", nil, o.Err.Message
		}
		return "", nil, string(o.Status)
	}
	sc, refused := d.scope(ctx, task)
	if refused != nil {
		return no(refused)
	}
	main, refused := d.open(ctx, d.Root)
	if refused != nil {
		return no(refused)
	}
	g := main
	if sc.task != nil && sc.dir != "" {
		if g, refused = d.open(ctx, sc.dir); refused != nil {
			return no(refused)
		}
	}
	snap, st, err := snapshot(ctx, g)
	if err != nil {
		o := gitOutcome(ctx, err)
		return no(&o)
	}
	if sc.task != nil && sc.dir == "" {
		tip, refused := branchTip(ctx, main, sc)
		if refused != nil {
			return no(refused)
		}
		st = gitinspect.State{Head: tip, Branch: sc.task.Branch}
		snap.Head, snap.Dirty, snap.State = tip, false, gitinspect.Digest([]byte(tip))
	}
	switch {
	case snap.Dirty:
		return "", nil, i18n.T("the files have uncommitted changes, which git can't vouch for")
	case snap.Head == "":
		return "", nil, i18n.T("the repository has no commit yet")
	}
	parts := []any{snap, st.Branch, st.Upstream, st.Ahead, st.Behind}
	for _, in := range []*gitinspect.Inspector{main, g} {
		s, err := in.Settings(ctx)
		if err != nil {
			return "", nil, err.Error()
		}
		parts = append(parts, s)
	}
	if sc.task != nil {
		target, err := main.State(ctx)
		if err != nil {
			return "", nil, err.Error()
		}
		parts = append(parts, *sc.task, sc.base, sc.dir != "", target.Head, target.Branch)
	}
	if more != nil {
		m, err := more(main, g)
		if err != nil {
			return "", nil, err.Error()
		}
		parts = append(parts, m)
	}
	b, err := json.Marshal(parts)
	if err != nil {
		return "", nil, err.Error()
	}
	return digest(b), &snap, ""
}

func (d Deps) diff(ctx context.Context, in diffInput) Outcome {
	sc, no := d.scope(ctx, in.Task)
	if no != nil {
		return *no
	}
	main, no := d.open(ctx, d.Root)
	if no != nil {
		return *no
	}
	g := main
	if sc.task != nil && sc.dir != "" {
		if g, no = d.open(ctx, sc.dir); no != nil {
			return *no
		}
	}
	snap, st, err := snapshot(ctx, g)
	if err != nil {
		return gitOutcome(ctx, err)
	}
	if sc.task != nil && sc.dir == "" {
		if in.Uncommitted {
			return fail(Blocked, CodeTaskNotLocal, i18n.Sprintf("task %s has no worktree here, so it has no uncommitted changes to show", sc.task.ID))
		}
		tip, no := branchTip(ctx, main, sc)
		if no != nil {
			return *no
		}
		st = gitinspect.State{Head: tip}
		snap.Head, snap.Dirty, snap.State = tip, false, gitinspect.Digest([]byte(tip))
	}
	end := func(o Outcome) Outcome {
		o.Snapshot = &snap
		if sc.task != nil {
			o.TaskID = sc.task.ID
		}
		return o
	}
	if st.Head == "" {
		return end(fail(Blocked, gitinspect.CodeNoCommits, i18n.T("the repository has no commit yet; commit something first")))
	}
	if in.Head != "" && in.Head != st.Head {
		return end(stale(in.Head, st.Head))
	}

	out := DiffOutput{From: st.Head, FiltersOff: g.Filters}
	switch {
	case in.Base != "" || sc.task != nil && !in.Uncommitted:
		out.To = st.Head
		other := ""
		if sc.task != nil { // what approving it would bring in
			target, err := main.State(ctx)
			if err != nil {
				return end(gitOutcome(ctx, err))
			}
			other = target.Head
		} else if other, err = g.Commit(ctx, in.Base); err != nil {
			return end(gitOutcome(ctx, err))
		}
		if out.From, err = g.MergeBase(ctx, other, st.Head); err != nil {
			return end(gitOutcome(ctx, err))
		}
	default:
		for _, f := range st.Files {
			if f.Untracked {
				out.Untracked++
			}
		}
	}
	list, err := g.Changes(ctx, out.From, out.To)
	if err != nil {
		return end(gitOutcome(ctx, err))
	}
	out.TotalFiles = len(list)
	for _, c := range list {
		out.Added += c.Added
		out.Deleted += c.Deleted
	}
	o := Outcome{Status: Success}
	if in.Path == "" {
		if in.Offset < len(list) {
			to := min(in.Offset+maxFiles, len(list))
			out.Files = list[in.Offset:to]
			if to < len(list) {
				out.NextOffset, o.Truncated = to, true
			}
		}
		o.Output = out
		return end(o)
	}

	var c *gitinspect.Change
	for i := range list {
		if list[i].Path == in.Path {
			c = &list[i]
		}
	}
	if c == nil {
		return end(fail(Blocked, gitinspect.CodeNotChanged, i18n.Sprintf("%q isn't one of the changed files", in.Path)))
	}
	raw, cut, err := g.Patch(ctx, out.From, out.To, in.Path)
	if err != nil {
		return end(gitOutcome(ctx, err))
	}
	// Cleaned and redacted as a whole, so a page's edge can't split a secret.
	text, redacted := redact(scripts.Sanitize(raw))
	p := Patch{Change: *c, Bytes: len(text), Complete: !cut, Redacted: redacted}
	if !cut {
		p.Digest = gitinspect.Digest(raw)
	}
	p.Text, out.NextOffset = gitinspect.Page(text, in.Offset, patchPage)
	out.Patch = &p
	o.Output, o.Truncated = out, cut || out.NextOffset != 0
	return end(o)
}

// TaskDiff is git.diff of a task for a person's review: a page of its changed
// files or, with path, of one's patch. It isn't a run, so nothing is saved.
// head, when set, refuses another commit.
func (d Deps) TaskDiff(ctx context.Context, id, head, path string, offset int) (DiffOutput, *Error) {
	if offset < 0 {
		return DiffOutput{}, &Error{Code: CodeInvalidInput, Message: i18n.T("offset can't be negative")}
	}
	o := d.diff(ctx, diffInput{Task: id, Head: head, Path: path, Offset: offset})
	if out, ok := o.Output.(DiffOutput); ok && o.Err == nil {
		return out, nil
	}
	if o.Err == nil {
		o.Err = &Error{Code: gitinspect.CodeInspectError, Message: string(o.Status)}
	}
	return DiffOutput{}, o.Err
}

// TrialMerge lists what would conflict: see gitinspect.Inspector.TrialMerge.
func (d Deps) TrialMerge(ctx context.Context, onto, tip string) ([]string, error) {
	in, err := gitinspect.Open(ctx, d.Root, d.LookPath, d.Getenv)
	if err != nil {
		return nil, err
	}
	return in.TrialMerge(ctx, onto, tip)
}

func stale(want, got string) Outcome {
	return fail(Blocked, CodeStaleSnapshot, i18n.Sprintf("the commit is %s now, not %s: look again before you decide", got, want))
}

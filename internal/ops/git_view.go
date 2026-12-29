package ops

import (
	"context"

	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
)

// maxCommits and maxSubject bound the commits a person sees.
const (
	maxCommits = 50
	maxSubject = 200 // characters
)

// GitView is the state of the project or a task for a person: what
// git.summary and git.diff say, and the newest commits. It isn't a run, so
// nothing is saved (docs/adr/0012-engineering-views.md).
type GitView struct {
	Summary SummaryOutput
	Head    string
	Into    string // the branch checked out in the project, for a task
	Commits []gitinspect.LogEntry
	More    bool
	// Uncommitted is nil without a worktree or a commit, and Committed is
	// only for a task.
	Uncommitted, Committed *GitChanges
	Branches               map[string]string // of the tasks, for the project
}

// GitChanges is git.diff's answer, and a name for the files' state it is of.
type GitChanges struct {
	DiffOutput
	State string
}

// GitView reads it. The parts are read one after the other, so it starts over
// when a commit lands in between.
func (d Deps) GitView(ctx context.Context, id string) (GitView, *Error) {
	for try := 1; ; try++ {
		v, err := d.gitView(ctx, id)
		if err == nil || err.Code != CodeStaleSnapshot || try == 3 {
			return v, err
		}
	}
}

func (d Deps) gitView(ctx context.Context, id string) (GitView, *Error) {
	o := d.summary(ctx, id)
	sum, ok := o.Output.(SummaryOutput)
	if !ok || o.Err != nil || o.Snapshot == nil {
		return GitView{}, orUnread(o)
	}
	v := GitView{Summary: sum, Head: o.Snapshot.Head}
	in, no := d.open(ctx, d.Root)
	if no != nil {
		return v, orUnread(*no)
	}
	bad := func(err error) (GitView, *Error) { return v, orUnread(gitOutcome(ctx, err)) }
	not := ""
	if id == "" {
		var err error
		if v.Branches, err = in.TaskBranches(ctx); err != nil {
			return bad(err)
		}
	} else {
		st, err := in.State(ctx)
		if err != nil {
			return bad(err)
		}
		if st.Head != sum.CompareTo {
			return v, stale(sum.CompareTo, st.Head).Err
		}
		v.Into, not = st.Branch, st.Head
	}
	if v.Head == "" {
		return v, nil
	}
	var err error
	if v.Commits, v.More, err = in.Log(ctx, v.Head, not, maxCommits); err != nil {
		return bad(err)
	}
	for i := range v.Commits {
		c := &v.Commits[i]
		c.Author, c.Subject = oneLine(c.Author), oneLine(c.Subject)
	}
	if id == "" || sum.Task.Worktree {
		c, err := d.GitDiff(ctx, id, true, v.Head, "", 0)
		if err != nil {
			return v, err
		}
		v.Uncommitted = &c
	}
	if id != "" {
		c, err := d.GitDiff(ctx, id, false, v.Head, "", 0)
		if err != nil {
			return v, err
		}
		v.Committed = &c
	}
	return v, nil
}

// oneLine is text of a commit, safe to show and short. It is redacted before
// it is cut, so the cut can't split a secret.
func oneLine(s string) string {
	s, _ = redact(termtext.Clean(s))
	if r := []rune(s); len(r) > maxSubject {
		return string(r[:maxSubject]) + "…"
	}
	return s
}

// GitDiff is git.diff for a person: a page of the changed files or, with
// path, of one's patch. It isn't a run, so nothing is saved. head, when set,
// refuses another commit.
func (d Deps) GitDiff(ctx context.Context, id string, uncommitted bool, head, path string, offset int) (GitChanges, *Error) {
	switch {
	case offset < 0:
		return GitChanges{}, &Error{Code: CodeInvalidInput, Message: i18n.T("offset can't be negative")}
	case id == "" && !uncommitted:
		return GitChanges{}, &Error{Code: CodeInvalidInput, Message: i18n.T("the project has only uncommitted changes to show")}
	}
	o := d.diff(ctx, diffInput{Task: id, Uncommitted: uncommitted && id != "", Head: head, Path: path, Offset: offset})
	if out, ok := o.Output.(DiffOutput); ok && o.Err == nil && o.Snapshot != nil {
		return GitChanges{DiffOutput: out, State: o.Snapshot.State}, nil
	}
	return GitChanges{}, orUnread(o)
}

// orUnread is why an outcome has no answer.
func orUnread(o Outcome) *Error {
	if o.Err != nil {
		return o.Err
	}
	return &Error{Code: gitinspect.CodeInspectError, Message: string(o.Status)}
}

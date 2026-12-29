package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// Git implements tui.GitReader. Like ReviewTask it writes nothing.
func (t *appTasks) Git(ctx context.Context, q mission.GitRequest) (mission.GitPage, error) {
	ctx, cancel := context.WithTimeout(ctx, reviewTimeout)
	defer cancel()
	deps := t.a.opDeps(t.log, nil)
	tree := deps.Tree
	deps.Tree = func(ctx context.Context, id string) (string, string, bool, error) {
		dir, base, ok, err := tree(ctx, id)
		var gone *worktree.Error
		if errors.As(err, &gone) && gone.Code == worktree.CodeMissing && ctx.Err() == nil {
			return "", base, false, nil // its branch may still be here, and the view says the folder isn't
		}
		return dir, base, ok, err
	}
	if !q.Page() {
		return t.gitState(ctx, deps, q.Task)
	}
	if q.Head == "" {
		return mission.GitPage{}, i18n.New("a page of changes names its commit")
	}
	moved := func() (mission.GitPage, error) {
		p, err := t.gitState(ctx, deps, q.Task)
		p.Moved = true
		return p, err
	}
	d, err := deps.GitDiff(ctx, q.Task, q.Uncommitted, q.Head, q.Path, q.Offset)
	if err == nil && q.Path != "" && q.Offset > 0 && patchVersion(d) != q.Version {
		// Another patch by now: its middle must not follow the old one's start.
		q.Offset = 0
		d, err = deps.GitDiff(ctx, q.Task, q.Uncommitted, q.Head, q.Path, 0)
	}
	switch {
	case err != nil && err.Code == ops.CodeStaleSnapshot:
		return moved()
	case err != nil:
		return mission.GitPage{}, &task.Error{Code: err.Code, Message: err.Message}
	case q.Path == "":
		f := gitFilesOf(&d, q.Uncommitted)
		if f.Version != q.Version {
			return moved()
		}
		return mission.GitPage{Head: q.Head, Files: f}, nil
	}
	return mission.GitPage{Head: q.Head, Patch: reviewPatch(d.Patch), Offset: q.Offset, Next: d.NextOffset, Version: patchVersion(d), FiltersOff: d.FiltersOff}, nil
}

// patchVersion tells one patch of a file from another. One that was cut has
// no digest, so its size stands in.
func patchVersion(d ops.GitChanges) string {
	if d.Patch.Digest == "" {
		return fmt.Sprintf("%s %d", d.From, d.Patch.Bytes)
	}
	return d.From + " " + d.Patch.Digest
}

// gitFilesOf is a page of the changed files. Uncommitted ones can change with
// no commit, so their version has the files' state.
func gitFilesOf(d *ops.GitChanges, uncommitted bool) *mission.GitFiles {
	if d == nil {
		return nil
	}
	f := &mission.GitFiles{Total: d.TotalFiles, Added: d.Added, Deleted: d.Deleted, Next: d.NextOffset, Version: d.From}
	if uncommitted {
		f.Version += " " + d.State
	}
	for _, c := range d.Files {
		f.Files = append(f.Files, reviewFile(c))
	}
	return f
}

func (t *appTasks) gitState(ctx context.Context, deps ops.Deps, id string) (mission.GitPage, error) {
	v, err := deps.GitView(ctx, id)
	if err != nil {
		return mission.GitPage{}, &task.Error{Code: err.Code, Message: err.Message}
	}
	s := v.Summary
	p := mission.GitPage{Head: v.Head, Branch: s.Branch, Ahead: s.Ahead, Behind: s.Behind, MoreCommits: v.More,
		Uncommitted: gitFilesOf(v.Uncommitted, true), Committed: gitFilesOf(v.Committed, false), FiltersOff: s.FiltersOff}
	if s.Task != nil {
		p.Into = mission.Target{Branch: v.Into, Commit: s.CompareTo}
		p.Moon, p.Worktree = s.Task.Moon, s.Task.Worktree
		if s.Task.Mismatch && s.Task.RecordedHead != v.Head {
			p.Recorded = s.Task.RecordedHead
		}
	} else {
		p.Into.Branch = s.CompareTo
	}
	for _, c := range v.Commits {
		p.Commits = append(p.Commits, mission.GitCommit{Commit: c.Commit, At: c.At, Author: c.Author, Subject: c.Subject})
	}
	p.TotalNames = s.Untracked
	if v.Head == "" {
		p.TotalNames = s.TotalFiles
	}
	for _, f := range s.Files {
		if f.Untracked || v.Head == "" {
			p.Names = append(p.Names, f.Path)
		}
	}
	if id == "" {
		for _, k := range t.a.tasksDir().List() {
			if at := v.Branches[task.Branch(k.ID)]; at != "" {
				p.Tasks = append(p.Tasks, mission.GitTask{Task: k.ID, Moon: k.Moon, Commit: at})
			}
		}
	}
	return p, nil
}

package task

import (
	"context"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// Codes of what blocks a merge before git is asked.
const (
	CodePaused        = "task_paused"
	CodeOtherMachine  = "other_machine"
	CodeCommitUnknown = "commit_unknown"
)

// Review is what approving task id would do now: where it would merge and
// what stands in the way, by the check the merge itself uses. It changes
// nothing. The secret check isn't part of it: approving does that.
func (s *Supervisor) Review(ctx context.Context, id string) (mission.TaskReview, error) {
	r, _, err := s.waiting(id)
	if err != nil {
		return mission.TaskReview{}, err
	}
	t := r.Task()
	v := mission.TaskReview{Task: id, Moon: t.Moon, Host: t.Host, Report: t.Report, Commit: t.Offered(), Checked: true}
	block := func(code, text string) { v.Blockers = append(v.Blockers, mission.Blocker{Code: code, Text: text}) }
	// A pause a restart made is lifted by the answer: see readyLocked.
	if p, paused := s.cfg.Store.Moon(id).Paused(t.Moon); paused && p.By != "restart" {
		block(CodePaused, i18n.Sprintf("task %s is paused; /resume it first", id))
	}
	if t.Host != "" {
		target, err := s.cfg.Trees.Target(ctx)
		if err != nil {
			return v, err
		}
		v.Into = mission.Target{Branch: target.Into, Commit: target.Onto}
		block(CodeOtherMachine, i18n.Sprintf("the task runs on %s and its changes aren't here before the approval, so they can't be reviewed. Look at its branch, then use /approve in the chat", t.Host))
		return v, nil
	}
	c, err := s.cfg.Trees.CheckMerge(ctx, id, t.Tip)
	if err != nil {
		return v, err
	}
	v.Into, v.Commits, v.Merged = mission.Target{Branch: c.Into, Commit: c.Onto}, c.Commits, c.Already
	if t.Tip == "" && c.Tip != "" {
		block(CodeCommitUnknown, i18n.T("moons doesn't know which commit the task reported. /reject it so it reports again, or look at its branch and use /approve in the chat"))
	}
	for _, b := range c.Blockers {
		block(b.Code, b.Message)
	}
	return v, nil
}

// ApproveInto is Approve for a person who reviewed the merge: it is refused
// when the project folder isn't at the branch and commit they saw.
func (s *Supervisor) ApproveInto(ctx context.Context, id, commit string, into mission.Target, note string) (worktree.Merged, error) {
	if into.Commit == "" {
		return worktree.Merged{}, &Error{CodeInvalidTask, i18n.T("a reviewed approval names the commit it would merge into")}
	}
	return s.approve(ctx, id, note, approveByUser(commit, worktree.Target{Into: into.Branch, Onto: into.Commit}))
}

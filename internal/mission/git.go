package mission

import "time"

// GitRequest asks for the Git state of the project or of a task, or for a page
// of what changed there (docs/adr/0012-engineering-views.md, items 18 to 22).
// Nothing in it reaches git as a path or a revision: a file has to be one of
// the changed files, and a commit is only compared.
type GitRequest struct {
	Task string `json:"task,omitempty"` // "" is the project
	// Uncommitted picks the uncommitted changes for a page. The project has
	// no others.
	Uncommitted bool `json:"uncommitted,omitempty"`
	// Path is one of the changed files, for a page of its patch from Offset.
	// Without it, Offset pages through the list of files.
	Path   string `json:"path,omitempty"`
	Offset int    `json:"offset,omitempty"`
	// Head is the commit on screen, which a page must name, and Version is
	// the one of the page before.
	Head    string `json:"head,omitempty"`
	Version string `json:"version,omitempty"`
}

// Page reports whether q asks for a page only.
func (q GitRequest) Page() bool { return q.Path != "" || q.Offset > 0 }

// GitPage answers a GitRequest: the whole state, or only Files or Patch for a
// page. Names, subjects and patches come from the repository and its agents.
type GitPage struct {
	Head string `json:"head,omitempty"` // "" before the first commit
	// Moved is set when a page was asked for and what it belongs to is no
	// longer there. The answer is then the whole state, as it is now.
	Moved bool `json:"moved,omitempty"`

	Branch string `json:"branch,omitempty"` // "" when HEAD is detached
	// Into is what Ahead and Behind count against: for a task, where it would
	// merge; for the project, its upstream as of the last fetch, without a
	// commit. They are nil when there is nothing to compare with.
	Into   Target `json:"into,omitzero"`
	Ahead  *int   `json:"ahead,omitempty"`
	Behind *int   `json:"behind,omitempty"`
	// Commits are the newest ones; for a task, only those Into lacks.
	Commits     []GitCommit `json:"commits,omitempty"`
	MoreCommits bool        `json:"more_commits,omitempty"`

	Uncommitted *GitFiles `json:"uncommitted,omitempty"` // nil without a worktree or a commit
	Committed   *GitFiles `json:"committed,omitempty"`   // of a task only
	// Names are the files a patch can't be shown for: the untracked ones and,
	// before the first commit, all. TotalNames counts those left out too.
	Names      []string  `json:"names,omitempty"`
	TotalNames int       `json:"total_names,omitempty"`
	Tasks      []GitTask `json:"tasks,omitempty"` // of the project: those with a branch here
	// FiltersOff are the repository's own content filters, which weren't run.
	FiltersOff []string `json:"filters_off,omitempty"`

	// Of a task.
	Moon     string `json:"moon,omitempty"`
	Worktree bool   `json:"worktree,omitempty"` // false: only its commits are left
	// Recorded is the last commit moons recorded, when the branch isn't there.
	Recorded string `json:"recorded,omitempty"`

	// Of a page.
	Files   *GitFiles    `json:"files,omitempty"`
	Patch   *ReviewPatch `json:"patch,omitempty"`
	Offset  int          `json:"offset,omitempty"` // where Patch starts; 0 again when its version changed
	Next    int          `json:"next,omitempty"`   // Offset of the patch's next page; 0 for none
	Version string       `json:"version,omitempty"`
}

// GitCommit is one commit.
type GitCommit struct {
	Commit  string    `json:"commit"`
	At      time.Time `json:"at"`
	Author  string    `json:"author,omitempty"`
	Subject string    `json:"subject,omitempty"`
}

// GitFiles is a page of a list of changed files.
type GitFiles struct {
	Files   []ReviewFile `json:"files,omitempty"`
	Total   int          `json:"total"`
	Added   int          `json:"added,omitempty"`
	Deleted int          `json:"deleted,omitempty"`
	Next    int          `json:"next,omitempty"` // Offset of the next page; 0 for none
	Version string       `json:"version"`
}

// GitTask is a task with a branch in this repository.
type GitTask struct {
	Task   string `json:"task"`
	Moon   string `json:"moon"`
	Commit string `json:"commit"`
}

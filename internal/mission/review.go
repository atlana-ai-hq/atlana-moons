package mission

// Target is where approving a task would merge it: the branch checked out in
// the project folder ("" when HEAD is detached) and the commit it is at.
type Target struct {
	Branch string `json:"branch"`
	Commit string `json:"commit"`
}

// ReviewRequest asks for the review of a task's merge, or for a page of it.
type ReviewRequest struct {
	Task string `json:"task"`
	// Path is one of the changed files, for a page of its patch from Offset.
	// Without it, Offset pages through the list of files.
	Path   string `json:"path,omitempty"`
	Offset int    `json:"offset,omitempty"`
	// Commit is the one the review showed. A page of another one is refused.
	Commit string `json:"commit,omitempty"`
}

// Page reports whether q asks for a page only.
func (q ReviewRequest) Page() bool { return q.Path != "" || q.Offset > 0 }

// TaskReview is what approving a task would do, as of now: nothing in it is a
// promise, because the merge checks everything again. The report, the names
// and the patch come from an agent.
type TaskReview struct {
	Task   string `json:"task"`
	Moon   string `json:"moon"`
	Host   string `json:"host,omitempty"` // the worker it runs on; "" for this machine
	Report string `json:"report,omitempty"`
	Commit string `json:"commit"` // the one it offers, which an approval names

	// Checked is false in a page: then what follows up to Conflicts is unset.
	Checked bool   `json:"checked,omitempty"`
	Into    Target `json:"into,omitzero"`
	Commits int    `json:"commits,omitempty"` // to merge; 0 when approving only closes the task
	// Merged is the merge that already brought it in, when moons stopped
	// before recording it: approving only records it.
	Merged   string    `json:"merged,omitempty"`
	Blockers []Blocker `json:"blockers,omitempty"` // each one refuses the merge
	// Conflicts are the files a trial merge couldn't join. They don't block:
	// approving sends the conflict to the task. Trial says if it ran.
	Conflicts []string `json:"conflicts,omitempty"`
	Trial     Trial    `json:"trial,omitempty"`

	Files      []ReviewFile `json:"files,omitempty"`
	TotalFiles int          `json:"total_files,omitempty"`
	Added      int          `json:"added,omitempty"`
	Deleted    int          `json:"deleted,omitempty"`
	Patch      *ReviewPatch `json:"patch,omitempty"`
	Next       int          `json:"next,omitempty"` // Offset of the next page, of files or of the patch; 0 for none
	// FiltersOff are the repository's own content filters, which weren't run.
	FiltersOff []string `json:"filters_off,omitempty"`
}

// CanApprove reports whether nothing known stands in the way.
func (r TaskReview) CanApprove() bool { return r.Checked && len(r.Blockers) == 0 }

// Blocker is a reason a merge is refused, with the code the refusal has.
type Blocker struct {
	Code string `json:"code"`
	Text string `json:"text"`
}

// Trial is what became of the trial merge.
type Trial string

// The values of Trial. The zero value is a merge with nothing to try.
const (
	TrialClean     Trial = "clean"
	TrialConflicts Trial = "conflicts"
	TrialUnknown   Trial = "unknown" // it couldn't run
)

// ReviewFile is a changed file.
type ReviewFile struct {
	Path    string `json:"path"`
	Status  string `json:"status"` // git's letter: A, M, D, T or U
	Added   int    `json:"added,omitempty"`
	Deleted int    `json:"deleted,omitempty"`
	Binary  bool   `json:"binary,omitempty"`
	Kind    string `json:"kind,omitempty"` // "symlink" or "submodule"
}

// ReviewPatch is a page of a file's patch.
type ReviewPatch struct {
	ReviewFile
	Text     string `json:"text"`
	Bytes    int    `json:"bytes"`              // of the whole patch
	Complete bool   `json:"complete"`           // false: it is too large to be shown to its end
	Redacted bool   `json:"redacted,omitempty"` // a secret was hidden
}

package ops

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/evidence"
	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// context.manifest (docs/adr/0004-reuse-and-context.md) says, from moons'
// records alone, what a task is about, what it may do, which saved runs show
// its current state, and what is missing. With since, it also says what
// changed after an earlier manifest, so a caller can send only that. It reads
// no chat: the same records give the same manifest, in any process.

// Limits of a manifest.
const (
	manifestBytes = 32 << 10
	maxGoal       = 4 << 10
	maxEvidence   = 50
	maxDeltaFiles = 100
)

type manifestInput struct {
	Task  string `json:"task"`
	Since string `json:"since,omitempty"` // the run of an earlier manifest
}

// ManifestOutput is context.manifest's output. Goal and names are untrusted.
type ManifestOutput struct {
	Task        ManifestTask `json:"task"`
	Constraints Constraints  `json:"constraints"`
	// Evidence are saved runs about the files as they are now, newest first.
	Evidence      []EvidenceRef `json:"evidence"`
	TotalEvidence int           `json:"total_evidence"`
	OlderRuns     int           `json:"older_runs"` // about other states of this task
	// Missing is what a caller can't learn from this manifest.
	Missing []Gap  `json:"missing"`
	Delta   *Delta `json:"delta,omitempty"`
}

// ManifestTask is the task as moons records it.
type ManifestTask struct {
	ID           string `json:"id"`
	Moon         string `json:"moon"`
	Status       string `json:"status"`
	Branch       string `json:"branch"`
	Base         string `json:"base"`
	Stream       string `json:"stream,omitempty"`
	Worktree     bool   `json:"worktree"`
	Goal         string `json:"goal"`
	GoalBytes    int    `json:"goal_bytes"`
	GoalComplete bool   `json:"goal_complete"`
}

// Constraints are what the task's moon may do. Digest changes with any of
// them.
type Constraints struct {
	Role    string   `json:"role,omitempty"`
	Access  string   `json:"access,omitempty"`
	Scripts []string `json:"scripts,omitempty"` // the read_only ones are marked so
	GoPack  bool     `json:"go_pack"`           // turned on for this project
	Digest  string   `json:"digest"`
}

// EvidenceRef is a saved run, to read with run.read.
type EvidenceRef struct {
	Run       string    `json:"run"`
	Operation string    `json:"operation"`
	Status    string    `json:"status"`
	At        time.Time `json:"at"`
}

// Gap is something a manifest can't say.
type Gap struct {
	Code      string `json:"code"`
	Operation string `json:"operation,omitempty"` // the run that would fill it
	Message   string `json:"message"`
}

// Delta is what changed since an earlier manifest.
type Delta struct {
	Since              string   `json:"since"`
	Unchanged          bool     `json:"unchanged"`
	HeadFrom           string   `json:"head_from,omitempty"`
	HeadTo             string   `json:"head_to,omitempty"`
	Files              []string `json:"files,omitempty"`
	TotalFiles         int      `json:"total_files"`
	StatusFrom         string   `json:"status_from,omitempty"`
	GoalChanged        bool     `json:"goal_changed,omitempty"`
	ConstraintsChanged bool     `json:"constraints_changed,omitempty"`
	NewEvidence        []string `json:"new_evidence,omitempty"`
	// GoneEvidence was in the earlier manifest and is no longer current: the
	// files changed, or it was removed.
	GoneEvidence []string `json:"gone_evidence,omitempty"`
}

func (d Deps) manifest(_ context.Context, in manifestInput) (Job, *Outcome) {
	if in.Since != "" && !evidence.ValidID(in.Since) {
		o := fail(Blocked, CodeInvalidInput, i18n.T("since must be the run of an earlier manifest"))
		return Job{}, &o
	}
	if in.Task == "" {
		o := fail(Blocked, CodeInvalidInput, i18n.T("task is required"))
		return Job{}, &o
	}
	return Job{Run: func(ctx context.Context) Outcome { return d.buildManifest(ctx, in) }}, nil
}

func (d Deps) buildManifest(ctx context.Context, in manifestInput) Outcome {
	sc, refused := d.scope(ctx, in.Task)
	if refused != nil {
		return *refused
	}
	now, refused := d.current(ctx, in.Task)
	if refused != nil {
		return *refused
	}
	t := sc.task
	goal := scripts.Sanitize([]byte(t.Prompt))
	out := ManifestOutput{
		Task: ManifestTask{ID: t.ID, Moon: t.Moon, Status: t.Status, Branch: t.Branch, Base: sc.base, Stream: t.Stream, Worktree: sc.dir != "",
			Goal: clipTo(goal, maxGoal), GoalBytes: len(goal), GoalComplete: len(goal) <= maxGoal},
		Evidence: []EvidenceRef{}, Missing: []Gap{},
	}
	gap := func(code, op, msg string) {
		out.Missing = append(out.Missing, Gap{Code: code, Operation: op, Message: msg})
	}
	if !out.Task.GoalComplete {
		gap(CodeEvidenceCut, "", i18n.Sprintf("the goal is cut at %d of %d bytes", maxGoal, len(goal)))
	}
	if !out.Task.Worktree {
		gap(CodeTaskNotLocal, "", i18n.T("the task has no worktree here: only its commits are known"))
	}
	out.Constraints = d.constraints(t.Moon)
	if out.Constraints.Digest == "" {
		gap(CodeMoonNotFound, "", i18n.Sprintf("there is no valid moon %s, so its limits are unknown", t.Moon))
	}
	if now == nil {
		gap(CodeNoSnapshot, "", i18n.T("the project isn't in git, so no run can be tied to its files"))
	}

	// The saved runs of this task, as the store vouches for them.
	var list []evidence.Entry
	if d.Runs != nil {
		var err error
		if list, err = d.Runs.List(); err != nil {
			gap(CodeRunInvalid, "", err.Error())
		}
	}
	cur := stateKey(now)
	seen, current := map[string]bool{}, map[string]bool{}
	for _, e := range list {
		if e.Task != t.ID || e.Op == "context.manifest" {
			continue
		}
		if cur == "" || e.State != cur {
			out.OlderRuns++
			continue
		}
		out.TotalEvidence++
		seen[e.Op], current[e.ID] = true, true
		if len(out.Evidence) < maxEvidence {
			out.Evidence = append(out.Evidence, EvidenceRef{Run: e.ID, Operation: e.Op, Status: e.Status, At: e.At})
		}
	}
	review := []string{"git.diff"}
	if out.Constraints.GoPack {
		review = append(review, "go.test", "go.vet")
	}
	for _, op := range review {
		if !seen[op] {
			gap(CodeRunMissing, op, i18n.Sprintf("no run of %s about the files as they are now", op))
		}
	}

	o := Outcome{Status: Success, TaskID: t.ID, Snapshot: now}
	if in.Since != "" {
		out.Delta = d.delta(ctx, in.Since, &out, current, now, gap)
	}
	if len(out.Missing) > 0 {
		o = fail(Unknown, CodeEvidenceIncomplete, i18n.Sprintf("the manifest misses %d thing(s)", len(out.Missing)))
		o.TaskID, o.Snapshot = t.ID, now
	}
	o.Truncated = out.TotalEvidence > len(out.Evidence) || !out.Task.GoalComplete
	o.Output = out
	return o
}

// constraints are the moon's limits, "" digest when it can't be read.
func (d Deps) constraints(moon string) Constraints {
	var c Constraints
	if p, err := d.Pack(GoPack); err == nil {
		c.GoPack, _ = d.PackEnabled(p)
	}
	res, err := d.Load()
	if err != nil {
		return c
	}
	l, ok := res.Find(moon)
	if !ok || !l.Valid {
		return c
	}
	c.Role, c.Access = string(l.Moon.RoleName()), l.Moon.Access
	for _, s := range l.Moon.Scripts {
		name := s.Name
		if s.ReadOnly {
			name += " (read_only)"
		}
		c.Scripts = append(c.Scripts, name)
	}
	b, _ := json.Marshal(struct {
		C    Constraints
		Base string
	}{c, string(l.Moon.EffectiveRole())})
	c.Digest = digest(b)
	return c
}

// delta compares with an earlier manifest. When that one can't be read, the
// caller has to start from the whole manifest, and a gap says so.
func (d Deps) delta(ctx context.Context, since string, out *ManifestOutput, current map[string]bool, now *Snapshot, gap func(code, op, msg string)) *Delta {
	_, res, _, e := d.load(since)
	var before ManifestOutput
	switch {
	case e != nil:
		gap(e.Code, "", e.Message+" "+i18n.T("(no delta: use this whole manifest)"))
		return nil
	case res.Operation != "context.manifest" || res.TaskID != out.Task.ID || res.Output == nil:
		gap(CodeOtherScope, "", i18n.T("since isn't a manifest of this task (no delta: use this whole manifest)"))
		return nil
	}
	raw, _ := res.Output.(json.RawMessage)
	if json.Unmarshal(raw, &before) != nil || res.Truncated {
		gap(CodeEvidenceCut, "", i18n.T("the earlier manifest can't be compared (no delta: use this whole manifest)"))
		return nil
	}
	dl := &Delta{Since: since}
	changed := res.Snapshot != nil && now != nil && !sameState(*res.Snapshot, *now)
	if changed {
		if res.Snapshot.Head != now.Head {
			dl.HeadFrom, dl.HeadTo = res.Snapshot.Head, now.Head
		}
		d.changedFiles(ctx, out.Task.ID, res.Snapshot, now, dl, gap)
	}
	if before.Task.Status != out.Task.Status {
		dl.StatusFrom = before.Task.Status
	}
	dl.GoalChanged = before.Task.Goal != out.Task.Goal || before.Task.GoalBytes != out.Task.GoalBytes
	dl.ConstraintsChanged = before.Constraints.Digest != out.Constraints.Digest
	was := map[string]bool{}
	for _, r := range before.Evidence {
		was[r.Run] = true
		if !current[r.Run] {
			dl.GoneEvidence = append(dl.GoneEvidence, r.Run)
		}
	}
	for _, r := range out.Evidence {
		if !was[r.Run] {
			dl.NewEvidence = append(dl.NewEvidence, r.Run)
		}
	}
	dl.Unchanged = !changed && dl.TotalFiles == 0 && dl.StatusFrom == "" && !dl.GoalChanged && !dl.ConstraintsChanged &&
		len(dl.NewEvidence) == 0 && len(dl.GoneEvidence) == 0 && (res.Snapshot == nil) == (now == nil)
	return dl
}

// changedFiles lists the files that differ between two states of a task. For
// uncommitted files only the commits can be compared, and a gap says so.
func (d Deps) changedFiles(ctx context.Context, task string, from, to *Snapshot, dl *Delta, gap func(code, op, msg string)) {
	if from.Dirty || to.Dirty {
		gap(CodeStaleSnapshot, "git.diff", i18n.T("uncommitted files changed since the earlier manifest; git.diff shows them"))
	}
	if from.Head == to.Head || from.Head == "" || to.Head == "" {
		return
	}
	sc, refused := d.scope(ctx, task)
	if refused != nil {
		return
	}
	dir := sc.dir
	if dir == "" {
		dir = d.Root
	}
	g, err := gitinspect.Open(ctx, dir, d.LookPath, d.Getenv)
	if err == nil {
		var list []gitinspect.Change
		if list, err = g.Changes(ctx, from.Head, to.Head); err == nil {
			dl.TotalFiles = len(list)
			for _, c := range list[:min(maxDeltaFiles, len(list))] {
				dl.Files = append(dl.Files, c.Path)
			}
			return
		}
	}
	var ge *gitinspect.Error
	msg := i18n.T("the earlier commit isn't here any more, so the changed files are unknown")
	if !errors.As(err, &ge) || ge.Code != gitinspect.CodeUnknownRef {
		msg = err.Error()
	}
	gap(CodeStaleSnapshot, "git.diff", msg)
}

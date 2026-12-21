package ops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/evidence"
	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Saved runs (docs/adr/0003-saved-runs.md): the dispatcher keeps each result,
// run.read pages through one, and report.bundle sums several up.

// RunStore keeps the results (evidence.Store).
type RunStore interface {
	Put(id string, body []byte) error
	Get(id string) (body []byte, at time.Time, err error)
}

// Artifact is something kept about a run. Its ID is the run's.
type Artifact struct {
	ID       string `json:"id"`
	Kind     string `json:"kind"` // "result" or "log"
	Bytes    int    `json:"bytes,omitempty"`
	Complete bool   `json:"complete"`
}

// record is a kept run.
type record struct {
	Input  json.RawMessage `json:"input,omitempty"` // absent when it wasn't JSON
	Result json.RawMessage `json:"result"`
	Log    string          `json:"log,omitempty"`
}

// keep saves res and says so in it. A run that can't be saved is still the
// same result; only NotSaved tells.
func (d *Dispatcher) keep(input json.RawMessage, res *Result) {
	res.Artifacts = []Artifact{{ID: res.RunID, Kind: "result", Complete: !res.Truncated}}
	rec := record{Input: redactJSON(input)}
	if res.Log != nil {
		rec.Log = res.Log.Text
		res.Artifacts = append(res.Artifacts, Artifact{ID: res.RunID, Kind: "log", Bytes: res.Log.Bytes, Complete: !res.Log.Truncated})
	}
	err := func() error {
		b, err := json.Marshal(res)
		if err != nil {
			return err
		}
		if rec.Result = redactJSON(b); rec.Result == nil {
			return errors.New("the result isn't JSON")
		}
		if b, err = json.Marshal(rec); err != nil {
			return err
		}
		return d.Runs.Put(res.RunID, b)
	}()
	if err != nil {
		res.Artifacts, res.NotSaved = nil, err.Error()
	}
}

// redactJSON redacts every string of a JSON value, names included. It is nil
// for anything else.
func redactJSON(raw json.RawMessage) json.RawMessage {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var v any
	if dec.Decode(&v) != nil || dec.More() {
		return nil
	}
	out, changed := redactValue(v)
	if !changed {
		return raw
	}
	b, err := json.Marshal(out)
	if err != nil {
		return nil
	}
	return b
}

func redactValue(v any) (any, bool) {
	changed := false
	switch v := v.(type) {
	case string:
		return redact(v)
	case []any:
		for i := range v {
			var c bool
			v[i], c = redactValue(v[i])
			changed = changed || c
		}
	case map[string]any:
		out := make(map[string]any, len(v))
		for k, x := range v {
			name, a := redact(k)
			val, b := redactValue(x)
			out[name] = val
			changed = changed || a || b
		}
		return out, changed
	}
	return v, changed
}

// load reads a kept run, or says why it can't be used.
func (d Deps) load(id string) (record, Result, time.Time, *Error) {
	var rec record
	var res Result
	var at time.Time
	if d.Runs == nil {
		return rec, res, at, &Error{CodeRunNotFound, i18n.T("this project keeps no runs")}
	}
	b, at, err := d.Runs.Get(id)
	switch {
	case errors.Is(err, evidence.ErrNotFound):
		return rec, res, at, &Error{CodeRunNotFound, i18n.Sprintf("there is no saved run %s in this project; old ones are removed", id)}
	case errors.Is(err, evidence.ErrExpired):
		return rec, res, at, &Error{CodeRunExpired, i18n.Sprintf("the saved run %s is too old to count; run the operation again", id)}
	case errors.Is(err, evidence.ErrInvalid):
		return rec, res, at, &Error{CodeRunInvalid, i18n.Sprintf("the saved run %s was changed or comes from another project", id)}
	case err != nil:
		return rec, res, at, &Error{CodeRunInvalid, err.Error()}
	}
	if json.Unmarshal(b, &rec) != nil || json.Unmarshal(rec.Result, &res) != nil || res.RunID != id {
		return rec, res, at, &Error{CodeRunInvalid, i18n.Sprintf("the saved run %s can't be read", id)}
	}
	return rec, res, at, nil
}

// evidenceOps are the operations about saved runs. list is every other one.
func (d Deps) evidenceOps(list []Operation) ([]Operation, error) {
	read, err := New(Definition{
		ID: "run.read", Version: 1, Summary: "page through a saved run's result or raw output",
		Needs: []Capability{Read}, Limits: Limits{TimeoutMS: 30_000, MaxOutputBytes: 512 << 10},
	}, d.runRead)
	if err != nil {
		return nil, err
	}
	defs := map[string]string{}
	for _, op := range list {
		defs[op.ID] = op.Digest()
	}
	bundle, err := New(Definition{
		ID: "report.bundle", Version: 1, Summary: "sum up saved runs and say whether the evidence is complete",
		Needs: []Capability{Read}, Limits: Limits{TimeoutMS: 30_000, MaxOutputBytes: bundleBytes},
	}, func(_ context.Context, in bundleInput) (Job, *Outcome) { return d.bundle(defs, in) })
	read.transient, bundle.transient = true, true
	return []Operation{read, bundle}, err
}

type readInput struct {
	Run    string `json:"run"`
	Log    bool   `json:"log,omitempty"`    // the raw output instead of the result
	Offset int    `json:"offset,omitempty"` // next_offset of the page before
}

// ReadOutput is run.read's output. Text is untrusted.
type ReadOutput struct {
	Run        string    `json:"run"`
	Log        bool      `json:"log,omitempty"` // the page is of the raw output
	Operation  string    `json:"operation"`
	At         time.Time `json:"at"`
	Text       string    `json:"text"`
	Bytes      int       `json:"bytes"`    // of the whole text
	Complete   bool      `json:"complete"` // false: a piece was already missing when it was saved
	NextOffset int       `json:"next_offset,omitempty"`
}

func (d Deps) runRead(_ context.Context, in readInput) (Job, *Outcome) {
	no := func(code, msg string) (Job, *Outcome) {
		o := fail(Blocked, code, msg)
		return Job{}, &o
	}
	if !evidence.ValidID(in.Run) || in.Offset < 0 {
		return no(CodeInvalidInput, i18n.T("run must be a run's ID, and offset can't be negative"))
	}
	rec, res, at, e := d.load(in.Run)
	if e != nil {
		return no(e.Code, e.Message)
	}
	out := ReadOutput{Run: in.Run, Log: in.Log, Operation: res.Operation, At: at, Complete: !res.Truncated}
	var text string
	if in.Log {
		if res.Log == nil {
			return no(CodeNoLog, i18n.Sprintf("run %s made no raw output", in.Run))
		}
		text, out.Complete = rec.Log, !res.Log.Truncated
	} else {
		var b bytes.Buffer
		if err := json.Indent(&b, rec.Result, "", "  "); err != nil {
			return no(CodeRunInvalid, err.Error())
		}
		text = b.String()
	}
	return Job{Run: func(context.Context) Outcome {
		out.Bytes = len(text)
		out.Text, out.NextOffset = gitinspect.Page(text, in.Offset, patchPage)
		return Outcome{Status: Success, Output: out, TaskID: res.TaskID, Snapshot: res.Snapshot, Truncated: out.NextOffset != 0 || !out.Complete}
	}}, nil
}

// Limits of a bundle.
const (
	maxBundle    = 20       // runs
	bundleBytes  = 16 << 10 // the whole output, about 4,000 tokens
	maxBlockText = 300      // bytes of one blocker's message
	maxShownIn   = 300      // bytes of a run's input
)

type bundleInput struct {
	// Runs are the IDs of the runs, separated by spaces.
	Runs string `json:"runs"`
	// Require are operations that must be among them, separated by spaces.
	Require string `json:"require,omitempty"`
	Task    string `json:"task,omitempty"` // the task the runs are about
	Head    string `json:"head,omitempty"` // refuse to report on another commit than this
}

// BundleOutput is report.bundle's output. Its messages are untrusted.
type BundleOutput struct {
	// Complete is false when anything is missing, cut, or about another state.
	Complete bool        `json:"complete"`
	Runs     []BundleRun `json:"runs"`
	Missing  []string    `json:"missing,omitempty"` // required, and not there
	// Blockers come with the failures first. When they don't all fit,
	// TotalBlockers is more than are listed.
	Blockers      []Blocker `json:"blockers"`
	TotalBlockers int       `json:"total_blockers"`
}

// BundleRun is one run of a bundle.
type BundleRun struct {
	Run       string          `json:"run"`
	Operation string          `json:"operation"`
	Status    Status          `json:"status"`
	At        time.Time       `json:"at"`
	Input     json.RawMessage `json:"input,omitempty"` // absent when it is long; run.read has the result
	// Narrowed marks a run that checked only a part, or accepted skips.
	Narrowed bool       `json:"narrowed,omitempty"`
	Counts   *Counts    `json:"counts,omitempty"`
	Kept     []Artifact `json:"artifacts,omitempty"`
}

// Blocker is one reason a bundle isn't a success.
type Blocker struct {
	Run       string `json:"run,omitempty"`
	Operation string `json:"operation,omitempty"`
	Kind      string `json:"kind"` // "failed", or "incomplete": nothing is known
	Diagnostic
}

func (d Deps) bundle(defs map[string]string, in bundleInput) (Job, *Outcome) {
	no := func(msg string) (Job, *Outcome) {
		o := fail(Blocked, CodeInvalidInput, msg)
		return Job{}, &o
	}
	ids, require := strings.Fields(in.Runs), strings.Fields(in.Require)
	sorted := slices.Sorted(slices.Values(ids))
	if len(ids) == 0 || len(ids) > maxBundle || len(slices.Compact(sorted)) != len(ids) ||
		slices.ContainsFunc(ids, func(id string) bool { return !evidence.ValidID(id) }) {
		return no(i18n.Sprintf("runs must be 1 to %d different run IDs, separated by spaces", maxBundle))
	}
	for _, op := range require {
		if _, ok := defs[op]; !ok {
			return no(i18n.Sprintf("there is no operation %q", op))
		}
	}
	return Job{Run: func(ctx context.Context) Outcome { return d.sumUp(ctx, defs, in.Task, in.Head, ids, require) }}, nil
}

func (d Deps) sumUp(ctx context.Context, defs map[string]string, task, head string, ids, require []string) Outcome {
	now, refused := d.current(ctx, task)
	if refused != nil {
		return *refused
	}
	end := func(o Outcome) Outcome {
		o.TaskID, o.Snapshot = task, now
		return o
	}
	if head != "" && (now == nil || now.Head != head) {
		got := ""
		if now != nil {
			got = now.Head
		}
		return end(stale(head, got))
	}

	out := BundleOutput{Runs: []BundleRun{}, Blockers: []Blocker{}}
	var failed, unknown []Blocker
	have := map[string]bool{}
	for _, id := range ids {
		rec, res, at, e := d.load(id)
		if e != nil {
			unknown = append(unknown, Blocker{Run: id, Kind: "incomplete", Diagnostic: Diagnostic{Code: e.Code, Message: e.Message}})
			continue
		}
		r := BundleRun{Run: id, Operation: res.Operation, Status: res.Status, At: at, Counts: res.Counts, Kept: res.Artifacts, Narrowed: narrowed(res.Operation, rec.Input)}
		if len(rec.Input) <= maxShownIn {
			r.Input = rec.Input
		}
		out.Runs = append(out.Runs, r)
		if !r.Narrowed {
			have[res.Operation] = true
		}
		f, u := assess(res, task, now, defs)
		failed, unknown = append(failed, f...), append(unknown, u...)
	}
	for _, op := range require {
		if !have[op] && !slices.Contains(out.Missing, op) {
			out.Missing = append(out.Missing, op)
			unknown = append(unknown, Blocker{Operation: op, Kind: "incomplete", Diagnostic: Diagnostic{Code: CodeRunMissing, Message: i18n.Sprintf("no full run of %s is among these", op)}})
		}
	}
	out.Complete = len(unknown) == 0
	out.Blockers = append(append(out.Blockers, failed...), unknown...)
	out.TotalBlockers = len(out.Blockers)
	for i := range out.Blockers {
		out.Blockers[i].Message = clipTo(out.Blockers[i].Message, maxBlockText)
	}
	o := Outcome{Status: Success}
	switch {
	case len(failed) > 0:
		o = fail(Failed, CodeChecksFailed, i18n.Sprintf("%d problem(s) in these runs", out.TotalBlockers))
	case len(unknown) > 0:
		o = fail(Unknown, CodeEvidenceIncomplete, i18n.Sprintf("the evidence isn't complete: %d problem(s)", out.TotalBlockers))
	}
	fit(&out, &o)
	o.Output = out
	return end(o)
}

// fit keeps as many blockers as fit in bundleBytes, found by halving rather
// than one at a time, and then drops the runs' inputs if it must.
func fit(out *BundleOutput, o *Outcome) {
	all := out.Blockers
	fits := func(n int) bool {
		out.Blockers = all[:n]
		b, err := json.Marshal(out)
		return err == nil && len(b) <= bundleBytes
	}
	n := sort.Search(len(all)+1, func(n int) bool { return !fits(n) }) - 1
	if n < 0 {
		for i := range out.Runs {
			out.Runs[i].Input = nil
		}
		n = max(0, sort.Search(len(all)+1, func(n int) bool { return !fits(n) })-1)
	}
	out.Blockers = all[:n]
	o.Truncated = o.Truncated || n < len(all)
}

// assess is what one run says against a success: what it found, and what it
// leaves unknown.
func assess(res Result, task string, now *Snapshot, defs map[string]string) (failed, unknown []Blocker) {
	open := func(code, msg string) {
		unknown = append(unknown, Blocker{Run: res.RunID, Operation: res.Operation, Kind: "incomplete", Diagnostic: Diagnostic{Code: code, Message: msg}})
	}
	// A run about something else says nothing about this, not even a failure.
	switch {
	case res.TaskID != task:
		open(CodeOtherScope, i18n.T("this run isn't about the same project or task"))
		return
	case res.Snapshot != nil && (now == nil || !sameState(*res.Snapshot, *now)):
		open(CodeStaleSnapshot, i18n.T("the files changed since this run; run it again"))
		return
	case res.Definition == "" || defs[res.Operation] != res.Definition:
		open(CodeOtherDefinition, i18n.T("this run was made by another version of the operation; run it again"))
		return
	}
	switch {
	case res.Status == Success:
	case res.Status == Failed && len(res.Diagnostics) > 0:
		for _, g := range res.Diagnostics {
			failed = append(failed, Blocker{Run: res.RunID, Operation: res.Operation, Kind: "failed", Diagnostic: g})
		}
	default:
		e := res.Error
		if e == nil {
			e = &Error{Code: string(res.Status)}
		}
		if res.Status == Failed {
			failed = append(failed, Blocker{Run: res.RunID, Operation: res.Operation, Kind: "failed", Diagnostic: Diagnostic{Code: e.Code, Message: e.Message}})
		} else {
			open(e.Code, e.Message)
		}
	}
	if res.Snapshot == nil && res.Status.Ran() { // a refusal already said why
		open(CodeNoSnapshot, i18n.T("this run doesn't say which state of the files it is about"))
	}
	if res.Truncated {
		open(CodeEvidenceCut, i18n.T("the saved result is cut"))
	}
	if res.Log != nil && res.Log.Truncated {
		open(CodeEvidenceCut, i18n.T("the saved raw output is cut"))
	}
	return
}

// sameState compares what two snapshots are about. A clean one is its commit,
// wherever it was checked out.
func sameState(a, b Snapshot) bool {
	return a.Repository == b.Repository && a.Head == b.Head && a.Dirty == b.Dirty && (!a.Dirty || a.State == b.State)
}

// narrowed reports whether a run of the Go pack was asked for less than
// everything. Only the caller of a bundle can say whether that is enough.
func narrowed(op string, input json.RawMessage) bool {
	if !strings.HasPrefix(op, "go.") {
		return false
	}
	var in goTestInput
	if json.Unmarshal(input, &in) != nil {
		return true
	}
	return in.Run != "" || in.AllowSkips || !slices.Contains([]string{"", "./..."}, strings.Join(strings.Fields(in.Packages), " ")) ||
		!slices.Contains([]string{"", "."}, in.Module)
}

// current is the state of the project or of a task now; nil outside git.
func (d Deps) current(ctx context.Context, task string) (*Snapshot, *Outcome) {
	sc, no := d.scope(ctx, task)
	if no != nil {
		return nil, no
	}
	dir := sc.dir
	if dir == "" {
		dir = d.Root
	}
	g, err := gitinspect.Open(ctx, dir, d.LookPath, d.Getenv)
	if err != nil {
		var e *gitinspect.Error
		if ctx.Err() == nil && errors.As(err, &e) && e.Code == gitinspect.CodeNotAGitRepo {
			return nil, nil
		}
		o := gitOutcome(ctx, err)
		return nil, &o
	}
	snap, _, err := snapshot(ctx, g)
	if err != nil {
		o := gitOutcome(ctx, err)
		return nil, &o
	}
	if sc.task != nil && sc.dir == "" {
		tip, no := branchTip(ctx, g, sc)
		if no != nil {
			return nil, no
		}
		snap.Head, snap.Dirty, snap.State = tip, false, gitinspect.Digest([]byte(tip))
	}
	return &snap, nil
}

// clipTo cuts s to about n bytes.
func clipTo(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "") + "…"
}

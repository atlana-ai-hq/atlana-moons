// Package ops runs known operations without a model: a registry of typed
// operations and the one dispatcher every caller goes through
// (docs/adr/0001-deterministic-operations.md).
//
// Rules:
//   - Only a registered operation runs. An unknown one is `unsupported`, and a
//     refused one is `denied` or `blocked`: the dispatcher never tries a
//     shell, a model or another operation instead.
//   - Inputs are decoded strictly against the operation's own Go type.
//   - The caller says what it allows (Request.Allow); an operation says what it
//     needs. Asking a person stays with the existing gates (scripts.Gate).
//   - Every call returns a Result, whatever happened, and it ends on time.
//
// A capability is policy, not isolation: nothing here is an OS sandbox.
package ops

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// SchemaVersion is the version of Result's JSON.
const SchemaVersion = 1

// Status is how an operation ended.
type Status string

// Statuses. Denied, Unsupported and Blocked mean it never ran.
const (
	Success     Status = "success"
	Failed      Status = "failed"      // it ran and reported a failure
	Denied      Status = "denied"      // policy or a person said no
	Unsupported Status = "unsupported" // no such operation, or not that version
	TimedOut    Status = "timed_out"
	Cancelled   Status = "cancelled"
	Blocked     Status = "blocked" // something has to change first: the input, an approval, a pause
	Unknown     Status = "unknown" // it broke its contract; don't assume anything
)

// Ran reports whether the operation started.
func (s Status) Ran() bool { return s != Denied && s != Unsupported && s != Blocked }

// Capability is what an operation may do.
type Capability string

// Capabilities.
const (
	Read    Capability = "read"
	Test    Capability = "test"
	Build   Capability = "build"
	Write   Capability = "write"
	Network Capability = "network"
)

var capabilities = []Capability{Read, Test, Build, Write, Network}

// ValidCapability reports whether c is a known capability.
func ValidCapability(c Capability) bool { return slices.Contains(capabilities, c) }

// Error codes.
const (
	CodeUnknownOperation  = "unknown_operation"
	CodeInvalidInput      = "invalid_input"
	CodeCapabilityDenied  = "capability_denied"
	CodeTimedOut          = "timed_out"
	CodeCancelled         = "cancelled"
	CodeInvalidResult     = "invalid_result"
	CodeMoonNotFound      = "moon_not_found"
	CodeMoonInvalid       = "moon_invalid"
	CodeMoonPaused        = "moon_paused"
	CodeScriptNotFound    = "script_not_found"
	CodeApprovalRequired  = "approval_required"
	CodeApprovalDeclined  = "approval_declined"
	CodeApprovalFailed    = "approval_failed"
	CodeRoleDenied        = "role_denied"
	CodeScriptUnsafe      = "script_unsafe"
	CodeScriptFailed      = "script_failed"
	CodeMissingDependency = "missing_dependency"
	CodeProjectUnreadable = "project_unreadable"
	CodeProjectInvalid    = "project_invalid"
	CodeStaleSnapshot     = "stale_snapshot"
	CodeTaskNotFound      = "task_not_found"
	CodeTaskNotLocal      = "task_not_local"
	CodePlanNotFound      = "plan_not_found"
	CodePlanUnreadable    = "plan_unreadable"
	CodeStreamNotFound    = "stream_not_found"
	CodePackNotEnabled    = "pack_not_enabled"
	CodeModuleNotFound    = "module_not_found"
	CodeToolchain         = "toolchain_unsupported"
	CodeTestsFailed       = "tests_failed"
	CodeTestsSkipped      = "tests_skipped"
	CodeTestsIncomplete   = "tests_incomplete"
	CodeNoTests           = "no_tests"
	CodeNoPackages        = "no_packages"
	CodeBuildFailed       = "build_failed"
	CodeVetFailed         = "vet_failed"
	CodeSnapshotChanged   = "snapshot_changed"

	CodeRunNotFound        = "run_not_found"
	CodeRunExpired         = "run_expired"
	CodeRunInvalid         = "run_invalid"
	CodeRunMissing         = "run_missing"
	CodeNoLog              = "no_log"
	CodeNoSnapshot         = "no_snapshot"
	CodeOtherScope         = "other_scope"
	CodeOtherDefinition    = "other_definition"
	CodeEvidenceCut        = "evidence_cut"
	CodeEvidenceIncomplete = "evidence_incomplete"
	CodeChecksFailed       = "checks_failed"
	CodeReused             = "reused_result"
)

// Error says why an operation didn't succeed.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// Limits bound one run.
type Limits struct {
	TimeoutMS      int64 `json:"timeout_ms"`
	MaxOutputBytes int   `json:"max_output_bytes"` // of Result.Output as JSON
}

// Definition describes an operation. Its digest changes with any part of it.
type Definition struct {
	ID      string       `json:"id"`
	Version int          `json:"version"`
	Summary string       `json:"summary"`
	Needs   []Capability `json:"needs"` // always needed; an input may need more
	Input   []Field      `json:"input"` // filled from the input's Go type
	Limits  Limits       `json:"limits"`
	// Asks marks an operation that may wait for a person. The wait isn't
	// counted: the operation itself applies Limits.TimeoutMS to the work.
	Asks bool `json:"asks,omitempty"`
}

// Digest identifies the definition.
func (d Definition) Digest() string {
	b, _ := json.Marshal(d) // plain data: it can't fail
	return digest(b)
}

func digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// Outcome is what an operation's own code reports.
type Outcome struct {
	Status    Status
	Err       *Error
	Output    any // JSON-encodable
	Truncated bool
	ExitCode  *int // of the program it ran, if any

	TaskID      string
	Snapshot    *Snapshot
	Counts      *Counts
	Diagnostics []Diagnostic
	Log         *Log

	reused *Result      // a saved result that stands for this run
	reuse  *reuseAnswer // what became of a request for reuse
}

// Snapshot says which state of the files a result is about.
type Snapshot struct {
	Repository string `json:"repository"` // the same for every worktree of it, on this machine
	Head       string `json:"head"`       // "" before the first commit
	Dirty      bool   `json:"dirty"`      // the files aren't what Head has
	// State is a digest of the commit and of the changed files' sizes and
	// times. It tells two states apart on this machine; it isn't a digest of
	// the content.
	State string `json:"state"`
}

// Counts are tests, subtests included. They are there only when the tool
// reported them.
type Counts struct {
	Passed     int `json:"passed"`
	Failed     int `json:"failed"`
	Skipped    int `json:"skipped"`
	Unfinished int `json:"unfinished"` // started, and no result came
}

// Diagnostic is one problem a tool reported. Its text is untrusted.
type Diagnostic struct {
	Code    string `json:"code"`
	Package string `json:"package,omitempty"`
	Test    string `json:"test,omitempty"`
	File    string `json:"file,omitempty"`
	Line    int    `json:"line,omitempty"`
	Message string `json:"message,omitempty"`
}

// Log is the tool's raw output, kept out of the result's JSON: a caller that
// wants it takes Text.
type Log struct {
	Bytes     int    `json:"bytes"`     // of Text
	Truncated bool   `json:"truncated"` // Text misses a piece in the middle
	Redacted  bool   `json:"redacted,omitempty"`
	Text      string `json:"-"`
}

func fail(st Status, code, msg string) Outcome {
	return Outcome{Status: st, Err: &Error{Code: code, Message: msg}}
}

// Job is one prepared run: what this input needs beyond Definition.Needs, and
// the work. Preparing only reads, so a refused job has changed nothing.
type Job struct {
	Needs []Capability
	Run   func(context.Context) Outcome
	// Reuse, when set, says what this run's result depends on, so an earlier
	// result with the same key can stand for it (docs/adr/0004-reuse-and-context.md).
	// why says why it can't, and then key is "". Only an operation that only
	// reads, and whose answer depends on nothing else, may set it.
	Reuse func(context.Context) (key string, snap *Snapshot, why string)
}

// Operation is a definition with its code; make one with New.
type Operation struct {
	Definition
	transient bool // its results are about saved runs, and aren't saved
	prepare   func(ctx context.Context, raw json.RawMessage) (Job, *Outcome)
}

// New makes an operation whose input is an I: a flat struct of string, int and
// bool fields with json names. Its fields become the definition's Input.
// prepare returns a refusal instead of a job when the input can't run.
func New[I any](d Definition, prepare func(context.Context, I) (Job, *Outcome)) (Operation, error) {
	fields, err := fieldsOf[I]()
	if err != nil {
		return Operation{}, fmt.Errorf("operation %s: %w", d.ID, err)
	}
	d.Input = fields
	return Operation{Definition: d, prepare: func(ctx context.Context, raw json.RawMessage) (Job, *Outcome) {
		in, err := decode[I](raw, fields)
		if err != nil {
			o := fail(Blocked, CodeInvalidInput, err.Error())
			return Job{}, &o
		}
		return prepare(ctx, in)
	}}, nil
}

// Request asks for one operation.
type Request struct {
	Operation string
	Version   int             // 0 takes the registered one
	Input     json.RawMessage // a JSON object; empty means {}
	Allow     []Capability    // what the caller lets it do; nothing is implied
	// Reuse lets an earlier result stand for this run when nothing it depends
	// on changed. Result.Reuse says whether it did.
	Reuse bool
}

// Result is the envelope every caller gets.
type Result struct {
	SchemaVersion int          `json:"schema_version"`
	Operation     string       `json:"operation"`
	Version       int          `json:"version,omitempty"`
	Definition    string       `json:"definition_digest,omitempty"`
	RunID         string       `json:"run_id"`
	ProjectID     string       `json:"project_id,omitempty"`
	TaskID        string       `json:"task_id,omitempty"`
	InputDigest   string       `json:"input_digest"` // of the input's bytes, as sent
	Snapshot      *Snapshot    `json:"snapshot,omitempty"`
	Status        Status       `json:"status"`
	Error         *Error       `json:"error,omitempty"`
	Counts        *Counts      `json:"counts,omitempty"`
	Diagnostics   []Diagnostic `json:"diagnostics,omitempty"`
	Output        any          `json:"output,omitempty"`
	Log           *Log         `json:"log,omitempty"`
	Truncated     bool         `json:"truncated"`
	ExitCode      *int         `json:"exit_code,omitempty"`
	DurationMS    int64        `json:"duration_ms"` // includes waiting for an approval
	// Artifacts are what was saved, for run.read and report.bundle. NotSaved
	// says why nothing was; the result holds anyway.
	Artifacts []Artifact `json:"artifacts,omitempty"`
	NotSaved  string     `json:"not_saved,omitempty"`
	// Reuse is there when the caller asked for reuse.
	Reuse *Reuse `json:"reuse,omitempty"`
}

// Dispatcher holds the registered operations. Register them all before the
// first Run; Run is then safe for concurrent use.
type Dispatcher struct {
	ProjectID string
	Runs      RunStore // keeps the results; nil keeps none
	ops       map[string]Operation
}

var idRE = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)

// Register adds operations. An ID is taken once and never replaced.
func (d *Dispatcher) Register(list ...Operation) error {
	for _, op := range list {
		switch {
		case !idRE.MatchString(op.ID):
			return fmt.Errorf("operation id %q must look like area.action", op.ID)
		case op.prepare == nil:
			return fmt.Errorf("operation %s has no code", op.ID)
		case op.Version < 1 || op.Limits.TimeoutMS <= 0 || op.Limits.MaxOutputBytes <= 0:
			return fmt.Errorf("operation %s needs a version, a timeout and an output limit", op.ID)
		case len(op.Needs) == 0 || slices.ContainsFunc(op.Needs, func(c Capability) bool { return !ValidCapability(c) }):
			return fmt.Errorf("operation %s needs known capabilities", op.ID)
		}
		if _, taken := d.ops[op.ID]; taken {
			return fmt.Errorf("operation %s is registered twice", op.ID)
		}
		if d.ops == nil {
			d.ops = map[string]Operation{}
		}
		d.ops[op.ID] = op
	}
	return nil
}

// Definitions lists the registered operations by ID.
func (d *Dispatcher) Definitions() []Definition {
	out := make([]Definition, 0, len(d.ops))
	for _, op := range d.ops {
		out = append(out, op.Definition)
	}
	slices.SortFunc(out, func(a, b Definition) int {
		if a.ID < b.ID {
			return -1
		}
		return 1
	})
	return out
}

// grace is how long an operation gets to stop once its context ended.
const grace = 3 * time.Second

// Run runs one operation and always returns a Result.
func (d *Dispatcher) Run(ctx context.Context, req Request) Result {
	start := time.Now()
	if len(req.Input) == 0 {
		req.Input = json.RawMessage("{}")
	}
	res := Result{
		SchemaVersion: SchemaVersion, Operation: req.Operation, RunID: newRunID(),
		ProjectID: d.ProjectID, InputDigest: digest(req.Input),
	}
	o := d.run(ctx, req, &res)
	if r := o.reused; r != nil {
		res.Status, res.Error, res.Truncated, res.ExitCode = r.Status, r.Error, r.Truncated, r.ExitCode
		res.Output, res.TaskID, res.Snapshot, res.Counts, res.Diagnostics, res.Log = r.Output, r.TaskID, r.Snapshot, r.Counts, r.Diagnostics, r.Log
		res.Reuse = &Reuse{Hit: true, From: r.RunID}
	} else {
		res.Status, res.Error, res.Truncated, res.ExitCode = o.Status, o.Err, o.Truncated, o.ExitCode
		res.Output, res.TaskID, res.Snapshot, res.Counts, res.Diagnostics, res.Log = o.Output, o.TaskID, o.Snapshot, o.Counts, o.Diagnostics, o.Log
	}
	key := ""
	if a := o.reuse; a != nil {
		res.Reuse = &Reuse{Why: a.why}
		// Only a success about exactly the state the key was made for.
		if res.Status == Success && a.snap != nil && res.Snapshot != nil && *res.Snapshot == *a.snap {
			key = a.key
		}
	}
	res.DurationMS = time.Since(start).Milliseconds()
	if op, ok := d.ops[req.Operation]; ok && d.Runs != nil && !op.transient {
		d.keep(req.Input, &res, key)
	}
	return res
}

func (d *Dispatcher) run(ctx context.Context, req Request, res *Result) Outcome {
	op, ok := d.ops[req.Operation]
	if !ok {
		return fail(Unsupported, CodeUnknownOperation, i18n.Sprintf("there is no operation %q", req.Operation))
	}
	if req.Version != 0 && req.Version != op.Version {
		return fail(Unsupported, CodeUnknownOperation, i18n.Sprintf("operation %s is at version %d, not %d", op.ID, op.Version, req.Version))
	}
	res.Version, res.Definition = op.Version, op.Digest()

	if !op.Asks {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, time.Duration(op.Limits.TimeoutMS)*time.Millisecond)
		defer cancel()
	}
	// Operations should stop with ctx, but the caller gets its answer even
	// from one that doesn't.
	done := make(chan Outcome, 1)
	go func() { done <- op.start(ctx, req, d.find) }()
	var o Outcome
	select {
	case o = <-done:
	case <-ctx.Done():
		select {
		case o = <-done:
		case <-time.After(grace):
			o = stopped(ctx)
		}
	}
	return op.check(o)
}

func (op Operation) start(ctx context.Context, req Request, find func(key string) *Result) Outcome {
	if ctx.Err() != nil {
		return stopped(ctx)
	}
	// What every run needs is checked first, so a caller without it learns
	// nothing about the project.
	if o := allowed(op.ID, op.Needs, req.Allow); o != nil {
		return *o
	}
	job, refused := op.prepare(ctx, req.Input)
	if refused != nil {
		return *refused
	}
	if o := allowed(op.ID, job.Needs, req.Allow); o != nil {
		return *o
	}
	if ctx.Err() != nil {
		return stopped(ctx)
	}
	var a *reuseAnswer
	if req.Reuse {
		a = &reuseAnswer{why: i18n.T("this operation never reuses a result")}
		if job.Reuse != nil {
			key, snap, why := job.Reuse(ctx)
			if ctx.Err() != nil {
				return stopped(ctx)
			}
			a.why = why
			if why == "" {
				// The input as sent: another path or base is another answer.
				a.key, a.snap = digest([]byte(op.ID+"\x00"+op.Digest()+"\x00"+digest(req.Input)+"\x00"+key)), snap
				if r := find(a.key); r != nil {
					return Outcome{reused: r}
				}
			}
		}
	}
	o := job.Run(ctx)
	o.reuse = a
	return o
}

func allowed(id string, needs, allow []Capability) *Outcome {
	for _, c := range needs {
		if !slices.Contains(allow, c) {
			o := fail(Denied, CodeCapabilityDenied, i18n.Sprintf("%s needs %q, which this call doesn't allow", id, string(c)))
			return &o
		}
	}
	return nil
}

func stopped(ctx context.Context) Outcome {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return fail(TimedOut, CodeTimedOut, i18n.T("the operation took too long"))
	}
	return fail(Cancelled, CodeCancelled, i18n.T("the operation was cancelled"))
}

// check holds an outcome to the contract: a known status, a reason for
// anything but success, and an output that fits.
func (op Operation) check(o Outcome) Outcome {
	if o.reused != nil {
		return o // it held when it was saved
	}
	switch o.Status {
	case Success:
		o.Err = nil
	case Failed, Denied, Unsupported, TimedOut, Cancelled, Blocked, Unknown:
		if o.Err == nil {
			o.Err = &Error{Code: string(o.Status), Message: string(o.Status)}
		}
	default:
		return fail(Unknown, CodeInvalidResult, i18n.Sprintf("%s returned no valid status", op.ID))
	}
	if o.Output == nil {
		return o
	}
	b, err := json.Marshal(o.Output)
	if err != nil {
		return fail(Unknown, CodeInvalidResult, i18n.Sprintf("%s returned an output that isn't JSON", op.ID))
	}
	if len(b) > op.Limits.MaxOutputBytes {
		// The status still holds; the output is gone, and Truncated says so.
		o.Output, o.Truncated = nil, true
		return o
	}
	o.Output = json.RawMessage(b)
	return o
}

func newRunID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "op_" + hex.EncodeToString(b)
}

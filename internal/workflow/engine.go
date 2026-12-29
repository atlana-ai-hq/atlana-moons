package workflow

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// OpResult is what an operation step got from the dispatcher.
type OpResult struct {
	RunID   string // its saved run, the evidence
	Status  string // an ops status: success, failed, denied, unsupported, timed_out, cancelled, blocked, unknown
	Code    string
	Message string
}

// TaskState is a task's record, as task.json has it.
type TaskState struct {
	Status string // working, reported, paused, approved, failed, cancelled
	Err    string // why it failed, when it did
}

// Deps are the services a run goes through. The engine owns none of them.
type Deps struct {
	Store Store
	Queue *approve.Queue
	// RunOp runs one operation through the ops dispatcher, with no
	// terminal to ask on: anything that needs a person comes back blocked.
	RunOp func(ctx context.Context, s moonspec.WorkflowStep) OpResult
	// ReadOnly says whether op is registered, and whether it only reads:
	// only those run again after a stop or a timeout.
	ReadOnly func(op string) (known, readOnly bool)
	// Current checks that the saved runs are about the files as they are,
	// with report.bundle; a status other than success means they aren't.
	Current func(ctx context.Context, runs []string) OpResult
	// StartTask delegates s through the task supervisor for run.
	StartTask func(ctx context.Context, run string, s moonspec.WorkflowStep) (taskID string, err error)
	// Task reads task.json, which is what counts: an event only wakes the
	// run up.
	Task       func(id string) (TaskState, bool)
	CancelTask func(ctx context.Context, id string) error
	// Moon says whether a moon to delegate to exists.
	Moon func(name string) bool
	Now  func() time.Time
	// Tell shows a note about run to the person, in chat (the TUI, an
	// attached client); it must not block.
	Tell func(chat, run, text string)
}

// Engine runs workflows. Its methods are safe for concurrent use.
type Engine struct {
	d       Deps
	mu      sync.Mutex
	runs    map[string]*live
	baseCtx context.Context
	stop    context.CancelFunc
	wg      sync.WaitGroup
}

// live is a run this process is driving.
type live struct {
	r    Run
	w    *moonspec.Workflow
	ops  map[string]context.CancelFunc // operations in flight, by step
	told map[string]bool               // notes shown once
}

// New makes an engine. Call Restore once, then Start, OnTask, Answer,
// Cancel and Resume; Close stops what runs.
func New(d Deps) *Engine {
	if d.Now == nil {
		d.Now = time.Now
	}
	if d.Tell == nil {
		d.Tell = func(string, string, string) {}
	}
	ctx, stop := context.WithCancel(context.Background())
	return &Engine{d: d, runs: map[string]*live{}, baseCtx: ctx, stop: stop}
}

// Close cancels operations in flight and waits for them.
func (e *Engine) Close() {
	e.stop()
	e.wg.Wait()
}

// transient codes are worth another try: they say nothing about the work.
var transient = []string{"rate_limited", "unavailable", "timed_out", "timeout"}

func isTransient(code string) bool {
	for _, c := range transient {
		if code == c || strings.HasPrefix(code, c+":") || strings.Contains(code, " "+c+":") {
			return true
		}
	}
	return false
}

// Start checks w against what is installed and starts a run of it.
func (e *Engine) Start(ctx context.Context, w *moonspec.Workflow, chat string) (Run, error) {
	for _, s := range w.Steps {
		switch s.Kind() {
		case "op":
			if known, _ := e.d.ReadOnly(s.Op); !known {
				return Run{}, &Error{CodeUnknownOp, i18n.Sprintf("step %s: there is no operation %s (moons op list)", s.ID, s.Op)}
			}
		case "task":
			if !e.d.Moon(s.Task) {
				return Run{}, &Error{CodeUnknownMoon, i18n.Sprintf("step %s: there is no moon %s to delegate to", s.ID, s.Task)}
			}
		}
	}
	now := e.d.Now().UTC()
	r := Run{ID: NewID(), Workflow: w.Name, Digest: w.Digest(), Chat: chat, Status: Running, CreatedAt: now, UpdatedAt: now}
	for _, s := range w.Steps {
		r.Steps = append(r.Steps, Step{ID: s.ID, Status: StepPending})
	}
	if err := e.d.Store.SaveSpec(r.ID, w); err != nil {
		return Run{}, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	l := &live{r: r, w: w, ops: map[string]context.CancelFunc{}, told: map[string]bool{}}
	if err := e.saveLocked(l); err != nil {
		return Run{}, err
	}
	e.runs[r.ID] = l
	e.advanceLocked(ctx, l)
	return l.r, nil
}

// Restore brings back the runs that weren't over when moons stopped. A
// task step is read again from task.json, a gate is asked again with its
// id, and an operation that was running runs again only if it only reads:
// anything else may have had its effect, so it waits for a person.
func (e *Engine) Restore(ctx context.Context) map[string]error {
	failed := map[string]error{}
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, r := range e.d.Store.List() {
		if r.Ended() || e.runs[r.ID] != nil {
			continue
		}
		w, err := e.d.Store.Spec(r.ID)
		if err != nil {
			failed[r.ID] = err
			continue
		}
		l := &live{r: r, w: w, ops: map[string]context.CancelFunc{}, told: map[string]bool{}}
		e.runs[r.ID] = l
		for i := range l.r.Steps {
			st := &l.r.Steps[i]
			spec := l.spec(st.ID)
			switch {
			case spec.Kind() == "op" && st.Status == StepRunning:
				if _, ro := e.d.ReadOnly(spec.Op); ro {
					st.Status = StepPending
				} else {
					st.Status, st.Code = StepUnknown, CodeUncertain
					st.Note = i18n.Sprintf("%s was running when moons stopped and may have had its effect; /workflow resume %s runs it again", spec.Op, r.ID)
				}
			case spec.Kind() == "task" && (st.Status == StepRunning || st.Status == StepWaiting):
				e.syncTaskLocked(l, st)
			case spec.Kind() == "gate" && st.Status == StepWaiting:
				e.ask(l, spec, st)
			}
		}
		_ = e.saveLocked(l)
		e.advanceLocked(ctx, l)
	}
	return failed
}

// OnTask is a task update. The event only wakes runs up: its step is read
// again from task.json, so a duplicate or one out of order changes
// nothing. key identifies the event (task, status and time).
func (e *Engine) OnTask(ctx context.Context, taskID, key string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, l := range e.sorted() {
		if l.r.Ended() {
			continue
		}
		for i := range l.r.Steps {
			st := &l.r.Steps[i]
			if st.TaskID == taskID && (st.Status == StepRunning || st.Status == StepWaiting) {
				if !l.r.seen(key) {
					e.syncTaskLocked(l, st)
					_ = e.saveLocked(l)
				}
			}
		}
		// Any task that ends frees room for steps that wait for some.
		e.advanceLocked(ctx, l)
	}
}

func (e *Engine) sorted() []*live {
	out := make([]*live, 0, len(e.runs))
	for _, l := range e.runs {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b *live) int { return strings.Compare(a.r.ID, b.r.ID) })
	return out
}

// syncTaskLocked sets a task step from task.json.
func (e *Engine) syncTaskLocked(l *live, st *Step) {
	t, ok := e.d.Task(st.TaskID)
	spec := l.spec(st.ID)
	switch {
	case !ok:
		st.Status, st.Code, st.Note = StepFailed, CodeTaskMissing, i18n.Sprintf("task %s isn't in the task store", st.TaskID)
	case t.Status == "approved":
		st.Status, st.Code, st.Note = StepDone, "", ""
	case t.Status == "reported", t.Status == "paused":
		st.Status = StepWaiting
		st.Note = i18n.Sprintf("task %s is %s: it is done when you /approve its merge", st.TaskID, t.Status)
	case t.Status == "working":
		st.Status = StepRunning
	case t.Status == "cancelled":
		st.Status, st.Code = StepCancelled, ""
	case t.Status == "failed" && isTransient(t.Err) && st.Attempts <= spec.Retries:
		st.Status, st.Note = StepPending, i18n.Sprintf("task %s failed (%s); trying again", st.TaskID, firstLine(t.Err))
	default:
		st.Status, st.Code, st.Note = StepFailed, "task_failed", firstLine(t.Err)
	}
}

// Answer is a person's answer to a waiting gate. Only a person answers:
// nothing in moons calls this for --auto-approve.
func (e *Engine) Answer(ctx context.Context, runID, stepID string, yes bool, note string) error {
	return e.AnswerAsked(ctx, runID, stepID, "", yes, note)
}

// AnswerAsked is Answer for a person who saw the gate ask as approval: a run
// resumed since asks again, and that one isn't answered. "" is any.
func (e *Engine) AnswerAsked(ctx context.Context, runID, stepID, approval string, yes bool, note string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, st, err := e.find(runID, stepID)
	if err != nil {
		return err
	}
	if l.spec(stepID).Kind() != "gate" || st.Status != StepWaiting {
		return &Error{CodeNotWaiting, i18n.Sprintf("step %s of %s isn't a gate waiting for an answer", stepID, runID)}
	}
	if approval != "" && approval != st.Approval {
		return &Error{CodeNotWaiting, i18n.Sprintf("step %s of %s asks again since you looked; nothing was answered", stepID, runID)}
	}
	ans := approve.No
	if yes {
		ans = approve.Yes
	}
	if _, err := e.d.Queue.Answer(st.Approval, ans, approve.ByUser, note); err != nil {
		return err
	}
	if yes {
		st.Status, st.Note = StepDone, ""
	} else {
		st.Status, st.Code, st.Note = StepFailed, CodeRejected, note
	}
	_ = e.saveLocked(l)
	e.advanceLocked(ctx, l)
	return nil
}

// Cancel ends a run: operations in flight are cancelled, its running tasks
// are cancelled through the supervisor (their work kept as wip), and its
// gates are withdrawn.
func (e *Engine) Cancel(ctx context.Context, runID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, ok := e.runs[runID]
	if !ok {
		return &Error{CodeUnknownRun, i18n.Sprintf("no run %s here", runID)}
	}
	if l.r.Ended() {
		return &Error{CodeRunEnded, i18n.Sprintf("run %s is %s already", runID, l.r.Status)}
	}
	var errs []string
	for i := range l.r.Steps {
		st := &l.r.Steps[i]
		switch {
		case st.Status == StepDone || st.Status == StepFailed:
			continue
		case st.TaskID != "" && (st.Status == StepRunning || st.Status == StepWaiting):
			if err := e.d.CancelTask(ctx, st.TaskID); err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", st.TaskID, err))
			}
		case st.Approval != "" && st.Status == StepWaiting:
			e.d.Queue.Withdraw(st.Approval)
		}
		if c := l.ops[st.ID]; c != nil {
			c()
		}
		st.Status = StepCancelled
	}
	l.r.Status = Cancelled
	_ = e.saveLocked(l)
	if len(errs) > 0 {
		return i18n.Errorf("run %s is cancelled, but: %s", runID, strings.Join(errs, "; "))
	}
	return nil
}

// Resume is a person's go-ahead for a stopped or failed run: its failed,
// blocked, unknown and cancelled steps are tried again.
func (e *Engine) Resume(ctx context.Context, runID string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, ok := e.runs[runID]
	if !ok {
		r, err := e.d.Store.Get(runID)
		if err != nil {
			return &Error{CodeUnknownRun, i18n.Sprintf("no run %s here", runID)}
		}
		w, err := e.d.Store.Spec(runID)
		if err != nil {
			return err
		}
		l = &live{r: r, w: w, ops: map[string]context.CancelFunc{}, told: map[string]bool{}}
		e.runs[runID] = l
	}
	n := 0
	for i := range l.r.Steps {
		st := &l.r.Steps[i]
		switch st.Status {
		case StepFailed, StepBlocked, StepUnknown, StepCancelled:
			if st.Approval != "" { // the gate asks anew: an old answer isn't for it
				st.Asked++
			}
			st.Status, st.Code, st.Note, st.Reruns = StepPending, "", "", 0
			st.TaskID, st.Approval = "", ""
			n++
		}
	}
	if n == 0 {
		return &Error{CodeNothingToRun, i18n.Sprintf("run %s has no step to try again", runID)}
	}
	l.r.Status = Running
	_ = e.saveLocked(l)
	e.advanceLocked(ctx, l)
	return nil
}

// Runs are the runs this process knows, newest first.
func (e *Engine) Runs() []Run {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := []Run{}
	for _, l := range e.runs {
		out = append(out, cloneRun(l.r))
	}
	slices.SortFunc(out, func(a, b Run) int {
		if c := b.CreatedAt.Compare(a.CreatedAt); c != 0 {
			return c
		}
		return strings.Compare(b.ID, a.ID)
	})
	return out
}

// Get is run id as this process has it.
func (e *Engine) Get(id string) (Run, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, ok := e.runs[id]
	if !ok {
		return Run{}, false
	}
	return cloneRun(l.r), true
}

func cloneRun(r Run) Run {
	r.Steps = slices.Clone(r.Steps)
	r.Seen = slices.Clone(r.Seen)
	return r
}

func (e *Engine) find(runID, stepID string) (*live, *Step, error) {
	l, ok := e.runs[runID]
	if !ok {
		return nil, nil, &Error{CodeUnknownRun, i18n.Sprintf("no run %s here", runID)}
	}
	st := l.r.step(stepID)
	if st == nil {
		return nil, nil, &Error{CodeUnknownStep, i18n.Sprintf("run %s has no step %s", runID, stepID)}
	}
	return l, st, nil
}

func (l *live) spec(id string) moonspec.WorkflowStep {
	for _, s := range l.w.Steps {
		if s.ID == id {
			return s
		}
	}
	return moonspec.WorkflowStep{}
}

// advanceLocked starts what is ready and works out the run's status.
func (e *Engine) advanceLocked(ctx context.Context, l *live) {
	if l.r.Ended() || l.r.Status == Stopped && !e.startable(l) {
		return
	}
	for changed := true; changed; {
		changed = false
		running := 0
		for _, st := range l.r.Steps {
			if st.Status == StepRunning {
				running++
			}
		}
		for i := range l.r.Steps {
			st := &l.r.Steps[i]
			if st.Status != StepPending {
				continue
			}
			ready, broken := true, ""
			for _, n := range l.spec(st.ID).Needs {
				switch l.r.step(n).Status {
				case StepDone:
				case StepFailed, StepBlocked, StepUnknown, StepCancelled:
					broken = n
				default:
					ready = false
				}
			}
			if broken != "" {
				st.Status, st.Code, st.Note = StepBlocked, CodeNeedsFailed, i18n.Sprintf("%s didn't succeed", broken)
				changed = true
				continue
			}
			if !ready {
				continue
			}
			kind := l.spec(st.ID).Kind()
			if kind != "gate" && running >= l.w.Parallel() {
				continue
			}
			if e.startLocked(ctx, l, st) {
				changed = true
				if st.Status == StepRunning {
					running++
				}
			}
		}
	}
	l.r.Status = e.statusOf(l)
	_ = e.saveLocked(l)
	if l.r.Ended() || l.r.Status == Stopped {
		e.tellOnce(l, "end:"+string(l.r.Status), e.summary(l))
	}
}

// startable reports whether some step can start now.
func (e *Engine) startable(l *live) bool {
	for _, st := range l.r.Steps {
		if st.Status == StepPending {
			return true
		}
	}
	return false
}

// statusOf is the run's status from its steps. A step that is paused,
// blocked or waiting never counts as done.
func (e *Engine) statusOf(l *live) Status {
	all, active, waiting, unknown, failed, cancelled := true, false, false, false, false, false
	for _, st := range l.r.Steps {
		if st.Status != StepDone {
			all = false
		}
		switch st.Status {
		case StepRunning, StepPending:
			active = true
		case StepWaiting:
			waiting = true
		case StepUnknown:
			unknown = true
		case StepFailed, StepBlocked:
			failed = true
		case StepCancelled:
			cancelled = true
		}
	}
	switch {
	case all:
		return Done
	case active && e.anyRunning(l):
		return Running
	case waiting:
		return Waiting
	case active:
		return Running // a step waits for room (tasks.max_running)
	case unknown:
		return Stopped
	case cancelled && !failed:
		return Cancelled
	}
	return Failed
}

func (e *Engine) anyRunning(l *live) bool {
	for _, st := range l.r.Steps {
		if st.Status == StepRunning {
			return true
		}
	}
	return false
}

// startLocked starts one ready step; false when it can't start yet.
func (e *Engine) startLocked(ctx context.Context, l *live, st *Step) bool {
	spec := l.spec(st.ID)
	switch spec.Kind() {
	case "op":
		st.Status, st.Code, st.Note = StepRunning, "", ""
		st.Attempts++
		_ = e.saveLocked(l) // running before it runs: a stop now is seen on restore
		opCtx, cancel := context.WithCancel(e.baseCtx)
		l.ops[st.ID] = cancel
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			res := e.d.RunOp(opCtx, spec)
			cancel()
			e.mu.Lock()
			defer e.mu.Unlock()
			delete(l.ops, spec.ID)
			e.onOpLocked(context.WithoutCancel(ctx), l, spec, res)
		}()
		return true
	case "task":
		st.Attempts++
		id, err := e.d.StartTask(ctx, l.r.ID, spec)
		if err != nil {
			if strings.Contains(err.Error(), "too_many_tasks") {
				st.Attempts-- // waits for room: the next task update tries again
				return false
			}
			st.Status, st.Code, st.Note = StepFailed, CodeStartFailed, err.Error()
			return true
		}
		st.Status, st.TaskID, st.Code, st.Note = StepRunning, id, "", ""
		return true
	}
	return e.gateLocked(ctx, l, spec, st)
}

// gateLocked asks a gate, once the operations it requires are about the
// files as they are now. Stale ones that only read run once more.
func (e *Engine) gateLocked(ctx context.Context, l *live, spec moonspec.WorkflowStep, st *Step) bool {
	if len(spec.Require) > 0 {
		var runs []string
		for _, r := range spec.Require {
			runs = append(runs, l.r.step(r).OpRun)
		}
		if res := e.d.Current(ctx, runs); res.Status != "success" {
			allRead := true
			for _, r := range spec.Require {
				if _, ro := e.d.ReadOnly(l.spec(r).Op); !ro {
					allRead = false
				}
			}
			if allRead && st.Reruns == 0 {
				st.Reruns++
				for _, r := range spec.Require {
					rs := l.r.step(r)
					rs.Status, rs.OpRun, rs.Attempts = StepPending, "", 0
				}
				st.Note = i18n.Sprintf("the evidence for this gate isn't current (%s); its operations run again", res.Code)
				return true
			}
			st.Status, st.Code = StepBlocked, CodeStale
			st.Note = i18n.Sprintf("the evidence for this gate isn't current: %s %s", res.Code, res.Message)
			return true
		}
	}
	st.Status = StepWaiting
	e.ask(l, spec, st)
	return true
}

// gateID is a gate's approval id: the same for the same run, step, reruns and
// earlier questions, so it is asked again with it after a restart.
func gateID(run, step string, reruns, asked int) string {
	key := fmt.Sprintf("%s\x00%s\x00%d", run, step, reruns)
	if asked > 0 {
		key += fmt.Sprintf("\x00%d", asked)
	}
	sum := sha256.Sum256([]byte(key))
	return "a_" + hex.EncodeToString(sum[:6])
}

func (e *Engine) ask(l *live, spec moonspec.WorkflowStep, st *Step) {
	st.Approval = gateID(l.r.ID, st.ID, st.Reruns, st.Asked)
	summary := i18n.Sprintf("workflow %s (%s), step %s: %s", l.r.Workflow, l.r.ID, st.ID, spec.Gate)
	e.d.Queue.Put(approve.Approval{ID: st.Approval, Kind: approve.KindWorkflowGate, Run: l.r.ID, Summary: summary})
	e.tellOnce(l, "gate:"+st.Approval, summary+"\n"+i18n.Sprintf("/workflow approve %s %s, or /workflow reject %s %s <why> (request %s)", l.r.ID, st.ID, l.r.ID, st.ID, st.Approval))
}

// onOpLocked takes an operation's result.
func (e *Engine) onOpLocked(ctx context.Context, l *live, spec moonspec.WorkflowStep, res OpResult) {
	st := l.r.step(spec.ID)
	if st == nil || st.Status != StepRunning { // cancelled meanwhile
		return
	}
	st.OpRun = res.RunID
	_, ro := e.d.ReadOnly(spec.Op)
	switch res.Status {
	case "success":
		st.Status, st.Code, st.Note = StepDone, "", ""
	case "timed_out":
		if ro && st.Attempts <= spec.Retries {
			st.Status, st.Note = StepPending, i18n.Sprintf("%s timed out; trying again", spec.Op)
		} else {
			st.Status, st.Code, st.Note = StepFailed, res.Code, res.Message
		}
	case "failed":
		st.Status, st.Code, st.Note = StepFailed, res.Code, res.Message
	case "cancelled":
		st.Status, st.Code = StepCancelled, res.Code
	case "denied", "blocked", "unsupported":
		st.Status, st.Code, st.Note = StepBlocked, res.Code, res.Message
	default: // unknown: it may or may not have had its effect
		st.Status, st.Code, st.Note = StepUnknown, res.Code, res.Message
	}
	_ = e.saveLocked(l)
	e.advanceLocked(ctx, l)
}

func (e *Engine) tellOnce(l *live, key, text string) {
	if l.told[key] {
		return
	}
	l.told[key] = true
	e.d.Tell(l.r.Chat, l.r.ID, text)
}

// summary is one line per step.
func (e *Engine) summary(l *live) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s", i18n.Sprintf("workflow %s (%s) is %s", l.r.Workflow, l.r.ID, l.r.Status))
	for _, st := range l.r.Steps {
		fmt.Fprintf(&b, "\n  %s: %s", st.ID, st.Status)
		if st.Code != "" {
			fmt.Fprintf(&b, " (%s)", st.Code)
		}
		if st.Note != "" {
			fmt.Fprintf(&b, " %s", firstLine(st.Note))
		}
	}
	return b.String()
}

// Summary is the run's state, one line per step.
func (e *Engine) Summary(id string) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	l, ok := e.runs[id]
	if !ok {
		return "", false
	}
	return e.summary(l), true
}

func (e *Engine) saveLocked(l *live) error {
	l.r.Seq++
	l.r.UpdatedAt = e.d.Now().UTC()
	return e.d.Store.Save(l.r)
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 200 {
		s = s[:200]
	}
	return s
}

// Error is a workflow error with a code.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Code + ": " + e.Message }

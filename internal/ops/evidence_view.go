package ops

import (
	"context"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// SavedRun is a kept run in a list for a person. Err says why it can't be
// read; At is then its file's time, which nothing vouches for.
type SavedRun struct {
	ID, Operation, Task string
	Status              Status
	At                  time.Time
	Snapshot            *Snapshot
	Log                 bool
	Err                 *Error
}

// SavedRuns lists the newest n kept runs, the ones that can't be read too, and
// says how many there are.
func (d Deps) SavedRuns(ctx context.Context, n int) (list []SavedRun, total int, err error) {
	if d.Runs == nil {
		return nil, 0, nil
	}
	files, total, err := d.Runs.Newest(n)
	if err != nil {
		return nil, 0, err
	}
	for _, f := range files {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		_, res, at, e := d.load(f.ID)
		if e != nil {
			list = append(list, SavedRun{ID: f.ID, At: f.At, Err: e})
			continue
		}
		list = append(list, SavedRun{ID: f.ID, At: at, Operation: res.Operation, Task: res.TaskID, Status: res.Status, Snapshot: res.Snapshot, Log: res.Log != nil})
	}
	return list, total, nil
}

// ReadRun is run.read for a person. It isn't a run, so nothing is saved.
func (d Deps) ReadRun(ctx context.Context, id string, log bool, offset int) (ReadOutput, *Error) {
	job, no := d.runRead(ctx, readInput{Run: id, Log: log, Offset: offset})
	if no != nil {
		return ReadOutput{}, orUnread(*no)
	}
	o := job.Run(ctx)
	out, ok := o.Output.(ReadOutput)
	if !ok || o.Err != nil {
		return ReadOutput{}, orUnread(o)
	}
	if offset > 0 && offset >= out.Bytes {
		return ReadOutput{}, &Error{Code: CodeInvalidInput, Message: i18n.T("this page isn't there any more; read the run again")}
	}
	return out, nil
}

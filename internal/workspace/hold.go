package workspace

import (
	"context"
	"os"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// ErrMoved means that a project's folder isn't the repository it was when the
// workspace took it: stop writing.
var ErrMoved = i18n.Sentinel("this folder isn't the repository the workspace started with any more; nothing was written. Check the folder, then start the workspace again")

// Hold is a workspace's hold on one project: the repository's lock, and what
// the repository was when it was taken.
type Hold struct {
	lock        *Lock
	r           Resolver
	p           Project
	dir, common os.FileInfo
}

// Hold takes p for a workspace. stateDir is moons' private state folder.
func (r Resolver) Hold(ctx context.Context, stateDir string, p *Project) (*Hold, error) {
	if !p.OK() {
		return nil, i18n.Errorf("project %s can't be used", p.ID)
	}
	h := &Hold{r: r, p: *p}
	var err error
	if h.dir, err = os.Stat(p.Dir); err != nil {
		return nil, err
	}
	if h.common, err = os.Stat(p.commonDir); err != nil {
		return nil, err
	}
	if h.lock, err = LockAlone(stateDir, p.RepositoryID); err != nil {
		return nil, err
	}
	if err := h.Check(ctx); err != nil { // it changed since it was resolved
		h.Close()
		return nil, err
	}
	return h, nil
}

// Still is the part of Check that costs nothing: the lock is ours and the
// folders are the same ones.
func (h *Hold) Still() error {
	if err := h.lock.Check(); err != nil {
		return err
	}
	for path, was := range map[string]os.FileInfo{h.p.Dir: h.dir, h.p.commonDir: h.common} {
		if now, err := os.Stat(path); err != nil || !os.SameFile(was, now) {
			return ErrMoved
		}
	}
	return nil
}

// Check says whether the project may still be written to. Call it right before
// a write. It compares origin with what it was at the start, so a repository
// that was exchanged is noticed also when the file declares no remote.
func (h *Hold) Check(ctx context.Context) error {
	if err := h.Still(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, perProject)
	defer cancel()
	in, err := gitinspect.Open(ctx, h.p.Dir, h.r.LookPath, h.r.Getenv)
	if err != nil {
		return err
	}
	id, err := in.RepositoryID(ctx)
	if err != nil {
		return err
	}
	origin, err := in.Origin(ctx)
	if err != nil {
		return err
	}
	if id != h.p.RepositoryID || normalRemote(origin) != h.p.origin {
		return ErrMoved
	}
	return nil
}

// Watch calls lost once, when Still fails, until ctx ends.
func (h *Hold) Watch(ctx context.Context, every time.Duration, lost func(error)) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if err := h.Still(); err != nil {
				lost(err)
				return
			}
		}
	}
}

// Close lets go of the project.
func (h *Hold) Close() { _ = h.lock.Close() }

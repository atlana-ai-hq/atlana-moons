package cli

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// shareRepository joins the repository's lock (ADR 0013) for as long as this
// process may write to it. Ordinary sessions share it, so they run side by
// side as before; only a workspace needs it alone. ok is false, and the person
// is told, when a workspace has it.
//
// What keeps the lock from working (no Git, a disk that can't lock files) is
// logged and doesn't stop anyone: people without a workspace don't need it.
func (a *App) shareRepository(log *slog.Logger) (release func(), ok bool) {
	none := func() {}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	id, err := a.repositoryID(ctx)
	if e := (*gitinspect.Error)(nil); errors.As(err, &e) && e.Code == gitinspect.CodeNotAGitRepo {
		return none, true // moons can chat in any folder; there is nothing to lock
	}
	if err != nil {
		log.Warn("no repository lock", "err", err.Error())
		return none, true
	}
	l, err := workspace.LockShared(a.Env.LogDir, id)
	if errors.Is(err, workspace.ErrBusy) {
		a.errorf(i18n.T("a moons workspace is using this repository. Run `moons attach` in the project's folder to open its moons, or stop the workspace first"))
		return none, false
	}
	if err != nil {
		log.Warn("no repository lock", "err", err.Error())
		return none, true
	}
	return func() { _ = l.Close() }, true
}

func (a *App) repositoryID(ctx context.Context) (string, error) {
	in, err := gitinspect.Open(ctx, a.Env.Cwd, a.lookPath(), a.Env.Getenv)
	if err != nil {
		return "", err
	}
	return in.RepositoryID(ctx)
}

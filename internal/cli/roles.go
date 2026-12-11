package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"text/tabwriter"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

func (a *App) worktrees() *worktree.Manager {
	return &worktree.Manager{Root: a.Env.Cwd, LookPath: a.Env.LookPath, Run: a.Env.Run}
}

// roles is `moons roles assign|release|status` (US-26): which worker works in
// which git worktree. A running session sees a change on the moon's next turn.
func (a *App) roles(args []string) int {
	if len(args) > 0 {
		switch args[0] {
		case "assign":
			return a.rolesAssign(args[1:])
		case "release":
			return a.rolesRelease(args[1:])
		case "status":
			return a.rolesStatus(args[1:])
		}
	}
	a.errorf(i18n.T("usage: moons roles assign <moon> --stream <id> | release <moon> | status [--json]"))
	return ExitInvalid
}

func (a *App) rolesAssign(args []string) int {
	fs := flag.NewFlagSet("roles assign", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	stream := fs.String("stream", "", i18n.T("the stream to work on, such as us-26-s1"))
	name, rest := splitFirst(args)
	if err := fs.Parse(rest); err != nil || name == "" || *stream == "" || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons roles assign <moon> --stream <id>"))
		return ExitInvalid
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	var spec *moonspec.Moon
	for _, l := range res.Moons {
		if l.Moon.Name == name {
			if !l.Valid {
				a.errorf(i18n.Sprintf("moon %s is invalid; run `moons validate` for details", name))
				return ExitInvalid
			}
			spec = &l.Moon
		}
	}
	if spec == nil {
		a.errorf(i18n.Sprintf("no moon named %s", name))
		return ExitInvalid
	}
	if !spec.RoleEnforced() || spec.EffectiveRole() != moonspec.RoleWorker {
		a.errorf(i18n.Sprintf("only a worker gets a worktree; set `role: worker` in the moon.yaml of %s", name))
		return ExitInvalid
	}
	t, err := a.worktrees().Add(context.Background(), name, *stream)
	if err != nil {
		return a.worktreeError(err)
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("%s works on stream %s in %s (branch %s)", name, t.StreamID, t.Dir, t.Branch))
	return ExitOK
}

func (a *App) rolesRelease(args []string) int {
	if len(args) != 1 || args[0] == "" || args[0][0] == '-' {
		a.errorf(i18n.T("usage: moons roles release <moon>"))
		return ExitInvalid
	}
	t, err := a.worktrees().Remove(context.Background(), args[0])
	if err != nil {
		return a.worktreeError(err)
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("removed the worktree of %s; its commits are on branch %s", t.Moon, t.Branch))
	return ExitOK
}

func (a *App) rolesStatus(args []string) int {
	fs := flag.NewFlagSet("roles status", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	if err := fs.Parse(args); err != nil || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons roles status [--json]"))
		return ExitInvalid
	}
	type row struct {
		Moon   string `json:"moon"`
		Stream string `json:"stream_id"`
		Branch string `json:"branch"`
		Path   string `json:"path"`
		Error  string `json:"error,omitempty"`
	}
	rows := []row{}
	for _, t := range a.worktrees().List() {
		r := row{Moon: t.Moon, Stream: t.StreamID, Branch: t.Branch, Path: t.Path}
		if _, _, err := a.worktrees().Active(context.Background(), t.Moon); err != nil {
			r.Error = err.Error()
		}
		rows = append(rows, r)
	}
	if *asJSON {
		a.printJSON(rows)
		return ExitOK
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("no worker has a worktree; give one with `moons roles assign <moon> --stream <id>`"))
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("MOON\tSTREAM\tBRANCH\tWORKTREE"))
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", r.Moon, r.Stream, r.Branch, r.Path)
	}
	tw.Flush()
	for _, r := range rows {
		if r.Error != "" {
			a.errorf(r.Error)
		}
	}
	return ExitOK
}

func (a *App) worktreeError(err error) int {
	a.errorf(err.Error())
	var e *worktree.Error
	if errors.As(err, &e) && e.Code == worktree.CodeConflict {
		return ExitInvalid
	}
	return ExitError
}

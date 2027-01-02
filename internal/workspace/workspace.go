// Package workspace finds the repositories a moons-workspace.yaml lists
// (US-54, docs/adr/0013-workspace.md), and has the lock that lets one
// workspace write to a repository.
//
// Finding them only reads: nothing is cloned, fetched, created or run, and no
// folder that isn't listed is looked at.
package workspace

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// Codes of a project that can't be used, and of the warnings.
const (
	CodePathInvalid   = "path_invalid"         // not a path below the workspace
	CodePathMissing   = "path_missing"         // no such folder
	CodePathOutside   = "path_outside"         // a link leads out of the workspace
	CodeNotTop        = "not_a_repository_top" // not the top folder of a repository
	CodeGitDirOutside = "git_folder_outside"   // a worktree of a repository elsewhere
	CodeSameRepo      = "same_repository"
	CodeOverlap       = "repositories_overlap"
	CodeWrongRemote   = "wrong_remote"
	CodeSameRemote    = "same_remote" // a warning
)

// perProject is how long Git may take for one repository.
const perProject = 20 * time.Second

// Project is one listed repository, as found.
type Project struct {
	ID       string
	Declared moonspec.WorkspaceProject
	// Dir is the repository's real folder, and PlanDir the plan's. They are ""
	// when they were refused or aren't set.
	Dir, PlanDir string
	// RepositoryID identifies the repository on this machine; its worktrees
	// share it.
	RepositoryID string
	Issues       []moonspec.Issue // why it can't be used
	Warnings     []moonspec.Issue

	git       *gitinspect.Inspector
	commonDir string
	origin    string // without user or password
}

// OK reports whether the project can be used.
func (p *Project) OK() bool { return len(p.Issues) == 0 }

// Git reads the project's repository. It is nil when Git couldn't open it.
func (p *Project) Git() *gitinspect.Inspector { return p.git }

func (p *Project) refuse(field, code, msg string) {
	p.Issues = append(p.Issues, p.issue(field, code, msg))
}

func (p *Project) issue(field, code, msg string) moonspec.Issue {
	return moonspec.Issue{File: moonspec.WorkspaceFile, Field: "projects." + p.ID + "." + field, Code: code, Message: msg}
}

// Resolver finds the projects of a workspace.
type Resolver struct {
	LookPath func(string) (string, error)
	Getenv   func(string) string
}

// Resolve checks every project of w, whose file is in root. One that is
// refused never hides another. They come sorted by ID.
func (r Resolver) Resolve(ctx context.Context, root string, w *moonspec.Workspace) ([]*Project, error) {
	real, err := realPath(root)
	if err != nil {
		return nil, err
	}
	var list []*Project
	for _, id := range slices.Sorted(maps.Keys(w.Projects)) {
		p := &Project{ID: id, Declared: w.Projects[id]}
		list = append(list, p)
		r.resolve(ctx, real, p)
	}
	compare(list)
	return list, nil
}

func (r Resolver) resolve(ctx context.Context, root string, p *Project) {
	if p.Declared.Plan != "" {
		p.PlanDir = p.folder(root, "plan", p.Declared.Plan)
	}
	dir := p.folder(root, "path", p.Declared.Path)
	if dir == "" {
		return
	}
	p.Dir = dir
	ctx, cancel := context.WithTimeout(ctx, perProject)
	defer cancel()
	in, err := gitinspect.Open(ctx, dir, r.LookPath, r.Getenv)
	if err != nil {
		code := gitinspect.CodeInspectError
		msg := err.Error()
		if e := (*gitinspect.Error)(nil); errors.As(err, &e) {
			code, msg = e.Code, e.Message
			if e.Code == gitinspect.CodeNotAGitRepo {
				msg = i18n.T("it isn't a Git repository")
			}
		}
		p.refuse("path", code, msg)
		return
	}
	if !in.AtTop() {
		p.refuse("path", CodeNotTop, i18n.T("it is inside a repository, not its top folder"))
		return
	}
	failed := func(err error) { p.refuse("path", gitinspect.CodeInspectError, err.Error()) }
	if p.commonDir, err = in.CommonDir(ctx); err != nil {
		failed(err)
		return
	}
	if p.commonDir, err = realPath(p.commonDir); err != nil {
		failed(err)
		return
	}
	if !within(root, p.commonDir) {
		p.refuse("path", CodeGitDirOutside, i18n.T("its Git folder is outside the workspace: it is a worktree of a repository somewhere else"))
		return
	}
	if p.RepositoryID, err = in.RepositoryID(ctx); err != nil {
		failed(err)
		return
	}
	origin, err := in.Origin(ctx)
	if err != nil {
		failed(err)
		return
	}
	p.git, p.origin = in, normalRemote(origin)
	if want := p.Declared.Remote; want != "" && normalRemote("https://"+want) != p.origin {
		found := p.origin
		if found == "" {
			found = i18n.T("none")
		}
		p.refuse("remote", CodeWrongRemote, i18n.Sprintf("this repository's origin is another one (%s)", found))
	}
}

// folder is the real folder that rel names below root, or "" when it is
// refused.
func (p *Project) folder(root, field, rel string) string {
	local := filepath.FromSlash(rel)
	if !filepath.IsLocal(local) || filepath.Clean(local) == "." {
		p.refuse(field, CodePathInvalid, i18n.T("use a folder below the workspace folder, without .."))
		return ""
	}
	dir, err := realPath(filepath.Join(root, local))
	if errors.Is(err, fs.ErrNotExist) {
		p.refuse(field, CodePathMissing, i18n.Sprintf("there is no folder %s", rel))
		return ""
	}
	if err != nil {
		p.refuse(field, CodePathInvalid, err.Error())
		return ""
	}
	if dir == root || !within(root, dir) {
		p.refuse(field, CodePathOutside, i18n.Sprintf("%s leads outside the workspace folder", rel))
		return ""
	}
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		p.refuse(field, CodePathMissing, i18n.Sprintf("%s isn't a folder", rel))
		return ""
	}
	return dir
}

// compare refuses what two projects can't be together. Both are named, because
// moons can't know which one was meant.
func compare(list []*Project) {
	for i, a := range list {
		for _, b := range list[i+1:] {
			if a.Dir == "" || b.Dir == "" {
				continue
			}
			both := func(code, format string) {
				a.refuse("path", code, i18n.Sprintf(format, b.ID))
				b.refuse("path", code, i18n.Sprintf(format, a.ID))
			}
			switch {
			case sameFile(a.Dir, b.Dir), a.commonDir != "" && b.commonDir != "" && sameFile(a.commonDir, b.commonDir):
				both(CodeSameRepo, i18n.T("it is the same repository as %s"))
			case within(a.Dir, b.Dir) || within(b.Dir, a.Dir):
				both(CodeOverlap, i18n.T("one of it and %s is inside the other"))
			case a.origin != "" && a.origin == b.origin:
				for _, x := range [][2]*Project{{a, b}, {b, a}} {
					x[0].Warnings = append(x[0].Warnings, x[0].issue("path", CodeSameRemote,
						i18n.Sprintf("%s is another copy of the same remote", x[1].ID)))
				}
			}
		}
	}
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// realPath follows links.
func realPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// within reports whether p is dir or is below it. It compares folders, not
// names, so it also holds where names ignore case.
func within(dir, p string) bool {
	d, err := os.Stat(dir)
	if err != nil {
		return false
	}
	for {
		if fi, err := os.Stat(p); err == nil && os.SameFile(d, fi) {
			return true
		}
		up := filepath.Dir(p)
		if up == p {
			return false
		}
		p = up
	}
}

// normalRemote is a remote's address as host/path, without scheme, user,
// password or .git. What isn't an address on a host, such as a folder, gives
// "" and is never printed.
func normalRemote(s string) string {
	s = strings.TrimSpace(s)
	rest, hasScheme := s, false
	if scheme, after, ok := strings.Cut(s, "://"); ok {
		if strings.EqualFold(scheme, "file") {
			return ""
		}
		rest, hasScheme = after, true
	}
	var host, path string
	if hasScheme {
		host, path, _ = strings.Cut(rest, "/")
	} else {
		var ok bool // git@host:owner/repo
		if host, path, ok = strings.Cut(rest, ":"); !ok || strings.ContainsAny(host, `/\`) || len(host) < 2 {
			return ""
		}
	}
	if i := strings.LastIndex(host, "@"); i >= 0 {
		host = host[i+1:]
	}
	path, _, _ = strings.Cut(path, "?")
	path, _, _ = strings.Cut(path, "#")
	path = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if host == "" || path == "" || strings.Contains(path, "@") {
		return ""
	}
	host = strings.ToLower(host)
	if host == "github.com" || host == "ssh.github.com:443" { // its names ignore case
		host, path = "github.com", strings.ToLower(path)
	}
	return host + "/" + path
}

// Package role decides what a moon may do by its role (US-25).
//
// Moons never edit files themselves: what can change the project is a
// declared script or an MCP tool, and both are separate programs. So the gate
// works on whole scripts and tools: a moon with a role in its file may use
// only those marked read_only, and whatever isn't marked counts as writing.
// The mark is the author's word; the gate can't check it. A moon without a
// role in its file isn't limited.
//
// The Basalto memory server is outside the gate: it writes to the user's
// memory, not to the project.
package role

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// CodeDenied is the stable code of a DeniedError.
const CodeDenied = "role_denied"

// DeniedError is an action the moon's role doesn't allow.
type DeniedError struct{ Message string }

func (e *DeniedError) Error() string { return CodeDenied + ": " + e.Message }

func denied(msg string) error { return &DeniedError{Message: msg} }

// Gate holds one moon's limits.
type Gate struct {
	Role     moonspec.Role
	Enforced bool
	// Root is the project root; "" denies every checked path.
	Root string
	// Worktree is the project folder in the worker's git worktree (US-26); ""
	// means none.
	Worktree string
}

// For returns the gate of m in the project at root.
func For(m moonspec.Moon, root string) Gate {
	return Gate{Role: m.EffectiveRole(), Enforced: m.RoleEnforced(), Root: root}
}

// limited reports whether the moon may use only what is marked read_only: any
// enforced role, except a worker that has its worktree.
// Limited reports whether the role keeps the moon to changing nothing: any
// role but a worker in its worktree, once the file sets a role.
func (g Gate) Limited() bool { return g.limited() }

func (g Gate) limited() bool {
	return g.Enforced && (g.Role != moonspec.RoleWorker || g.Worktree == "")
}

// CheckScript reports whether the moon may run s.
func (g Gate) CheckScript(s moonspec.Script) error {
	if !g.limited() || s.ReadOnly {
		return nil
	}
	return denied(i18n.Sprintf("a %s moon can't run script %s: it isn't marked read_only", g.Role, s.Name))
}

// CheckTool reports whether the moon may call tool of srv. The allow list is
// checked elsewhere.
func (g Gate) CheckTool(srv moonspec.MCPServer, tool string) error {
	if !g.limited() || slices.Contains(srv.ReadOnly, tool) {
		return nil
	}
	return denied(i18n.Sprintf("a %s moon can't use tool %s: it isn't marked read_only", g.Role, tool))
}

// Tools returns the tools of srv the moon may call without asking, as an
// allow list. For a limited moon it is never empty when err is nil: an empty
// list would mean every tool.
func (g Gate) Tools(srv moonspec.MCPServer) ([]string, error) {
	if !g.limited() {
		return srv.Allow, nil
	}
	var out []string
	for _, t := range srv.ReadOnly {
		if len(srv.Allow) == 0 || slices.Contains(srv.Allow, t) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return nil, denied(i18n.Sprintf("a %s moon can't use MCP server %s: none of its allowed tools is marked read_only", g.Role, srv.Server))
	}
	return out, nil
}

// CheckWritePath reports whether the moon may write to the absolute path p:
// a worker inside its worktree, an orchestrator in .moons/state/roles, a
// watcher nowhere. Symbolic links are followed first.
func (g Gate) CheckWritePath(p string) error {
	if !g.Enforced {
		return nil
	}
	base := ""
	switch g.Role {
	case moonspec.RoleWorker:
		if g.Worktree == "" {
			return g.noWorktree()
		}
		base = g.Worktree
	case moonspec.RoleOrchestrator:
		if g.Root != "" {
			base = filepath.Join(g.Root, ".moons", "state", "roles")
		}
	}
	if base == "" || !under(g.Root, base, p) {
		return denied(i18n.Sprintf("a %s moon can't write to %s", g.Role, p))
	}
	return nil
}

// WorkingDir is the folder the moon works in: the worktree of a worker, the
// project root for the others.
func (g Gate) WorkingDir() (string, error) {
	if !g.Enforced || g.Role != moonspec.RoleWorker {
		return g.Root, nil
	}
	if g.Worktree == "" {
		return "", g.noWorktree()
	}
	return g.Worktree, nil
}

func (g Gate) noWorktree() error {
	return denied(i18n.Sprintf("a %s moon can't write until it has a worktree", g.Role))
}

// under reports whether p is strictly inside base once links are followed.
// Links above root are the user's own; inside the project, base itself must
// not be a link, or it could point the writes anywhere.
func under(root, base, p string) bool {
	if !filepath.IsAbs(p) || !filepath.IsAbs(base) || slices.Contains(strings.Split(filepath.ToSlash(p), "/"), "..") {
		return false
	}
	want, err := filepath.EvalSymlinks(base)
	if rel, rerr := filepath.Rel(root, base); root != "" && rerr == nil && filepath.IsLocal(rel) {
		realRoot, rootErr := filepath.EvalSymlinks(root)
		if rootErr != nil {
			return false
		}
		want, err = filepath.Join(realRoot, rel), nil
	}
	if err != nil {
		return false
	}
	got, err := resolve(p)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(want, got)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

// resolve follows the links of the part of p that exists. A link that can't
// be followed is an error: writing through it would create its target.
func resolve(p string) (string, error) {
	p = filepath.Clean(p)
	rest := ""
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			return filepath.Join(real, rest), nil
		}
		if _, lerr := os.Lstat(p); !errors.Is(lerr, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(p)
		if parent == p {
			return "", err
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

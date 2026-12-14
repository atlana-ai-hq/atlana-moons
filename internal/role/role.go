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
	// Custom is the moon's custom role (US-34): Role is then its base, Name
	// its own name, and only the tools and scripts it lists may be used.
	Custom *moonspec.CustomRole
	// Name is the role named in messages; "" means Role.
	Name moonspec.Role
}

// For returns the gate of m in the project at root.
func For(m moonspec.Moon, root string) Gate {
	return Gate{Role: m.EffectiveRole(), Enforced: m.RoleEnforced(), Root: root, Custom: m.Custom, Name: m.RoleName()}
}

func (g Gate) name() moonspec.Role {
	if g.Name != "" {
		return g.Name
	}
	return g.Role
}

// Limited reports whether the role keeps the moon to changing nothing: any
// role but a worker in its worktree, once the file sets a role.
func (g Gate) Limited() bool { return g.limited() }

func (g Gate) limited() bool {
	return g.Enforced && (g.Role != moonspec.RoleWorker || g.Worktree == "" || g.Custom != nil && g.Custom.Limited())
}

// custom reports whether a custom role narrows the moon.
func (g Gate) custom() bool { return g.Enforced && g.Custom != nil }

// CheckScript reports whether the moon may run s.
func (g Gate) CheckScript(s moonspec.Script) error {
	if g.limited() && !s.ReadOnly {
		return denied(i18n.Sprintf("a %s moon can't run script %s: it isn't marked read_only", g.name(), s.Name))
	}
	if g.custom() && !g.Custom.AllowsScript(s.Name) {
		return denied(i18n.Sprintf("a %s moon can't run script %s: its role doesn't list it", g.name(), s.Name))
	}
	return nil
}

// CheckTool reports whether the moon may call tool of srv. The allow list is
// checked elsewhere.
func (g Gate) CheckTool(srv moonspec.MCPServer, tool string) error {
	if g.limited() && !slices.Contains(srv.ReadOnly, tool) {
		return denied(i18n.Sprintf("a %s moon can't use tool %s: it isn't marked read_only", g.name(), tool))
	}
	if g.custom() && !g.Custom.AllowsTool(srv.Server, tool) {
		return denied(i18n.Sprintf("a %s moon can't use tool %s: its role doesn't list it", g.name(), tool))
	}
	return nil
}

// Tools returns the tools of srv the moon may call without asking, as an
// allow list. For a limited moon it is never empty when err is nil: an empty
// list would mean every tool.
func (g Gate) Tools(srv moonspec.MCPServer) ([]string, error) {
	if !g.limited() && !g.custom() {
		return srv.Allow, nil
	}
	// The candidates: the read_only tools of a limited moon, else the allow
	// list, else (every tool allowed) the ones the custom role lists.
	cands := srv.Allow
	if g.limited() {
		cands = srv.ReadOnly
	} else if len(cands) == 0 {
		for _, t := range g.Custom.Tools {
			if s, tool, _ := strings.Cut(t, "/"); s == srv.Server {
				cands = append(cands, tool)
			}
		}
	}
	var out []string
	for _, t := range cands {
		if (len(srv.Allow) == 0 || slices.Contains(srv.Allow, t)) && (!g.custom() || g.Custom.AllowsTool(srv.Server, t)) {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		if !g.limited() {
			return nil, denied(i18n.Sprintf("a %s moon can't use MCP server %s: its role lists none of its tools", g.name(), srv.Server))
		}
		return nil, denied(i18n.Sprintf("a %s moon can't use MCP server %s: none of its allowed tools is marked read_only", g.name(), srv.Server))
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
		return denied(i18n.Sprintf("a %s moon can't write to %s", g.name(), p))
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
	return denied(i18n.Sprintf("a %s moon can't write until it has a worktree", g.name()))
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

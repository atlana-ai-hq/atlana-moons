package scripts

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// Request asks the user whether a script may run, an MCP server may start
// (MCP is set) or a local API endpoint may get the transcript (Endpoint is
// set). All three go through the same Approver, so the TUI and attached
// clients answer them the same way.
type Request struct {
	Moon     string
	Script   Script
	MCP      *MCPRequest `json:",omitempty"`
	Endpoint string      `json:",omitempty"`
	Hash     string
	Changed  bool // a different hash was approved before
}

// Approver decides whether a new or changed script may run. It may block
// (the TUI waits for the user); it should return when ctx is done.
type Approver func(ctx context.Context, req Request) (bool, error)

// Approvals stores approved hashes per moon (*store.Store implements it).
type Approvals interface {
	LoadApprovals(moon string) (map[string]string, error)
	SaveApprovals(moon string, approved map[string]string) error
}

// Ran is one script considered for a turn.
type Ran struct {
	Script   Script
	Result   Result
	Declined bool    // the user didn't approve it; it didn't run
	Note     string  // why it didn't run, if it didn't
	Refusal  Refusal `json:",omitempty"` // the kind of Note, for code that decides on it
}

// Refusal says what stopped a script that didn't run.
type Refusal string

// Refusals.
const (
	RefusedByCheck   Refusal = "check"        // Gate.Check, for example the moon's role
	RefusedUnasked   Refusal = "not_approved" // new or changed, and nobody could be asked
	RefusedByUser    Refusal = "declined"
	RefusedUnsafe    Refusal = "unsafe"    // it left the moon folder or changed after its approval
	RefusedApprovals Refusal = "approvals" // the approvals can't be read, or asking failed
)

// Gate runs a moon's declared scripts for a turn, asking for approval when a
// script is new or changed. It only ever runs scripts from Scripts.
type Gate struct {
	Moon      string
	Scripts   []Script
	Runner    Runner
	Approvals Approvals
	Approve   Approver // nil declines every unapproved script
	// Check, when set, can refuse a script before anyone is asked (US-25: the
	// moon's role). An approval never overrides it.
	Check func(Script) error
	// StateDir, when inside the moon folder, is left out of the hash.
	StateDir string

	mu sync.Mutex
}

// stopwords are left out when `when` is matched against the input.
var stopwords = map[string]bool{
	"about": true, "after": true, "always": true, "asking": true, "before": true,
	"each": true, "every": true, "from": true, "into": true, "model": true,
	"that": true, "the": true, "them": true, "then": true, "this": true,
	"turn": true, "when": true, "with": true, "user": true, "asks": true,
}

// Keywords returns the words of a `when` that select a script: words of
// four or more letters that aren't stopwords.
func Keywords(when string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(strings.ToLower(when), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_'
	}) {
		if len([]rune(w)) >= 4 && !stopwords[w] {
			out = append(out, w)
		}
	}
	return out
}

// Matches decides whether s runs for this input. The rule is simple on
// purpose: a script with no `when` (or no keywords in it) runs on every
// turn; otherwise it runs when the input names the script or contains one of
// the `when` keywords (case-insensitive).
func Matches(s Script, input string) bool {
	kw := Keywords(s.When)
	if len(kw) == 0 {
		return true
	}
	in := strings.ToLower(input)
	if s.Name != "" && strings.Contains(in, strings.ToLower(s.Name)) {
		return true
	}
	for _, k := range kw {
		if strings.Contains(in, k) {
			return true
		}
	}
	return false
}

// Hash identifies a script's definition, its program file and every file
// in the moon folder (a sorted manifest of relative path, size and sha256;
// symbolic links that stay inside the folder are recorded with their
// target), so editing anything the script could call asks for approval
// again. The state dir is left out. A moon whose folder holds a link that
// leaves it is never approved or run (see Gate.unsafeLink).
func (g *Gate) Hash(s Script) string {
	h := sha256.New()
	fmt.Fprintf(h, "name=%s\x00run=%s\x00", s.Name, s.Run)
	if prog, _, err := g.Runner.Command(s.Run); err == nil && !isShell(s.Run) {
		if b, err := os.ReadFile(prog); err == nil {
			h.Write(b)
		}
	}
	h.Write([]byte("manifest\x00"))
	lines, err := g.manifest()
	for _, line := range lines {
		h.Write([]byte(line))
	}
	if err != nil {
		fmt.Fprintf(h, "unsafe\x00%s\n", err)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// manifest lists "<rel>\x00<size>\x00<sha256>\n" for every regular file
// and "<rel>\x00link\x00<target>\n" for every symbolic link in the moon
// folder, sorted by path. It returns an error for a link that resolves
// outside the moon folder (or can't be resolved): the hash can't cover what
// such a link points at.
func (g *Gate) manifest() ([]string, error) {
	dir := g.Runner.MoonDir
	if dir == "" {
		return nil, nil
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, fmt.Errorf("refused: %w", err)
	}
	var out []string
	var unsafe error
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			out = append(out, fmt.Sprintf("%s\x00error\n", p))
			return nil
		}
		if d.IsDir() {
			if g.StateDir != "" && p != dir && filepath.Clean(p) == filepath.Clean(g.StateDir) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		if d.Type()&fs.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err == nil {
				err = linkInside(realDir, p)
			}
			if err != nil {
				if unsafe == nil {
					unsafe = fmt.Errorf("refused: the moon folder has a symbolic link that leaves it or can't be followed (%s); remove it or copy the file in", rel)
				}
				return nil
			}
			out = append(out, fmt.Sprintf("%s\x00link\x00%s\n", rel, target))
			return nil
		}
		if !d.Type().IsRegular() { // devices, sockets, pipes
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			out = append(out, fmt.Sprintf("%s\x00unreadable\n", rel))
			return nil
		}
		sum := sha256.Sum256(b)
		out = append(out, fmt.Sprintf("%s\x00%d\x00%x\n", rel, len(b), sum))
		return nil
	})
	slices.Sort(out)
	return out, unsafe
}

// linkInside checks that the link p resolves inside realDir.
func linkInside(realDir, p string) error {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return err
	}
	r, err := filepath.Rel(realDir, real)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) || filepath.IsAbs(r) {
		return fmt.Errorf("%s is outside the moon folder", p)
	}
	return nil
}

// unsafeLink reports a symbolic link in the moon folder that leaves it.
func (g *Gate) unsafeLink() error {
	_, err := g.manifest()
	return err
}

// Run runs every declared script that matches input, in declaration order.
func (g *Gate) Run(ctx context.Context, input string) []Ran {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []Ran
	for _, s := range g.Scripts {
		if !Matches(s, input) {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		out = append(out, g.run(ctx, s))
	}
	return out
}

// RunNamed runs the declared script called name, whatever its `when` says,
// under the same check and approval as Run. ok is false when no script has
// that name.
func (g *Gate) RunNamed(ctx context.Context, name string) (ran Ran, ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.Scripts {
		if s.Name == name {
			return g.run(ctx, s), true
		}
	}
	return Ran{}, false
}

// run takes one script through the check, the approval and the recheck.
func (g *Gate) run(ctx context.Context, s Script) Ran {
	refused := func(why Refusal, note string) Ran {
		return Ran{Script: s, Declined: true, Note: note, Refusal: why}
	}
	if g.Check != nil {
		if err := g.Check(s); err != nil {
			return refused(RefusedByCheck, err.Error())
		}
	}
	hash, why, note := g.approved(ctx, s)
	if why != "" {
		return refused(why, note)
	}
	// Run the bytes that were approved: check again just before exec.
	if err := g.recheck(s, hash); err != nil {
		return refused(RefusedUnsafe, err.Error())
	}
	return Ran{Script: s, Result: g.Runner.Run(ctx, s)}
}

// recheck refuses a script whose program left the moon folder or whose
// hash changed since it was approved (for example while the user was
// deciding).
func (g *Gate) recheck(s Script, hash string) error {
	if err := g.unsafeLink(); err != nil {
		return err
	}
	if !isShell(s.Run) {
		prog, _, err := g.Runner.Command(s.Run)
		if err != nil {
			return err
		}
		if err := insideDir(g.Runner.MoonDir, prog); err != nil {
			return err
		}
	}
	if g.Hash(s) != hash {
		return errors.New("refused: the script changed after it was approved")
	}
	return nil
}

// insideDir checks that p stays inside dir, also after following symbolic
// links.
func insideDir(dir, p string) error {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return fmt.Errorf("refused: %w", err)
	}
	r, err := filepath.Rel(realDir, real)
	if err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return fmt.Errorf("refused: %s is outside the moon folder", p)
	}
	return nil
}

// approved returns the script's hash, and why it may not run ("" when it may).
func (g *Gate) approved(ctx context.Context, s Script) (hash string, why Refusal, note string) {
	hash = g.Hash(s)
	if err := g.unsafeLink(); err != nil {
		return hash, RefusedUnsafe, err.Error()
	}
	var known map[string]string
	if g.Approvals != nil {
		m, err := g.Approvals.LoadApprovals(g.Moon)
		if err != nil {
			return hash, RefusedApprovals, "can't read approvals: " + err.Error()
		}
		known = m
	}
	if known == nil {
		known = map[string]string{}
	}
	prev, seen := known[s.Name]
	if prev == hash {
		return hash, "", ""
	}
	if g.Approve == nil {
		return hash, RefusedUnasked, "not approved"
	}
	ok, err := g.Approve(ctx, Request{Moon: g.Moon, Script: s, Hash: hash, Changed: seen})
	if err != nil {
		return hash, RefusedApprovals, "approval failed: " + err.Error()
	}
	if !ok {
		return hash, RefusedByUser, "declined by the user"
	}
	known[s.Name] = hash
	if g.Approvals != nil {
		if err := g.Approvals.SaveApprovals(g.Moon, known); err != nil {
			return hash, "", "approved, but the approval couldn't be saved: " + err.Error()
		}
	}
	return hash, "", ""
}

// Block renders what the model gets from the scripts: only their trimmed
// output, the exit code and, on failure, the stderr tail. It is "" when no
// script was considered.
func Block(rans []Ran) string {
	if len(rans) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("## Script output (run by the app before this message)\n")
	for _, r := range rans {
		switch {
		case r.Declined:
			fmt.Fprintf(&b, "\n### %s: not run (%s)\n", r.Script.Name, r.Note)
			continue
		case r.Result.TimedOut:
			fmt.Fprintf(&b, "\n### %s: script_timeout after %ds\n", r.Script.Name, r.Script.TimeoutS)
		case r.Result.ExitCode != 0:
			fmt.Fprintf(&b, "\n### %s: script_failed, exit %d\n", r.Script.Name, r.Result.ExitCode)
		default:
			fmt.Fprintf(&b, "\n### %s: exit 0\n", r.Script.Name)
		}
		if out := strings.TrimRight(r.Result.Stdout, "\n"); out != "" {
			fmt.Fprintf(&b, "```\n%s\n```\n", out)
		}
		if r.Result.Failed() {
			if tail := strings.TrimRight(r.Result.StderrTail, "\n"); tail != "" {
				fmt.Fprintf(&b, "stderr (tail):\n```\n%s\n```\n", tail)
			}
		}
	}
	return b.String()
}

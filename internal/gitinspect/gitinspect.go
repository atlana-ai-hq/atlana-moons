// Package gitinspect is the one read-only view of a git repository
// (docs/adr/0002-developer-packs.md): its state, what changed and the files
// it tracks. The CLI's operations use it, and the TUI and an MCP server are
// meant to.
//
// Rules:
//   - It never writes: no fetch, no index refresh, no refs. The index isn't
//     even locked.
//   - Nothing a repository configures runs: hooks, fsmonitor, external diffs,
//     text conversion, and the filters of the repository's own config. Git
//     gets a small environment and may not use any transport.
//   - Callers name commits by full SHA, or by a local branch that exists.
//     There are no revision expressions and no options.
//   - Output is bounded. What doesn't fit is an error or is flagged, never
//     left out in silence.
//
// File names, branch names and diffs are untrusted text.
package gitinspect

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

// Error codes.
const (
	CodeGitMissing   = "git_missing"
	CodeGitTooOld    = "git_too_old"
	CodeNotAGitRepo  = "not_a_git_repo"
	CodeNoCommits    = "no_commits"
	CodeUnknownRef   = "unknown_ref"
	CodeTooLarge     = "too_large"
	CodeNotChanged   = "path_not_changed"
	CodeInspectError = "git_failed"
)

// Error is a failure with a stable code.
type Error struct{ Code, Message string }

func (e *Error) Error() string { return e.Code + ": " + e.Message }

const (
	maxList  = 16 << 20 // what git may print for a list
	maxPatch = 4 << 20  // of one file's patch
)

// Inspector looks at the repository of one folder.
type Inspector struct {
	Dir      string // the project folder, or the same folder in a task's worktree
	LookPath func(string) (string, error)
	Getenv   func(string) string // PATH, HOME and XDG_CONFIG_HOME are read from it

	bin    string
	env    []string
	prefix string // Dir inside the repository, "" or ending in /
	// Filters are the content filters of the repository's own config that
	// were turned off. Files they apply to may look changed when they aren't.
	Filters []string
}

// Open checks that dir is a working tree git can read, and prepares the
// overrides every later call runs with.
func Open(ctx context.Context, dir string, look func(string) (string, error), getenv func(string) string) (*Inspector, error) {
	in := &Inspector{Dir: dir, LookPath: look, Getenv: getenv}
	bin, err := look("git")
	if err != nil {
		return nil, &Error{CodeGitMissing, i18n.T("git isn't installed or isn't on PATH")}
	}
	in.bin, in.env = bin, in.environ(nil)
	v, err := in.git(ctx, 4096, "version")
	if err != nil {
		return nil, err
	}
	// Older ones ignore the settings passed in the environment.
	if !atLeast(string(v), 2, 38) {
		return nil, &Error{CodeGitTooOld, i18n.Sprintf("git 2.38 or newer is needed (%s)", strings.TrimSpace(string(v)))}
	}
	out, err := in.git(ctx, 64<<10, "rev-parse", "--is-inside-work-tree", "--show-prefix")
	lines := strings.Split(string(out), "\n")
	if err != nil || len(lines) < 2 || lines[0] != "true" {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil && !strings.Contains(err.Error(), "not a git repository") {
			return nil, err
		}
		// Also when core.worktree points git at a folder that isn't around dir.
		return nil, &Error{CodeNotAGitRepo, i18n.T("this project isn't in a git working tree")}
	}
	in.prefix = lines[1]
	if err := in.disarm(ctx); err != nil {
		return nil, err
	}
	return in, nil
}

// always are the settings that could run a program.
var always = [][2]string{
	{"core.fsmonitor", "false"},
	{"core.hooksPath", os.DevNull},
	{"core.untrackedCache", "false"},
	{"diff.autoRefreshIndex", "false"}, // `git diff` would write the index
	{"core.quotePath", "false"},
	{"credential.helper", ""},
	{"core.attributesFile", os.DevNull},
}

func (in *Inspector) environ(more [][2]string) []string {
	env := []string{
		"LC_ALL=C", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_PAGER=cat",
		"GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=none", "GIT_LITERAL_PATHSPECS=1",
	}
	for _, k := range []string{"PATH", "HOME", "XDG_CONFIG_HOME"} {
		if in.Getenv != nil && in.Getenv(k) != "" {
			env = append(env, k+"="+in.Getenv(k))
		}
	}
	set := append(slices.Clone(always), more...)
	env = append(env, "GIT_CONFIG_COUNT="+strconv.Itoa(len(set)))
	for i, kv := range set {
		env = append(env, fmt.Sprintf("GIT_CONFIG_KEY_%d=%s", i, kv[0]), fmt.Sprintf("GIT_CONFIG_VALUE_%d=%s", i, kv[1]))
	}
	return env
}

// disarm turns off the content filters the repository's own config defines:
// `git status` and `git diff` would run them. The ones in the user's config
// (git-lfs, usually) are the user's choice and stay.
func (in *Inspector) disarm(ctx context.Context) error {
	out, err := in.git(ctx, 1<<20, "config", "--show-scope", "--name-only", "-z", "--list")
	if err != nil {
		return err
	}
	var off [][2]string
	tok := strings.Split(string(out), "\x00")
	for i := 0; i+1 < len(tok); i += 2 {
		scope, key := tok[i], tok[i+1]
		if scope != "local" && scope != "worktree" {
			continue
		}
		rest, isFilter := strings.CutPrefix(key, "filter.")
		dot := strings.LastIndexByte(rest, '.')
		if !isFilter || dot < 0 {
			continue
		}
		if name := rest[:dot]; !slices.Contains(in.Filters, name) {
			in.Filters = append(in.Filters, name)
			for _, kv := range [][2]string{{"clean", ""}, {"smudge", ""}, {"process", ""}, {"required", "false"}} {
				off = append(off, [2]string{"filter." + name + "." + kv[0], kv[1]})
			}
		}
	}
	in.env = in.environ(off)
	return nil
}

// git runs git in Dir. Output past limit is an error: a cut list would read
// as a complete one.
func (in *Inspector) git(ctx context.Context, limit int, args ...string) ([]byte, error) {
	b, cut, err := in.gitCut(ctx, limit, args...)
	if err == nil && cut {
		return nil, &Error{CodeTooLarge, i18n.Sprintf("git %s printed more than %d bytes", args[0], limit)}
	}
	return b, err
}

func (in *Inspector) gitCut(ctx context.Context, limit int, args ...string) (out []byte, cut bool, err error) {
	o, e := scripts.NewCapture(limit, 0), scripts.NewCapture(0, 2048)
	end := scripts.Proc{Prog: in.bin, Args: append([]string{"--no-pager", "-C", in.Dir}, args...), Dir: in.Dir,
		Env: in.env, Stdout: o, Stderr: e}.Run(ctx)
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if end.Err != nil {
		return nil, false, &Error{CodeInspectError, end.Err.Error()}
	}
	if end.Code != 0 {
		msg, _ := e.Text(2048)
		return nil, false, &exitError{&Error{CodeInspectError, i18n.Sprintf("git %s failed: %s", args[0], strings.TrimSpace(msg))}}
	}
	return o.Bytes(), o.Cut(), nil
}

// TrialMerge lists the files that would conflict if commit tip were merged
// into commit onto; none when it would merge cleanly. What git writes on the
// way goes to a temporary folder, never into the repository; it may only touch
// the time of a file there that already has the same object. A merge driver
// is a program, so with one set nothing is tried.
func (in *Inspector) TrialMerge(ctx context.Context, onto, tip string) ([]string, error) {
	if !isSHA(onto) || !isSHA(tip) {
		return nil, &Error{CodeUnknownRef, i18n.T("a trial merge needs two full commit ids")}
	}
	keys, err := in.git(ctx, 1<<20, "config", "--name-only", "-z", "--list")
	if err != nil {
		return nil, err
	}
	for k := range strings.SplitSeq(string(keys), "\x00") {
		if strings.HasPrefix(k, "merge.") && strings.HasSuffix(k, ".driver") {
			return nil, &Error{CodeInspectError, i18n.T("git is set to use a merge driver, a program that isn't run here")}
		}
	}
	objects, err := in.git(ctx, 64<<10, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	if err != nil {
		return nil, err
	}
	tmp, err := os.MkdirTemp("", "moons-merge-")
	if err != nil {
		return nil, &Error{CodeInspectError, err.Error()}
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	env := append(slices.Clone(in.env), "GIT_OBJECT_DIRECTORY="+tmp,
		"GIT_ALTERNATE_OBJECT_DIRECTORIES="+strconv.Quote(strings.TrimRight(string(objects), "\r\n")))
	o, e := scripts.NewCapture(maxList, 0), scripts.NewCapture(0, 2048)
	end := scripts.Proc{Prog: in.bin, Args: []string{"--no-pager", "-C", in.Dir, "-c", "merge.renormalize=false",
		"merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", onto, tip}, Dir: in.Dir, Env: env, Stdout: o, Stderr: e}.Run(ctx)
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case end.Err != nil:
		return nil, &Error{CodeInspectError, end.Err.Error()}
	case end.Code == 0:
		return nil, nil
	case end.Code != 1 || o.Cut():
		msg, _ := e.Text(2048)
		return nil, &Error{CodeInspectError, i18n.Sprintf("git %s failed: %s", "merge-tree", strings.TrimSpace(msg))}
	}
	var files []string
	for i, f := range strings.Split(string(o.Bytes()), "\x00") {
		if i > 0 && f != "" && !slices.Contains(files, in.rel(f)) { // the first is the tree
			files = append(files, in.rel(f))
		}
	}
	return files, nil
}

// exitError is git ending with an exit code of its own.
type exitError struct{ err *Error }

func (e *exitError) Error() string { return e.err.Error() }
func (e *exitError) Unwrap() error { return e.err }

func atLeast(version string, major, minor int) bool {
	var a, b int
	if _, err := fmt.Sscanf(version, "git version %d.%d", &a, &b); err != nil {
		return false
	}
	return a > major || a == major && b >= minor
}

// File is a changed file of the working tree.
type File struct {
	Path string `json:"path"` // below the project folder
	// Staged and Unstaged are git's letters: M, A, D, T.
	Staged     string `json:"staged,omitempty"`
	Unstaged   string `json:"unstaged,omitempty"`
	Untracked  bool   `json:"untracked,omitempty"`
	Conflicted bool   `json:"conflicted,omitempty"`
}

// State is the working tree at one moment.
type State struct {
	Head     string // "" before the first commit
	Branch   string // "" when detached
	Upstream string
	// Ahead and Behind count commits against Upstream, as of the last fetch.
	// They are nil when there is none to compare with.
	Ahead, Behind *int
	Files         []File
	// Digest identifies this state on this machine: the commit, and the size
	// and time of every changed file. It isn't a digest of their content.
	Digest string
}

// Dirty reports whether anything differs from Head.
func (s State) Dirty() bool { return len(s.Files) > 0 }

// State reads the branch and the changed files of the project folder.
func (in *Inspector) State(ctx context.Context) (State, error) {
	var s State
	out, err := in.git(ctx, maxList, "status", "--porcelain=v2", "--branch", "-z", "--untracked-files=all",
		"--ignore-submodules=dirty", "--no-renames", "--", ".")
	if err != nil {
		return s, err
	}
	for _, l := range strings.Split(string(out), "\x00") {
		if l == "" {
			continue
		}
		bad := &Error{CodeInspectError, i18n.T("git status printed something unexpected")}
		switch l[0] {
		case '#':
			f := strings.Fields(l)
			if len(f) < 3 {
				continue
			}
			switch f[1] {
			case "branch.oid":
				if isSHA(f[2]) {
					s.Head = f[2]
				}
			case "branch.head":
				if b := strings.TrimPrefix(l, "# branch.head "); b != "(detached)" {
					s.Branch = b
				}
			case "branch.upstream":
				s.Upstream = strings.TrimPrefix(l, "# branch.upstream ")
			case "branch.ab":
				var a, b int
				if _, err := fmt.Sscanf(l, "# branch.ab +%d -%d", &a, &b); err == nil {
					s.Ahead, s.Behind = &a, &b
				}
			}
		case '1':
			f := strings.SplitN(l, " ", 9)
			if len(f) < 9 || len(f[1]) != 2 {
				return s, bad
			}
			s.Files = append(s.Files, File{Path: in.rel(f[8]), Staged: letter(f[1][0]), Unstaged: letter(f[1][1])})
		case 'u':
			f := strings.SplitN(l, " ", 11)
			if len(f) < 11 {
				return s, bad
			}
			s.Files = append(s.Files, File{Path: in.rel(f[10]), Conflicted: true})
		case '?':
			s.Files = append(s.Files, File{Path: in.rel(l[2:]), Untracked: true})
		default:
			return s, bad
		}
	}
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00", s.Head, s.Branch)
	for _, f := range s.Files {
		fmt.Fprintf(h, "%s\x00%s%s%t%t\x00", f.Path, f.Staged, f.Unstaged, f.Untracked, f.Conflicted)
		if fi, err := os.Lstat(filepath.Join(in.Dir, filepath.FromSlash(f.Path))); err == nil {
			fmt.Fprintf(h, "%d\x00%d\x00%s\x00", fi.Size(), fi.ModTime().UnixNano(), fi.Mode())
		}
	}
	s.Digest = "sha256:" + hex.EncodeToString(h.Sum(nil))
	return s, nil
}

func (in *Inspector) rel(p string) string { return strings.TrimPrefix(p, in.prefix) }

func letter(b byte) string {
	if b == '.' {
		return ""
	}
	return string(b)
}

var shaRE = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)

func isSHA(s string) bool { return shaRE.MatchString(s) }

// Commit resolves a full commit SHA, or a local branch by its exact name, to
// a SHA. Anything else is unknown_ref.
func (in *Inspector) Commit(ctx context.Context, name string) (string, error) {
	unknown := &Error{CodeUnknownRef, i18n.Sprintf("%q isn't a local branch or a full commit SHA of this repository", name)}
	ref := name
	if !isSHA(name) {
		// show-ref --verify takes a full ref name and no expression.
		if name == "" || strings.ContainsAny(name, "\x00\n") {
			return "", unknown
		}
		ref = "refs/heads/" + name
		if _, err := in.git(ctx, 4096, "show-ref", "--verify", "--quiet", ref); err != nil {
			return "", orUnknown(err, unknown)
		}
	}
	out, err := in.git(ctx, 4096, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", orUnknown(err, unknown)
	}
	sha := strings.TrimSpace(string(out))
	if !isSHA(sha) {
		return "", unknown
	}
	return sha, nil
}

func orUnknown(err error, unknown *Error) error {
	var exit *exitError
	if errors.As(err, &exit) {
		return unknown
	}
	return err
}

// Tag resolves a local tag by its exact name to the commit it names.
func (in *Inspector) Tag(ctx context.Context, name string) (string, error) {
	unknown := &Error{CodeUnknownRef, i18n.Sprintf("there is no tag %s here", name)}
	if name == "" || strings.ContainsAny(name, "\x00\n") {
		return "", unknown
	}
	ref := "refs/tags/" + name
	if _, err := in.git(ctx, 4096, "show-ref", "--verify", "--quiet", ref); err != nil {
		return "", orUnknown(err, unknown)
	}
	out, err := in.git(ctx, 4096, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
	if err != nil {
		return "", orUnknown(err, unknown)
	}
	sha := strings.TrimSpace(string(out))
	if !isSHA(sha) {
		return "", unknown
	}
	return sha, nil
}

// Contains reports whether commit tip has commit sha in its history. Both are
// SHAs; a commit that isn't here isn't contained.
func (in *Inspector) Contains(ctx context.Context, tip, sha string) (bool, error) {
	if !isSHA(tip) || !isSHA(sha) {
		return false, nil
	}
	base, err := in.MergeBase(ctx, tip, sha)
	var unknown *Error
	if errors.As(err, &unknown) && unknown.Code == CodeUnknownRef {
		return false, nil
	}
	return err == nil && base == sha, err
}

// MergeBase is the commit a and b, both SHAs, have in common.
func (in *Inspector) MergeBase(ctx context.Context, a, b string) (string, error) {
	out, err := in.git(ctx, 4096, "merge-base", a, b)
	if err != nil {
		return "", orUnknown(err, &Error{CodeUnknownRef, i18n.T("the two commits have no history in common")})
	}
	return strings.TrimSpace(string(out)), nil
}

// Divergence counts the commits of b missing from a, and of a missing from b.
func (in *Inspector) Divergence(ctx context.Context, a, b string) (ahead, behind int, err error) {
	out, err := in.git(ctx, 4096, "rev-list", "--left-right", "--count", a+"..."+b, "--")
	if err != nil {
		return 0, 0, err
	}
	if _, err := fmt.Sscanf(string(out), "%d %d", &behind, &ahead); err != nil {
		return 0, 0, &Error{CodeInspectError, err.Error()}
	}
	return ahead, behind, nil
}

// Change is one changed file of a diff.
type Change struct {
	Path    string `json:"path"`
	Status  string `json:"status"` // git's letter: A, M, D, T or U
	Added   int    `json:"added"`
	Deleted int    `json:"deleted"`
	Binary  bool   `json:"binary,omitempty"`
	// Kind is set for what isn't a plain file: "symlink" or "submodule".
	Kind string `json:"kind,omitempty"`

	sameMode bool
}

// untouched is a file with a new time and the same content and mode. Git lists
// it because the index isn't refreshed here.
func (c Change) untouched() bool {
	return c.Status == "M" && c.sameMode && c.Kind != "submodule" && !c.Binary && c.Added == 0 && c.Deleted == 0
}

// diffArgs compares commit from with commit to, or with the working tree when
// to is "". Renames show as a deletion and an addition.
func diffArgs(from, to string, more ...string) []string {
	args := append([]string{"diff", "--no-color", "--no-ext-diff", "--no-textconv", "--no-renames",
		"--ignore-submodules=dirty", "--submodule=short", "--relative"}, more...)
	args = append(args, from)
	if to != "" {
		args = append(args, to)
	}
	return append(args, "--")
}

// Changes lists the files that differ between two SHAs, or between a SHA and
// the working tree (to ""). Untracked files aren't in it: see State.
func (in *Inspector) Changes(ctx context.Context, from, to string) ([]Change, error) {
	out, err := in.git(ctx, maxList, append(diffArgs(from, to, "--raw", "--numstat", "-z"), ".")...)
	if err != nil {
		return nil, err
	}
	bad := &Error{CodeInspectError, i18n.T("git diff printed something unexpected")}
	list, at := []Change{}, map[string]int{}
	tok := strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
	for i := 0; i < len(tok); i++ {
		t := tok[i]
		if t == "" {
			continue
		}
		if t[0] == ':' { // :mode mode sha sha X, then the path
			f := strings.Fields(t[1:])
			if len(f) != 5 || i+1 >= len(tok) {
				return nil, bad
			}
			i++
			c := Change{Path: tok[i], Status: f[4][:1], sameMode: f[0] == f[1]}
			for _, mode := range f[:2] {
				switch mode {
				case "120000":
					c.Kind = "symlink"
				case "160000":
					c.Kind = "submodule"
				}
			}
			if _, dup := at[c.Path]; !dup { // an unmerged file is listed twice
				at[c.Path] = len(list)
				list = append(list, c)
			}
			continue
		}
		f := strings.SplitN(t, "\t", 3)
		if len(f) != 3 {
			return nil, bad
		}
		n, ok := at[f[2]]
		if !ok {
			return nil, bad
		}
		if f[0] == "-" {
			list[n].Binary = true
			continue
		}
		a, err1 := strconv.Atoi(f[0])
		d, err2 := strconv.Atoi(f[1])
		if err1 != nil || err2 != nil {
			return nil, bad
		}
		list[n].Added, list[n].Deleted = a, d
	}
	list = slices.DeleteFunc(list, Change.untouched)
	for i := range list {
		list[i].sameMode = false
	}
	return list, nil
}

// Patch is the patch of one changed file, which must be one Changes lists.
// A patch past 4 MiB is cut, and cut says so. Binary content is never in it.
func (in *Inspector) Patch(ctx context.Context, from, to, path string) (patch []byte, cut bool, err error) {
	return in.gitCut(ctx, maxPatch, append(diffArgs(from, to, "--full-index"), path)...)
}

// Tracked lists the tracked files below the project folder.
func (in *Inspector) Tracked(ctx context.Context) ([]string, error) {
	out, err := in.git(ctx, maxList, "ls-files", "-z", "--cached", "--deduplicate", "--", ".")
	if err != nil || len(out) == 0 {
		return nil, err
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00"), nil
}

// Settings is a digest of what shapes git's answers besides the commit and the
// files: the program, its version, the config it reads in every scope, and the
// repository's own attributes file. Two equal digests mean git would answer
// the same about the same commit.
func (in *Inspector) Settings(ctx context.Context) (string, error) {
	h := sha256.New()
	f, err := os.Open(in.bin)
	if err != nil {
		return "", err
	}
	_, err = io.Copy(h, f)
	f.Close()
	if err != nil {
		return "", err
	}
	for _, args := range [][]string{{"version"}, {"config", "--list", "-z", "--show-scope", "--includes"}} {
		out, err := in.git(ctx, maxList, args...)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "\x00%d\x00", len(out))
		h.Write(out)
	}
	out, err := in.git(ctx, 64<<10, "rev-parse", "--path-format=absolute", "--git-path", "info/attributes")
	if err != nil {
		return "", err
	}
	b, err := os.ReadFile(strings.TrimSpace(string(out)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	fmt.Fprintf(h, "\x00%d\x00", len(b))
	h.Write(b)
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// RepositoryID identifies the repository on this machine: its worktrees share
// it. It is a digest, so it names no folder.
func (in *Inspector) RepositoryID(ctx context.Context) (string, error) {
	out, err := in.git(ctx, 64<<10, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(string(out))
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	sum := sha256.Sum256([]byte(dir))
	return hex.EncodeToString(sum[:]), nil
}

// AtTop reports whether Dir is the top folder of its working tree.
func (in *Inspector) AtTop() bool { return in.prefix == "" }

// CommonDir is the Git folder that all the repository's worktrees share, with
// its links followed.
func (in *Inspector) CommonDir(ctx context.Context) (string, error) {
	out, err := in.git(ctx, 64<<10, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(strings.TrimSuffix(string(out), "\n"))
}

// Origin is the address of the remote named origin in the repository's own
// config, or "" when there is none. It can hold a password: don't print it.
func (in *Inspector) Origin(ctx context.Context) (string, error) {
	out, err := in.git(ctx, 64<<10, "config", "--local", "--default", "", "--get", "remote.origin.url")
	return strings.TrimSpace(string(out)), err
}

// ReadFile reads a file below the project folder, at most limit bytes. Links
// that leave the folder are refused.
func (in *Inspector) ReadFile(name string, limit int64) ([]byte, error) {
	root, err := os.OpenRoot(in.Dir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	fi, err := root.Stat(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > limit {
		return nil, &Error{CodeTooLarge, i18n.Sprintf("%s isn't a plain file, or is too big", name)}
	}
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

// Page is the piece of text from byte offset, about size bytes long and cut at
// a line when it can be. next is 0 at the end.
func Page(text string, offset, size int) (page string, next int) {
	if offset < 0 || offset >= len(text) {
		return "", 0
	}
	rest := text[offset:]
	if len(rest) <= size {
		return rest, 0
	}
	n := strings.LastIndexByte(rest[:size], '\n') + 1
	if n == 0 {
		for n = size; n > 0 && !utf8.RuneStart(rest[n]); n-- {
		}
	}
	return rest[:n], offset + n
}

// Digest is the sha256 of b, in the form every operation uses.
func Digest(b []byte) string {
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

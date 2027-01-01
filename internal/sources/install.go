package sources

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode"

	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// LockFile is <root>/moons.lock, next to moons.yaml.
const LockFile = "moons.lock"

// Lock pins every installed source.
type Lock struct {
	V       int     `json:"v"`
	Sources []Entry `json:"sources"`
}

// Entry is one installed source: moons into the root, or a pack into a moon.
type Entry struct {
	Source string   `json:"source"`
	Ref    string   `json:"ref,omitempty"`
	Commit string   `json:"commit"`
	SHA256 string   `json:"sha256"`
	Moons  []string `json:"moons,omitempty"` // moons this source installed
	Pack   string   `json:"pack,omitempty"`  // or the pack it installed...
	Into   string   `json:"into,omitempty"`  // ...into this moon
	// Constellation is the catalogue name it was installed by (US-17).
	Constellation string `json:"constellation,omitempty"`
	// Catalogue is the catalogue it was listed in (US-18).
	Catalogue string `json:"catalogue,omitempty"`
}

// LoadLock reads <root>/moons.lock; a missing file is an empty lock.
func LoadLock(root string) (Lock, error) {
	b, err := os.ReadFile(filepath.Join(root, LockFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Lock{V: 1}, nil
	}
	if err != nil {
		return Lock{}, err
	}
	var l Lock
	if err := json.Unmarshal(b, &l); err != nil {
		return Lock{}, i18n.Errorf("%s is broken: %v", LockFile, err)
	}
	return l, nil
}

func saveLock(root string, l Lock) error {
	l.V = 1
	sort.SliceStable(l.Sources, func(i, j int) bool { return l.Sources[i].Source < l.Sources[j].Source })
	b, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(filepath.Join(root, LockFile), append(b, '\n'))
}

func writeAtomic(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// ErrInstalled means the name is taken and force wasn't given.
var ErrInstalled = i18n.Sentinel("already installed (use --force to replace it)")

// InvalidError lists why nothing was installed.
type InvalidError struct{ Issues []moonspec.Issue }

func (e *InvalidError) Error() string {
	var b []string
	for _, is := range e.Issues {
		b = append(b, is.String())
	}
	return i18n.Sprintf("nothing was installed: %s", strings.Join(b, "; "))
}

// moonDirs finds the moons in a fetched folder: the folder itself, or
// moons/<name>/ inside it.
func moonDirs(dir string) []string {
	if _, err := os.Stat(filepath.Join(dir, "moon.yaml")); err == nil {
		return []string{dir}
	}
	found, _ := filepath.Glob(filepath.Join(dir, "moons", "*", "moon.yaml"))
	var out []string
	for _, f := range found {
		out = append(out, filepath.Dir(f))
	}
	sort.Strings(out)
	return out
}

// InstallMoons validates every moon in f and, only if all pass, copies them
// to <root>/moons/<name>/ and pins the source in moons.lock. declared are the
// channels in moons.yaml. A name already taken is replaced only with force.
func InstallMoons(f *Fetched, root string, declared []string, force bool) ([]string, error) {
	dirs := moonDirs(f.Dir)
	if len(dirs) == 0 {
		return nil, i18n.Errorf("%s has no moon.yaml (or moons/<name>/moon.yaml)", f.Ref.String())
	}
	type cand struct{ dir, name string }
	var cands []cand
	var issues []moonspec.Issue
	seen := map[string]bool{}
	for _, d := range dirs {
		l, is := moonspec.CheckDir(d, declared)
		for i := range is {
			is[i].File = relTo(f.Root, is[i].File)
		}
		issues = append(issues, is...)
		if l.Moon.Name != "" && filepath.Base(d) != l.Moon.Name && d != f.Dir {
			issues = append(issues, moonspec.Issue{File: relTo(f.Root, filepath.Join(d, "moon.yaml")), Field: "name", Message: i18n.T("the name must match its folder")})
		}
		if seen[l.Moon.Name] {
			issues = append(issues, moonspec.Issue{File: relTo(f.Root, d), Message: i18n.Sprintf("duplicate moon name %q", l.Moon.Name)})
		}
		seen[l.Moon.Name] = true
		cands = append(cands, cand{d, l.Moon.Name})
	}
	if len(issues) > 0 {
		return nil, &InvalidError{Issues: issues}
	}
	for _, c := range cands {
		if _, err := os.Stat(filepath.Join(root, "moons", c.name)); err == nil && !force {
			return nil, i18n.Errorf("moon %s: %w", c.name, ErrInstalled)
		}
	}
	var names []string
	for _, c := range cands {
		if err := replaceDir(c.dir, filepath.Join(root, "moons", c.name)); err != nil {
			return names, err
		}
		names = append(names, c.name)
	}
	lock, err := LoadLock(root)
	if err != nil {
		return names, err
	}
	var keep []Entry
	for _, e := range lock.Sources { // a moon belongs to one source
		e.Moons = without(e.Moons, names)
		if e.Pack != "" || len(e.Moons) > 0 {
			keep = append(keep, e)
		}
	}
	lock.Sources = append(keep, Entry{Source: f.Ref.String(), Ref: f.Ref.Ref, Commit: f.Commit, SHA256: f.SHA256, Constellation: f.Constellation, Catalogue: f.Catalogue, Moons: names})
	return names, saveLock(root, lock)
}

var packName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// PackManifest is the part of atlana.yaml moons reads.
type PackManifest struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Name       string `yaml:"name"`
}

// ReadPack checks that dir is an Atlana pack and returns its manifest.
func ReadPack(dir string) (PackManifest, error) {
	b, err := os.ReadFile(filepath.Join(dir, "atlana.yaml"))
	if err != nil {
		return PackManifest{}, i18n.Errorf("no atlana.yaml: this isn't an Atlana pack")
	}
	var m PackManifest
	if err := yaml.Unmarshal(b, &m); err != nil {
		return PackManifest{}, i18n.Errorf("atlana.yaml is invalid: %v", err)
	}
	if m.Kind != "Pack" || !packName.MatchString(m.Name) {
		return PackManifest{}, i18n.Errorf("atlana.yaml must have kind: Pack and a lowercase name")
	}
	return m, nil
}

// InstallPack copies the pack in f into <moonDir>/packs/<name>/ after
// validate (station validate; nil skips it) passes, and pins it in moons.lock.
// The moon still lists what it uses: skills by path, MCP servers with
// `pack:`; nothing is allowed just by being installed.
func InstallPack(f *Fetched, root, moonName, moonDir string, validate func(dir string) error, force bool) (string, error) {
	m, err := ReadPack(f.Dir)
	if err != nil {
		return "", err
	}
	if validate != nil {
		if err := validate(f.Dir); err != nil {
			return "", i18n.Errorf("the pack failed `station validate`: %v", err)
		}
	}
	if err := checkPackFiles(f.Dir); err != nil {
		return "", err
	}
	dest := filepath.Join(moonDir, "packs", m.Name)
	if _, err := os.Stat(dest); err == nil && !force {
		return "", i18n.Errorf("pack %s in %s: %w", m.Name, moonName, ErrInstalled)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return "", err
	}
	if err := replaceDir(f.Dir, dest); err != nil {
		return "", err
	}
	lock, err := LoadLock(root)
	if err != nil {
		return m.Name, err
	}
	var keep []Entry
	for _, e := range lock.Sources {
		if !(e.Pack == m.Name && e.Into == moonName) {
			keep = append(keep, e)
		}
	}
	lock.Sources = append(keep, Entry{Source: f.Ref.String(), Ref: f.Ref.Ref, Commit: f.Commit, SHA256: f.SHA256, Constellation: f.Constellation, Catalogue: f.Catalogue, Pack: m.Name, Into: moonName})
	return m.Name, saveLock(root, lock)
}

// checkPackFiles validates the pack's skills the way moon skills are checked.
func checkPackFiles(dir string) error {
	skills, _ := filepath.Glob(filepath.Join(dir, "skills", "*", "SKILL.md"))
	for _, s := range skills {
		if msgs := moonspec.ValidateSkill(filepath.Dir(s)); len(msgs) > 0 {
			return i18n.Errorf("skill %s: %s", filepath.Base(filepath.Dir(s)), strings.Join(msgs, "; "))
		}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "mcp.json")); err == nil {
		var v map[string]any
		if err := json.Unmarshal(b, &v); err != nil {
			return i18n.Errorf("mcp.json is invalid: %v", err)
		}
	}
	return nil
}

// RemoveMoon deletes a moon installed from a source and its lock entry.
func RemoveMoon(root, name string) error {
	lock, err := LoadLock(root)
	if err != nil {
		return err
	}
	found := false
	var keep []Entry
	for _, e := range lock.Sources {
		if e.Pack == "" && contains(e.Moons, name) {
			found = true
			e.Moons = without(e.Moons, []string{name})
			if len(e.Moons) == 0 {
				continue
			}
		}
		if e.Into == name { // its packs go with it
			continue
		}
		keep = append(keep, e)
	}
	if !found {
		return i18n.Errorf("%s wasn't installed with `moons add`; delete its folder yourself if you mean it", name)
	}
	if err := os.RemoveAll(filepath.Join(root, "moons", name)); err != nil {
		return err
	}
	lock.Sources = keep
	return saveLock(root, lock)
}

// RemovePack deletes a pack from a moon and its lock entry.
func RemovePack(root, moonName, moonDir, pack string) error {
	lock, err := LoadLock(root)
	if err != nil {
		return err
	}
	var keep []Entry
	found := false
	for _, e := range lock.Sources {
		if e.Pack == pack && e.Into == moonName {
			found = true
			continue
		}
		keep = append(keep, e)
	}
	if !found {
		return i18n.Errorf("pack %s isn't installed in %s", pack, moonName)
	}
	if err := os.RemoveAll(filepath.Join(moonDir, "packs", pack)); err != nil {
		return err
	}
	lock.Sources = keep
	return saveLock(root, lock)
}

// replaceDir copies src to a temp folder next to dst, then swaps it in, so
// dst is never left half-copied.
func replaceDir(src, dst string) error {
	parent := filepath.Dir(dst)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".install-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	staged := filepath.Join(tmp, "new")
	if err := copyTree(src, staged); err != nil {
		return err
	}
	old := filepath.Join(tmp, "old")
	if _, err := os.Stat(dst); err == nil {
		if err := os.Rename(dst, old); err != nil {
			return err
		}
	}
	if err := os.Rename(staged, dst); err != nil {
		if _, e := os.Stat(old); e == nil {
			_ = os.Rename(old, dst) // put the old one back
		}
		return err
	}
	return nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return i18n.Errorf("refused a link or special file: %s", rel)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}

func relTo(base, p string) string {
	if r, err := filepath.Rel(base, p); err == nil && !strings.HasPrefix(r, "..") {
		return r
	}
	return p
}

func contains(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

func without(xs, drop []string) []string {
	var out []string
	for _, x := range xs {
		if !contains(drop, x) {
			out = append(out, x)
		}
	}
	return out
}

// IsInstalled reports whether err is ErrInstalled.
func IsInstalled(err error) bool { return errors.Is(err, ErrInstalled) }

// MCPCommands lists the MCP server commands a fetched source would let a
// moon start, one "<moon or pack>/<server>: <command> <args…>" line each,
// so `moons add` can show them before it installs. Env values are left out
// (they may be secrets); their names are shown. pack selects how f.Dir is
// read: as a pack's mcp.json, or as moons.
func MCPCommands(f *Fetched, pack bool) []string {
	type def struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
	}
	line := func(owner, server string, d def) string {
		var parts []string
		keys := make([]string, 0, len(d.Env))
		for k := range d.Env {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			parts = append(parts, k+"=…")
		}
		parts = append(parts, d.Command)
		parts = append(parts, d.Args...)
		// The text comes from an untrusted source: no control characters.
		return strings.Map(func(r rune) rune {
			if unicode.IsControl(r) {
				return '?'
			}
			return r
		}, owner+"/"+server+": "+strings.Join(parts, " "))
	}
	var out []string
	if pack {
		b, err := os.ReadFile(filepath.Join(f.Dir, "mcp.json"))
		if err != nil {
			return nil
		}
		var mj struct {
			MCPServers map[string]def `json:"mcpServers"`
		}
		if json.Unmarshal(b, &mj) != nil {
			return nil
		}
		owner := filepath.Base(f.Dir)
		if m, err := ReadPack(f.Dir); err == nil {
			owner = m.Name
		}
		for name, d := range mj.MCPServers {
			out = append(out, line(owner, name, d))
		}
		sort.Strings(out)
		return out
	}
	for _, d := range moonDirs(f.Dir) {
		l, _ := moonspec.CheckDir(d, nil)
		for _, s := range l.Moon.Tools.MCP {
			out = append(out, line(l.Moon.Name, s.Server, def{Command: s.Command, Args: s.Args, Env: s.Env}))
		}
	}
	return out
}

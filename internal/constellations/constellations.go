// Package constellations is the shared catalogue of moons and packs (US-17):
// a constellations.json file in a GitHub repo, by default
// github:atlana-ai-hq/constellations. moons reads it to search and to install
// by name, and checks it for the repo's CI. Entries are untrusted: installing
// one goes through the same validation and script approval as any source.
package constellations

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/sources"
)

// Default is the catalogue used when moons.yaml sets no `constellations:`.
const Default = "github:atlana-ai-hq/constellations"

// File is the catalogue's file name at the root of its repo.
const File = "constellations.json"

// CacheFor is how long a fetched catalogue is reused.
const CacheFor = time.Hour

//go:embed constellations.schema.json
var schemaJSON []byte

// Kinds of entries.
const (
	KindMoon = "moon"
	KindPack = "pack"
)

// Entry is one shared moon or pack.
type Entry struct {
	Name        string   `json:"name"`
	Kind        string   `json:"kind"`
	Source      string   `json:"source"`
	Description string   `json:"description"`
	Tags        []string `json:"tags,omitempty"`
	Author      string   `json:"author,omitempty"`
	Role        string   `json:"role,omitempty"` // moons only (US-32)
}

// Catalogue is constellations.json.
type Catalogue struct {
	V       int     `json:"v"`
	Entries []Entry `json:"entries"`
}

var printer = message.NewPrinter(language.English)

var (
	compileOnce sync.Once
	compiled    *jsonschema.Schema
	compileErr  error
)

func schema() (*jsonschema.Schema, error) {
	compileOnce.Do(func() {
		c := jsonschema.NewCompiler()
		doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(schemaJSON))
		if err != nil {
			compileErr = err
			return
		}
		if err := c.AddResource("constellations.schema.json", doc); err != nil {
			compileErr = err
			return
		}
		compiled, compileErr = c.Compile("constellations.schema.json")
	})
	return compiled, compileErr
}

// Parse validates b against the schema and decodes it. Every problem is
// returned, one per line.
func Parse(b []byte) (Catalogue, []string) {
	sch, err := schema()
	if err != nil {
		return Catalogue{}, []string{err.Error()}
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(b))
	if err != nil {
		return Catalogue{}, []string{i18n.Sprintf("%s isn't valid JSON: %v", File, err)}
	}
	var problems []string
	if err := sch.Validate(inst); err != nil {
		var ve *jsonschema.ValidationError
		if errors.As(err, &ve) {
			for _, l := range leaves(ve) {
				problems = append(problems, "/"+strings.Join(l.InstanceLocation, "/")+": "+l.ErrorKind.LocalizedString(printer))
			}
		} else {
			problems = append(problems, err.Error())
		}
		return Catalogue{}, problems
	}
	var c Catalogue
	if err := json.Unmarshal(b, &c); err != nil {
		return Catalogue{}, []string{err.Error()}
	}
	seen := map[string]bool{}
	for _, e := range c.Entries {
		if seen[e.Name] {
			problems = append(problems, i18n.Sprintf("%s is listed twice", e.Name))
		}
		seen[e.Name] = true
		if e.InRepo() {
			if _, err := InRepoPath(e.Source); err != nil {
				problems = append(problems, e.Name+": "+err.Error())
			}
		} else if _, err := sources.Parse(e.Source); err != nil {
			problems = append(problems, e.Name+": "+err.Error())
		}
	}
	return c, problems
}

func leaves(ve *jsonschema.ValidationError) []*jsonschema.ValidationError {
	if len(ve.Causes) == 0 {
		return []*jsonschema.ValidationError{ve}
	}
	var out []*jsonschema.ValidationError
	for _, c := range ve.Causes {
		out = append(out, leaves(c)...)
	}
	return out
}

// InRepo says whether the entry lives inside the catalogue repo (./path, US-18).
func (e Entry) InRepo() bool { return strings.HasPrefix(e.Source, "./") }

// InRepoPath cleans "./moons/x" to "moons/x", refusing paths that leave the repo.
func InRepoPath(s string) (string, error) {
	p := path.Clean(strings.TrimPrefix(s, "./"))
	if p == "." || p == ".." || strings.HasPrefix(p, "../") || path.IsAbs(p) || strings.Contains(p, "\\") {
		return "", i18n.Errorf("source %q must stay inside the catalogue repo", s)
	}
	return p, nil
}

// Ref is where the entry downloads from: an in-repo entry comes from the
// catalogue's repo at the catalogue's commit.
func (e Entry) Ref(catalogue, commit string) (sources.Ref, error) {
	if !e.InRepo() {
		return sources.Parse(e.Source)
	}
	p, err := InRepoPath(e.Source)
	if err != nil {
		return sources.Ref{}, err
	}
	c, err := sources.Parse(catalogue)
	if err != nil {
		return sources.Ref{}, err
	}
	if c.Path != "" {
		p = c.Path + "/" + p
	}
	if commit == "" {
		commit = c.Ref
	}
	return sources.Ref{Owner: c.Owner, Repo: c.Repo, Path: p, Ref: commit}, nil
}

// Found is an entry and the catalogue it is in.
type Found struct {
	Entry
	Catalogue string // the catalogue's github: source
	Commit    string // the catalogue's commit
}

// Label is the catalogue as owner/repo.
func (f Found) Label() string { return Label(f.Catalogue) }

// Label shortens a catalogue source to owner/repo.
func Label(source string) string {
	if r, err := sources.Parse(source); err == nil {
		return r.Owner + "/" + r.Repo
	}
	return source
}

// SearchAll searches every catalogue, by name then catalogue.
func SearchAll(cats []Loaded, words []string, kind string) []Found {
	var out []Found
	for _, c := range cats {
		for _, e := range c.Search(words, kind) {
			out = append(out, Found{Entry: e, Catalogue: c.Source, Commit: c.Commit})
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].Catalogue < out[j].Catalogue
	})
	return out
}

// Lookup finds name, or owner/repo/name to pick a catalogue. A name in
// several catalogues is an error that lists the choices.
func Lookup(cats []Loaded, name string) (Found, error) {
	want, only := name, ""
	if i := strings.LastIndex(name, "/"); i >= 0 {
		only, want = name[:i], name[i+1:]
	}
	var hits []Found
	for _, c := range cats {
		if only != "" && Label(c.Source) != only {
			continue
		}
		if e, ok := c.Find(want); ok {
			hits = append(hits, Found{Entry: e, Catalogue: c.Source, Commit: c.Commit})
		}
	}
	switch len(hits) {
	case 0:
		return Found{}, i18n.Errorf("%s isn't in Constellations; try `moons search %s`", name, want)
	case 1:
		return hits[0], nil
	}
	var names []string
	for _, h := range hits {
		names = append(names, h.Label()+"/"+h.Name)
	}
	return Found{}, i18n.Errorf("%s is in several catalogues; pick one: %s", name, strings.Join(names, ", "))
}

// IsName says whether s names a catalogue entry (name or owner/repo/name)
// rather than a github: source.
func IsName(s string) bool {
	if strings.HasPrefix(s, "github:") || strings.Contains(s, "//") || strings.Contains(s, ":") {
		return false
	}
	n := strings.Count(s, "/")
	return n == 0 || n == 2
}

// Find returns the entry named name.
func (c Catalogue) Find(name string) (Entry, bool) {
	for _, e := range c.Entries {
		if e.Name == name {
			return e, true
		}
	}
	return Entry{}, false
}

// Search returns the entries whose name, description or tags contain every
// word (case-insensitive), optionally of one kind, by name.
func (c Catalogue) Search(words []string, kind string) []Entry {
	var out []Entry
	for _, e := range c.Entries {
		if kind != "" && e.Kind != kind {
			continue
		}
		hay := strings.ToLower(e.Name + " " + e.Description + " " + strings.Join(e.Tags, " "))
		ok := true
		for _, w := range words {
			if !strings.Contains(hay, strings.ToLower(w)) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Loaded is a catalogue and where it came from.
type Loaded struct {
	Catalogue
	Source  string    // the catalogue's github: source
	Commit  string    // the commit it was read at ("" when unknown)
	Fetched time.Time // when it was downloaded
	Cached  bool      // read from the cache instead of the network
	Stale   bool      // the cache is older than CacheFor (the network failed)
}

type cacheFile struct {
	Source  string          `json:"source"`
	Commit  string          `json:"commit"`
	Fetched time.Time       `json:"fetched"`
	Body    json.RawMessage `json:"body"`
}

// Loader fetches a catalogue, with a cache file.
type Loader struct {
	Fetcher *sources.Fetcher
	Cache   string // the cache file; "" disables the cache
	Now     func() time.Time
}

func (l *Loader) now() time.Time {
	if l.Now != nil {
		return l.Now()
	}
	return time.Now()
}

// Load returns the catalogue at source (Default when ""). A cache younger
// than CacheFor is used unless refresh; when the network fails an older
// cache is used and marked Stale.
func (l *Loader) Load(ctx context.Context, source string, refresh bool) (Loaded, error) {
	if source == "" {
		source = Default
	}
	cached, haveCache := l.readCache(source)
	if haveCache && !refresh && l.now().Sub(cached.Fetched) < CacheFor {
		return cached, nil
	}
	fresh, err := l.fetch(ctx, source)
	if err != nil {
		if haveCache {
			cached.Stale = true
			return cached, nil
		}
		return Loaded{}, err
	}
	return fresh, nil
}

func (l *Loader) fetch(ctx context.Context, source string) (Loaded, error) {
	ref, err := sources.Parse(source)
	if err != nil {
		return Loaded{}, err
	}
	f, err := l.Fetcher.Fetch(ctx, ref)
	if err != nil {
		return Loaded{}, err
	}
	defer f.Cleanup()
	b, err := os.ReadFile(filepath.Join(f.Dir, File))
	if err != nil {
		return Loaded{}, i18n.Errorf("%s has no %s", source, File)
	}
	c, problems := Parse(b)
	if len(problems) > 0 {
		return Loaded{}, i18n.Errorf("%s from %s is invalid: %s", File, source, strings.Join(problems, "; "))
	}
	out := Loaded{Catalogue: c, Source: source, Commit: f.Commit, Fetched: l.now()}
	if l.Cache != "" {
		if data, err := json.Marshal(cacheFile{Source: source, Commit: f.Commit, Fetched: out.Fetched, Body: b}); err == nil {
			_ = os.MkdirAll(filepath.Dir(l.Cache), 0o755)
			writeCache(l.Cache, data)
		}
	}
	return out, nil
}

func (l *Loader) readCache(source string) (Loaded, bool) {
	if l.Cache == "" {
		return Loaded{}, false
	}
	b, err := os.ReadFile(l.Cache)
	if errors.Is(err, fs.ErrNotExist) || err != nil {
		return Loaded{}, false
	}
	var cf cacheFile
	if json.Unmarshal(b, &cf) != nil || cf.Source != source {
		return Loaded{}, false
	}
	c, problems := Parse(cf.Body)
	if len(problems) > 0 {
		return Loaded{}, false
	}
	return Loaded{Catalogue: c, Source: source, Commit: cf.Commit, Fetched: cf.Fetched, Cached: true}, true
}

// writeCache replaces the cache file through a fresh temp file and a rename,
// so concurrent fetches never corrupt it. Errors are ignored: the cache is
// only a fallback.
func writeCache(file string, data []byte) {
	f, err := os.CreateTemp(filepath.Dir(file), filepath.Base(file)+".tmp-*")
	if err != nil {
		return
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if werr != nil || cerr != nil || os.Chmod(f.Name(), 0o644) != nil || os.Rename(f.Name(), file) != nil {
		_ = os.Remove(f.Name())
	}
}

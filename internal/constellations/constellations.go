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
		if _, err := sources.Parse(e.Source); err != nil {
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
			tmp := l.Cache + ".tmp"
			if os.WriteFile(tmp, data, 0o644) == nil {
				_ = os.Rename(tmp, l.Cache)
			}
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

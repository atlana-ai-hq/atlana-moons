// Package plan reads an Atlana plan folder (layout v2): its streams, what each
// depends on, and which are done (US-27). It never writes to the plan.
//
// A dependency it can't read for sure blocks the stream: work that starts too
// early is worse than work that waits for someone to look.
package plan

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// CodeUnreadable is the stable code of Error.
const CodeUnreadable = "plan_unreadable"

// Error means there is a plan, but it can't be used.
type Error struct{ Message string }

func (e *Error) Error() string { return CodeUnreadable + ": " + e.Message }

// Stream is one stream of a story.
type Stream struct {
	ID     string // "us-27-s1"
	Ref    string // "stories/US-27/streams/1"
	Title  string
	Done   bool     // every task in the plan is ticked
	Deps   []string // ids of the streams that must be done first
	Unsure string   // a dependency that can't be read; it blocks the stream

	story, n int
}

// Plan is a plan folder.
type Plan struct {
	Root    string
	Streams []Stream // by story, then by stream
}

const (
	maxFile  = 256 << 10
	maxBrief = 24 << 10
)

// Find returns the plan folder of the project at root: $ATLANA_PLAN_DIR, the
// .atlana/plan pointer, .plan, or ../<project>-plan. It is "" when there is
// none.
func Find(root string, getenv func(string) string) string {
	abs := func(p string) string {
		if !filepath.IsAbs(p) {
			p = filepath.Join(root, filepath.FromSlash(p))
		}
		return p
	}
	if getenv != nil {
		if p := getenv("ATLANA_PLAN_DIR"); p != "" {
			return abs(p)
		}
	}
	if b, err := os.ReadFile(filepath.Join(root, ".atlana", "plan")); err == nil {
		if p := strings.TrimSpace(string(b)); p != "" {
			return abs(p)
		}
	}
	for _, p := range []string{".plan", filepath.Join("..", filepath.Base(root)+"-plan")} {
		if _, err := os.Stat(filepath.Join(root, p, "plan.yml")); err == nil {
			return filepath.Join(root, p)
		}
	}
	return ""
}

// Load reads the plan at dir.
func Load(dir string) (*Plan, error) {
	root, err := os.OpenRoot(dir) // links that leave the plan are refused
	if err != nil {
		return nil, &Error{i18n.Sprintf("can't open the plan folder: %v", err)}
	}
	defer root.Close()
	b, err := read(root, "plan.yml")
	if err != nil {
		return nil, &Error{i18n.Sprintf("can't read plan.yml: %v", err)}
	}
	var meta struct {
		Version int `yaml:"version"`
	}
	if err := yaml.Unmarshal(b, &meta); err != nil {
		return nil, &Error{i18n.Sprintf("can't read plan.yml: %v", err)}
	}
	if meta.Version != 2 {
		return nil, &Error{i18n.Sprintf("plan layout version %d isn't supported (version 2 is)", meta.Version)}
	}
	p := &Plan{Root: dir}
	byStory := map[int][]string{}
	storyDeps := map[int]string{}
	raw := map[string]string{}
	stories, err := numbered(root, "stories", "US-")
	if err != nil {
		return nil, &Error{i18n.Sprintf("can't read the stories: %v", err)}
	}
	for _, s := range stories {
		base := fmt.Sprintf("stories/US-%d", s)
		streams, err := numbered(root, base+"/streams", "")
		if errors.Is(err, fs.ErrNotExist) {
			continue // not broken down yet
		}
		if err != nil {
			return nil, &Error{err.Error()}
		}
		b, err := read(root, base+"/README.md")
		if err != nil {
			return nil, &Error{err.Error()}
		}
		storyDeps[s] = string(b)
		for _, n := range streams {
			st := Stream{ID: streamID(s, n), Ref: fmt.Sprintf("%s/streams/%d", base, n), story: s, n: n}
			b, err := read(root, st.Ref+"/README.md")
			if err != nil {
				return nil, &Error{err.Error()}
			}
			raw[st.ID] = string(b)
			st.Title = title(string(b))
			if st.Done, err = ticked(root, st.Ref); err != nil {
				return nil, &Error{err.Error()}
			}
			byStory[s] = append(byStory[s], st.ID)
			p.Streams = append(p.Streams, st)
		}
	}
	for i := range p.Streams {
		st := &p.Streams[i]
		for _, src := range []struct {
			text   string
			stream bool
		}{{storyDeps[st.story], false}, {raw[st.ID], true}} {
			deps, unsure := dependencies(src.text, st, src.stream, byStory)
			for _, d := range deps {
				if !slices.Contains(st.Deps, d) {
					st.Deps = append(st.Deps, d)
				}
			}
			if st.Unsure == "" {
				st.Unsure = unsure
			}
		}
	}
	return p, nil
}

func streamID(story, n int) string { return fmt.Sprintf("us-%d-s%d", story, n) }

// Stream returns the stream with this id.
func (p *Plan) Stream(id string) (Stream, bool) {
	for _, s := range p.Streams {
		if s.ID == id {
			return s, true
		}
	}
	return Stream{}, false
}

// Waiting returns the dependencies of s that aren't in done. Ticked streams
// aren't assumed done: the caller knows if someone still works on them.
func (p *Plan) Waiting(s Stream, done map[string]bool) []string {
	var out []string
	for _, d := range s.Deps {
		if !done[d] {
			out = append(out, d)
		}
	}
	return out
}

// Brief is what the plan says about a stream: its story, then the stream with
// its milestones and tasks. A long one is cut.
func (p *Plan) Brief(s Stream) (string, error) {
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return "", &Error{err.Error()}
	}
	defer root.Close()
	files := []string{path.Dir(path.Dir(s.Ref)) + "/README.md"}
	err = walk(root, s.Ref, func(f string) error { files = append(files, f); return nil })
	if err != nil {
		return "", &Error{err.Error()}
	}
	var b strings.Builder
	for _, f := range files {
		c, err := read(root, f)
		if err != nil {
			return "", &Error{err.Error()}
		}
		fmt.Fprintf(&b, "### %s\n%s\n\n", f, strings.TrimSpace(string(c)))
	}
	out := b.String()
	if len(out) > maxBrief {
		out = strings.ToValidUTF8(out[:maxBrief], "") + "\n[cut: the plan has more]\n"
	}
	return out, nil
}

// Spec is a file of the plan that says how a stream must be built.
type Spec struct {
	File  string // relative to the plan folder
	Label string // the link's text; it may name a section
	Text  string
}

// Specs returns the files linked on the "Spec" lines of the stream's files,
// or those of its story when it has none. A link that can't be read is an
// error.
func (p *Plan) Specs(s Stream) ([]Spec, error) { return p.specs(s, nil) }

// Context is everything the plan has about a stream: its story and its own
// files in docs, the specs they link to, and the links that lead nowhere.
func (p *Plan) Context(s Stream) (docs, specs []Spec, missing []string, err error) {
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return nil, nil, nil, &Error{err.Error()}
	}
	defer root.Close()
	add := func(f string) error {
		b, err := read(root, f)
		if err == nil {
			docs = append(docs, Spec{File: f, Label: title(string(b)), Text: string(b)})
		}
		return err
	}
	if err = add(path.Dir(path.Dir(s.Ref)) + "/README.md"); err == nil {
		err = walk(root, s.Ref, add)
	}
	if err != nil {
		return nil, nil, nil, &Error{err.Error()}
	}
	specs, err = p.specs(s, func(file, target string) {
		if m := file + " → " + target; !slices.Contains(missing, m) {
			missing = append(missing, m)
		}
	})
	return docs, specs, missing, err
}

// OpenTasks lists the tasks of a plan file that aren't ticked.
func OpenTasks(text string) []string {
	var out []string
	for _, m := range openTaskRe.FindAllStringSubmatch(text, -1) {
		out = append(out, strings.TrimSpace(m[1]))
	}
	return out
}

// specs reports a link it can't read to missing, or fails when that is nil.
func (p *Plan) specs(s Stream, missing func(file, target string)) ([]Spec, error) {
	root, err := os.OpenRoot(p.Root)
	if err != nil {
		return nil, &Error{err.Error()}
	}
	defer root.Close()
	var out []Spec
	add := func(file, text string) error {
		for _, l := range specLinkRe.FindAllStringSubmatch(text, -1) {
			target, _, _ := strings.Cut(l[2], "#")
			if target == "" || strings.Contains(target, "://") {
				continue
			}
			name := path.Join(path.Dir(file), target)
			if i := slices.IndexFunc(out, func(o Spec) bool { return o.File == name }); i >= 0 {
				if !strings.Contains(out[i].Label, l[1]) {
					out[i].Label += "; " + l[1]
				}
				continue
			}
			b, err := read(root, name)
			if err != nil && missing != nil {
				missing(file, target)
				continue
			}
			if err != nil {
				return &Error{i18n.Sprintf("%s links to a spec that can't be read: %v", file, err)}
			}
			out = append(out, Spec{File: name, Label: l[1], Text: string(b)})
		}
		return nil
	}
	err = walk(root, s.Ref, func(f string) error {
		b, err := read(root, f)
		if err != nil {
			return err
		}
		for _, m := range specLineRe.FindAllStringSubmatch(string(b), -1) {
			if err := add(f, m[1]); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil && len(out) == 0 {
		story := path.Dir(path.Dir(s.Ref)) + "/README.md"
		var b []byte
		if b, err = read(root, story); err == nil {
			if _, rest, ok := strings.Cut("\n"+string(b), "\n## Spec\n"); ok {
				rest, _, _ = strings.Cut(rest, "\n## ")
				err = add(story, rest)
			}
		}
	}
	if err != nil {
		var pe *Error
		if errors.As(err, &pe) {
			return nil, pe
		}
		return nil, &Error{err.Error()}
	}
	return out, nil
}

var (
	specLineRe = regexp.MustCompile(`(?m)^\*\*Spec:\*\*[ \t]*(.*)$`)
	specLinkRe = regexp.MustCompile(`\[([^\]]*)\]\(([^)\s]*)\)`)
	dependsRe  = regexp.MustCompile(`(?m)^\*\*Depends on:\*\*[ \t]*(.*)$`)
	linkRe     = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	noneRe     = regexp.MustCompile(`^None\b`)
	noteRe     = regexp.MustCompile(`\s*\([^()]*\)`)
	relatedRe  = regexp.MustCompile(`^RELATED TO\s|\(RELATED TO\)`)
	storyRe    = regexp.MustCompile(`^(?:BLOCKED BY |NEXT after )?US-(\d+)(?: streams? (\d+)(?:\s*[–-]\s*(\d+))?)?$`)
	streamRe   = regexp.MustCompile(`^(?:BLOCKED BY |NEXT after )?[Ss]treams? (\d+)(?:\s*[–-]\s*(\d+))?$`)
	openTaskRe = regexp.MustCompile(`(?m)^\s*- \[ \][ \t]*(.*)$`)
	taskRe     = regexp.MustCompile(`(?m)^\s*- \[([ xX])\]`)
)

// dependencies reads the "Depends on" line of a story or stream README.
func dependencies(readme string, st *Stream, ofStream bool, byStory map[int][]string) (deps []string, unsure string) {
	m := dependsRe.FindStringSubmatch(readme)
	if m == nil || strings.TrimSpace(m[1]) == "" {
		return nil, i18n.T("no \"Depends on\" line")
	}
	line := strings.TrimSpace(linkRe.ReplaceAllString(m[1], "$1"))
	if noneRe.MatchString(line) {
		return nil, ""
	}
	for _, item := range split(line) {
		if relatedRe.MatchString(item) {
			continue // informative
		}
		clean := strings.TrimSpace(noteRe.ReplaceAllString(item, ""))
		story, from, to := 0, "", ""
		if m := storyRe.FindStringSubmatch(clean); m != nil {
			story, _ = strconv.Atoi(m[1])
			from, to = m[2], m[3]
		} else if m := streamRe.FindStringSubmatch(clean); m != nil && ofStream {
			story, from, to = st.story, m[1], m[2]
		} else {
			return deps, strconv.Quote(item)
		}
		if from == "" {
			if len(byStory[story]) == 0 || story == st.story {
				return deps, strconv.Quote(item)
			}
			deps = append(deps, byStory[story]...)
			continue
		}
		a, _ := strconv.Atoi(from)
		z := a
		if to != "" {
			z, _ = strconv.Atoi(to)
		}
		if z < a || z-a > 100 {
			return deps, strconv.Quote(item)
		}
		for n := a; n <= z; n++ {
			id := streamID(story, n)
			if id == st.ID || !slices.Contains(byStory[story], id) {
				return deps, strconv.Quote(item)
			}
			deps = append(deps, id)
		}
	}
	return deps, ""
}

// split cuts a list at the commas and semicolons outside parentheses.
func split(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		case ',', ';':
			if depth <= 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	return append(out, strings.TrimSpace(s[start:]))
}

// title is the first heading, without "US-27 · Stream 1: ".
func title(readme string) string {
	for _, l := range strings.Split(readme, "\n") {
		if h, ok := strings.CutPrefix(l, "# "); ok {
			if _, t, ok := strings.Cut(h, ": "); ok {
				h = t
			}
			return strings.TrimSpace(h)
		}
	}
	return ""
}

// ticked reports whether dir has tasks and all of them are ticked.
func ticked(root *os.Root, dir string) (bool, error) {
	done, open := 0, 0
	err := walk(root, dir, func(f string) error {
		b, err := read(root, f)
		for _, m := range taskRe.FindAllSubmatch(b, -1) {
			if string(m[1]) == " " {
				open++
			} else {
				done++
			}
		}
		return err
	})
	return done > 0 && open == 0, err
}

// walk calls f for each Markdown file under dir, in order.
func walk(root *os.Root, dir string, f func(string) error) error {
	return fs.WalkDir(root.FS(), dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(p) != ".md" {
			return err
		}
		return f(p)
	})
}

func read(root *os.Root, name string) ([]byte, error) {
	fi, err := root.Stat(name)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxFile {
		return nil, errors.New(i18n.Sprintf("%s isn't a plan file, or is too big", name))
	}
	return root.ReadFile(name)
}

// numbered lists the folders of dir named prefix and a number, by number.
func numbered(root *os.Root, dir, prefix string) ([]int, error) {
	ents, err := fs.ReadDir(root.FS(), dir)
	if err != nil {
		return nil, err
	}
	var out []int
	for _, e := range ents {
		rest, ok := strings.CutPrefix(e.Name(), prefix)
		if n, err := strconv.Atoi(rest); ok && err == nil && n > 0 && e.IsDir() && strconv.Itoa(n) == rest {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return out, nil
}

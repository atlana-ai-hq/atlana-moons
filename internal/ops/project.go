package ops

import (
	"cmp"
	"context"
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/gitinspect"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/plan"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
)

func (d Deps) projectOps() ([]Operation, error) {
	inventory, err := New(Definition{
		ID: "project.inventory", Version: 1, Summary: "count the tracked files and find the modules, scripts and packs",
		Needs: []Capability{Read}, Limits: Limits{TimeoutMS: 30_000, MaxOutputBytes: 128 << 10},
	}, d.inventory)
	if err != nil {
		return nil, err
	}
	context, err := New(Definition{
		ID: "plan.context", Version: 1, Summary: "list the plan's streams, one stream's files and open tasks, or page through a file",
		Needs: []Capability{Read}, Limits: Limits{TimeoutMS: 30_000, MaxOutputBytes: 256 << 10},
	}, d.planContext)
	return []Operation{inventory, context}, err
}

// Count is a name and how many files it has.
type Count struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
}

// Module is a folder with a build manifest.
type Module struct {
	Kind string `json:"kind"` // go, elixir, rust, node, python
	Dir  string `json:"dir"`  // "." is the project folder
	Name string `json:"name,omitempty"`
	Go   string `json:"go,omitempty"` // the version go.mod asks for
}

// DeclaredScript is a script script.run can run.
type DeclaredScript struct {
	Moon     string `json:"moon"`
	Script   string `json:"script"`
	ReadOnly bool   `json:"read_only"`
}

// PackState is a pack and whether a person turned it on here.
type PackState struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	Problem string `json:"problem,omitempty"`
}

// InventoryOutput is project.inventory's output. It covers tracked files only.
type InventoryOutput struct {
	Files      int              `json:"files"`
	Folders    []Count          `json:"folders"`    // the top level, most files first
	Extensions []Count          `json:"extensions"` // most files first
	Modules    []Module         `json:"modules"`
	Scripts    []DeclaredScript `json:"scripts"`
	Packs      []PackState      `json:"packs"`
}

const (
	maxCounts  = 40
	maxModules = 50
	maxScripts = 100
)

var manifests = map[string]string{"go.mod": "go", "mix.exs": "elixir", "Cargo.toml": "rust", "package.json": "node", "pyproject.toml": "python"}

func (d Deps) inventory(context.Context, noInput) (Job, *Outcome) {
	return Job{Run: func(ctx context.Context) Outcome {
		g, no := d.open(ctx, d.Root)
		if no != nil {
			return *no
		}
		snap, _, err := snapshot(ctx, g)
		if err != nil {
			return gitOutcome(ctx, err)
		}
		files, err := g.Tracked(ctx)
		if err != nil {
			return gitOutcome(ctx, err)
		}
		out := InventoryOutput{Files: len(files), Modules: []Module{}, Scripts: []DeclaredScript{}, Packs: []PackState{}}
		folders, exts := map[string]int{}, map[string]int{}
		cut := false
		for _, f := range files {
			top, _, nested := strings.Cut(f, "/")
			if !nested {
				top = "."
			}
			folders[top]++
			ext := path.Ext(f)
			if ext == "" || ext == path.Base(f) {
				ext = path.Base(f)
			}
			exts[ext]++
			kind := manifests[path.Base(f)]
			if kind == "" {
				continue
			}
			if len(out.Modules) == maxModules {
				cut = true
				continue
			}
			m := Module{Kind: kind, Dir: path.Dir(f)}
			if kind == "go" {
				if b, err := g.ReadFile(f, 1<<20); err == nil {
					m.Name, m.Go = goMod(b)
				}
			}
			out.Modules = append(out.Modules, m)
		}
		var a, b bool
		out.Folders, a = top(folders)
		out.Extensions, b = top(exts)
		cut = cut || a || b
		res, err := d.Load()
		if err != nil {
			return fail(Failed, CodeProjectUnreadable, err.Error())
		}
		for _, l := range res.Moons {
			for _, s := range l.Moon.Scripts {
				if len(out.Scripts) == maxScripts {
					cut = true
					break
				}
				out.Scripts = append(out.Scripts, DeclaredScript{l.Moon.Name, s.Name, s.ReadOnly})
			}
		}
		st := PackState{ID: GoPack}
		if p, err := d.Pack(GoPack); err != nil {
			st.Problem = err.Error()
		} else if st.Enabled, err = d.PackEnabled(p); err != nil {
			st.Problem = err.Error()
		}
		out.Packs = append(out.Packs, st)
		return Outcome{Status: Success, Output: out, Snapshot: &snap, Truncated: cut}
	}}, nil
}

func top(m map[string]int) (list []Count, cut bool) {
	list = []Count{}
	for n, c := range m {
		list = append(list, Count{n, c})
	}
	slices.SortFunc(list, func(a, b Count) int {
		return cmp.Or(cmp.Compare(b.Files, a.Files), cmp.Compare(a.Name, b.Name))
	})
	if len(list) > maxCounts {
		return list[:maxCounts], true
	}
	return list, false
}

var (
	modNameRE = regexp.MustCompile(`(?m)^module[ \t]+"?([^\s"]+)`)
	modGoRE   = regexp.MustCompile(`(?m)^go[ \t]+(\S+)`)
)

// goMod reads the module path and the go version of a go.mod file.
func goMod(b []byte) (name, version string) {
	if m := modNameRE.FindSubmatch(b); m != nil {
		name = string(m[1])
	}
	if m := modGoRE.FindSubmatch(b); m != nil {
		version = string(m[1])
	}
	return name, version
}

type planInput struct {
	Stream string `json:"stream,omitempty"` // us-27-s1
	Task   string `json:"task,omitempty"`   // a task started from the plan: its stream
	File   string `json:"file,omitempty"`   // one of the stream's files or specs
	Offset int    `json:"offset,omitempty"`
}

// PlanOutput is plan.context's output. The plan's text is untrusted.
type PlanOutput struct {
	Streams []PlanStream  `json:"streams,omitempty"` // without a stream
	Stream  *PlanStream   `json:"stream,omitempty"`
	Files   []PlanFile    `json:"files,omitempty"`
	Open    []PlanTask    `json:"open_tasks,omitempty"`
	Missing []string      `json:"missing,omitempty"` // links the plan has and can't follow
	Text    *PlanFileText `json:"text,omitempty"`    // with a file
	Next    int           `json:"next_offset,omitempty"`
}

// PlanStream is a stream of the plan.
type PlanStream struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Done  bool     `json:"done"` // every task is ticked
	Deps  []string `json:"depends_on,omitempty"`
	// Unsure is a dependency that can't be read; it blocks the stream.
	Unsure string `json:"unsure,omitempty"`
}

// PlanFile is a file of the plan folder.
type PlanFile struct {
	File   string `json:"file"`
	Title  string `json:"title,omitempty"`
	Spec   bool   `json:"spec,omitempty"`
	Bytes  int    `json:"bytes"`
	Digest string `json:"digest"`
}

// PlanTask is a task that isn't ticked.
type PlanTask struct {
	File string `json:"file"`
	Task string `json:"task"`
}

// PlanFileText is one page of a plan file.
type PlanFileText struct {
	PlanFile
	Text string `json:"text"`
}

const (
	maxStreams = 200
	maxOpen    = 100
	maxTitle   = 300
)

func (d Deps) planContext(_ context.Context, in planInput) (Job, *Outcome) {
	if in.Offset < 0 || in.Stream != "" && in.Task != "" || in.File != "" && in.Stream == "" && in.Task == "" {
		o := fail(Blocked, CodeInvalidInput, i18n.T("give stream or task, not both; file needs one of them, and offset can't be negative"))
		return Job{}, &o
	}
	return Job{Run: func(context.Context) Outcome {
		o := d.readPlan(in)
		o.TaskID = in.Task
		return o
	}}, nil
}

func (d Deps) readPlan(in planInput) Outcome {
	dir := d.PlanDir()
	if dir == "" {
		return fail(Blocked, CodePlanNotFound, i18n.T("this project has no plan folder (see .atlana/plan)"))
	}
	p, err := plan.Load(dir)
	if err != nil {
		return planFailure(err)
	}
	id := in.Stream
	if in.Task != "" {
		t, err := d.Task(in.Task)
		if err != nil {
			return fail(Blocked, CodeTaskNotFound, err.Error())
		}
		if id = t.Stream; id == "" {
			return fail(Blocked, CodeStreamNotFound, i18n.Sprintf("task %s wasn't started from the plan", in.Task))
		}
	}
	if id == "" {
		out := PlanOutput{Streams: []PlanStream{}}
		for _, s := range p.Streams[:min(maxStreams, len(p.Streams))] {
			out.Streams = append(out.Streams, planStream(s))
		}
		return Outcome{Status: Success, Output: out, Truncated: len(p.Streams) > maxStreams}
	}
	s, ok := p.Stream(id)
	if !ok {
		return fail(Blocked, CodeStreamNotFound, i18n.Sprintf("the plan has no stream %q", id))
	}
	docs, specs, missing, err := p.Context(s)
	if err != nil {
		return planFailure(err)
	}
	st := planStream(s)
	out := PlanOutput{Stream: &st}
	o := Outcome{Status: Success}
	for i, f := range slices.Concat(docs, specs) {
		pf := PlanFile{File: f.File, Title: clip(f.Label), Spec: i >= len(docs), Bytes: len(f.Text), Digest: gitinspect.Digest([]byte(f.Text))}
		if in.File == f.File {
			text, _ := redact(scripts.Sanitize([]byte(f.Text)))
			out.Text = &PlanFileText{PlanFile: pf}
			out.Text.Text, out.Next = gitinspect.Page(text, in.Offset, patchPage)
			o.Output, o.Truncated = out, out.Next != 0
			return o
		}
		out.Files = append(out.Files, pf)
		if pf.Spec {
			continue
		}
		for _, t := range plan.OpenTasks(f.Text) {
			if len(out.Open) == maxOpen {
				o.Truncated = true
				break
			}
			out.Open = append(out.Open, PlanTask{f.File, clip(t)})
		}
	}
	if in.File != "" {
		return fail(Blocked, CodeInvalidInput, i18n.Sprintf("%q isn't one of the files listed for stream %s", in.File, id))
	}
	out.Missing = missing
	o.Output = out
	return o
}

func planStream(s plan.Stream) PlanStream {
	return PlanStream{ID: s.ID, Title: clip(s.Title), Done: s.Done, Deps: s.Deps, Unsure: clip(s.Unsure)}
}

func planFailure(err error) Outcome {
	var e *plan.Error
	if errors.As(err, &e) {
		return fail(Blocked, CodePlanUnreadable, e.Message)
	}
	return fail(Blocked, CodePlanUnreadable, err.Error())
}

func clip(s string) string {
	s = scripts.Sanitize([]byte(s))
	if len(s) <= maxTitle {
		return s
	}
	return strings.ToValidUTF8(s[:maxTitle], "") + "…"
}

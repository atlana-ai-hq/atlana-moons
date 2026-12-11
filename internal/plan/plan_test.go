package plan

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func write(t *testing.T, root string, files map[string]string) string {
	t.Helper()
	for p, c := range files {
		full := filepath.Join(root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(c), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// fixture builds a plan. Keys are "story" or "story/stream", values the
// "Depends on" text; a stream in done has its tasks ticked.
func fixture(t *testing.T, deps map[string]string, done ...string) string {
	t.Helper()
	files := map[string]string{"plan.yml": "version: 2\n"}
	for k, d := range deps {
		story, stream, ok := strings.Cut(k, "/")
		if !ok {
			files["stories/US-"+story+"/README.md"] = "# US-" + story + ": Story\n\n**Depends on:** " + d + "\n"
			continue
		}
		base := "stories/US-" + story + "/streams/" + stream
		files[base+"/README.md"] = "# US-" + story + " · Stream " + stream + ": Title " + k + "\n\n**Depends on:** " + d + "\n"
		box := " "
		for _, x := range done {
			if x == k {
				box = "x"
			}
		}
		files[base+"/milestones/1/1.1.md"] = "- [x] one\n- [" + box + "] two " + k + "\n"
	}
	return write(t, t.TempDir(), files)
}

func load(t *testing.T, dir string) *Plan {
	t.Helper()
	p, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func ready(p *Plan, done ...string) []string {
	m := map[string]bool{}
	for _, d := range done {
		m[d] = true
	}
	for _, s := range p.Streams {
		m[s.ID] = m[s.ID] || s.Done
	}
	var out []string
	for _, s := range p.Streams {
		if !m[s.ID] && s.Unsure == "" && len(p.Waiting(s, m)) == 0 {
			out = append(out, s.ID)
		}
	}
	return out
}

func TestReadySets(t *testing.T) {
	linear := load(t, fixture(t, map[string]string{"1": "None", "1/1": "None", "1/2": "Stream 1", "1/3": "Stream 2"}))
	diamond := load(t, fixture(t, map[string]string{
		"1": "None", "1/1": "None", "2": "[US-1](../US-1/) (BLOCKED BY)", "2/1": "None",
		"3": "BLOCKED BY [US-1](../US-1/)", "3/1": "None", "10": "US-2, US-3", "10/1": "None"}))
	free := load(t, fixture(t, map[string]string{"1": "None", "1/1": "None", "1/2": "None"}))
	for _, c := range []struct {
		p    *Plan
		done []string
		want []string
	}{
		{linear, nil, []string{"us-1-s1"}},
		{linear, []string{"us-1-s1"}, []string{"us-1-s2"}},
		{diamond, nil, []string{"us-1-s1"}},
		{diamond, []string{"us-1-s1"}, []string{"us-2-s1", "us-3-s1"}},
		{diamond, []string{"us-1-s1", "us-2-s1"}, []string{"us-3-s1"}},
		{diamond, []string{"us-1-s1", "us-2-s1", "us-3-s1"}, []string{"us-10-s1"}},
		{free, nil, []string{"us-1-s1", "us-1-s2"}},
	} {
		if got := ready(c.p, c.done...); !reflect.DeepEqual(got, c.want) {
			t.Errorf("done %v: ready %v, want %v", c.done, got, c.want)
		}
	}
	ticked := load(t, fixture(t, map[string]string{"1": "None", "1/1": "None", "1/2": "Stream 1"}, "1/1"))
	if got := ready(ticked); !reflect.DeepEqual(got, []string{"us-1-s2"}) {
		t.Errorf("ticked plan: %v", got)
	}
	if s := ticked.Streams[0]; !s.Done || s.Title != "Title 1/1" || s.Ref != "stories/US-1/streams/1" {
		t.Errorf("%+v", s)
	}
	loop := load(t, fixture(t, map[string]string{"1": "None", "1/1": "Stream 2", "1/2": "Stream 1"}))
	if got := ready(loop); got != nil {
		t.Errorf("a cycle is ready: %v", got)
	}
}

// The forms real plans use; anything else blocks instead of being guessed.
func TestDependencyForms(t *testing.T) {
	two := []string{"us-1-s1", "us-1-s2"}
	for text, want := range map[string][]string{
		"None": nil, "None (pairs well with US-1)": nil, "None. Blocks: US-9": nil,
		"US-1": two, "US-1 (merged)": two, "NEXT after [US-1](../US-1/), RELATED TO [US-2](../US-2/)": two,
		"BLOCKED BY US-1, BLOCKED BY US-2":                             {"us-1-s1", "us-1-s2", "us-2-s1"},
		"[US-2](../US-2/) (BLOCKED BY), [US-1](../US-1/) (RELATED TO)": {"us-2-s1"},
		"US-1 stream 2": {"us-1-s2"},
		"Stream 1":      {"us-3-s1"}, "Streams 1–2": {"us-3-s1", "us-3-s2"}, "Streams 1-2": {"us-3-s1", "us-3-s2"},
		"Stream 1, [US-2](../../../US-2/) (BLOCKED BY)": {"us-3-s1", "us-2-s1"},
	} {
		p := load(t, fixture(t, map[string]string{"1": "None", "1/1": "None", "1/2": "None", "2": "None", "2/1": "None", "3": "None", "3/1": "None", "3/2": "None", "3/3": text}))
		s, _ := p.Stream("us-3-s3")
		if s.Unsure != "" || !reflect.DeepEqual(s.Deps, want) {
			t.Errorf("%q: %v, unsure %q; want %v", text, s.Deps, s.Unsure, want)
		}
	}
	for _, text := range []string{"", "Owner tests in task 4.1.1.1", "US-99", "US-1 stream 7", "Stream 3", "Streams 2–1", "US-1 and US-2", "US-3", "Nonesuch", "US-1. Also the drawing", "other US-1 merged", "US-1; a release"} {
		p := load(t, fixture(t, map[string]string{"1": "None", "1/1": "None", "2": "None", "2/1": "None", "3": "None", "3/1": "None", "3/2": "None", "3/3": text}))
		if s, _ := p.Stream("us-3-s3"); s.Unsure == "" {
			t.Errorf("%q was read as %v", text, s.Deps)
		}
	}
	// A story's own line can't name a bare stream.
	p := load(t, fixture(t, map[string]string{"1": "Stream 1", "1/1": "None"}))
	if p.Streams[0].Unsure == "" {
		t.Error("story-level stream accepted")
	}
}

func TestUnreadable(t *testing.T) {
	newer := write(t, t.TempDir(), map[string]string{"plan.yml": "version: 3\n"})
	noStories := write(t, t.TempDir(), map[string]string{"plan.yml": "version: 2\n"})
	noReadme := write(t, t.TempDir(), map[string]string{"plan.yml": "version: 2\n", "stories/US-1/README.md": "x", "stories/US-1/streams/1/x.md": "x"})
	for _, dir := range []string{filepath.Join(t.TempDir(), "missing"), t.TempDir(), newer, noStories, noReadme} {
		var e *Error
		if _, err := Load(dir); !errors.As(err, &e) || !strings.HasPrefix(err.Error(), "plan_unreadable: ") {
			t.Errorf("%s: %v", dir, err)
		}
	}
	secret := write(t, t.TempDir(), map[string]string{"key.md": "SECRET"})
	dir := fixture(t, map[string]string{"1": "None", "1/1": "None"})
	if err := os.Symlink(filepath.Join(secret, "key.md"), filepath.Join(dir, "stories", "US-1", "streams", "1", "z.md")); err != nil {
		t.Skip(err)
	}
	if _, err := Load(dir); err == nil {
		t.Error("followed a link out of the plan")
	}
}

func TestBrief(t *testing.T) {
	dir := fixture(t, map[string]string{"1": "None", "1/1": "None", "1/2": "None"})
	p := load(t, dir)
	b, err := p.Brief(p.Streams[0])
	if err != nil || !strings.Contains(b, "# US-1: Story") || !strings.Contains(b, "two 1/1") || strings.Contains(b, "two 1/2") {
		t.Errorf("%v\n%s", err, b)
	}
	write(t, dir, map[string]string{"stories/US-1/streams/1/milestones/1/1.2.md": strings.Repeat("é", maxBrief)})
	if b, _ := p.Brief(p.Streams[0]); len(b) > maxBrief+100 || !strings.Contains(b, "[cut") {
		t.Errorf("brief of %d bytes", len(b))
	}
}

func TestFind(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "app")
	write(t, root, map[string]string{"x": ""})
	env := func(v string) func(string) string { return func(string) string { return v } }
	if got := Find(root, env("")); got != "" {
		t.Errorf("found %q", got)
	}
	write(t, base, map[string]string{"app-plan/plan.yml": "version: 2"})
	if got := Find(root, nil); got != filepath.Join(base, "app-plan") {
		t.Errorf("sibling: %q", got)
	}
	write(t, root, map[string]string{".plan/plan.yml": "version: 2"})
	if got := Find(root, nil); got != filepath.Join(root, ".plan") {
		t.Errorf("in project: %q", got)
	}
	write(t, root, map[string]string{".atlana/plan": "../other/plan\n"})
	if got := Find(root, nil); got != filepath.Join(base, "other", "plan") {
		t.Errorf("pointer: %q", got)
	}
	if got := Find(root, env("/p")); got != "/p" {
		t.Errorf("env: %q", got)
	}
}

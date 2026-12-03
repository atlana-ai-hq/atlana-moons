package constellations

import (
	"path"
	"strings"
	"testing"
)

// FuzzParse checks that every entry Parse accepts turns into a ref, and that
// in-repo entries stay inside the catalogue's folder.
func FuzzParse(f *testing.F) {
	f.Add([]byte(`{"v":1,"entries":[{"name":"a","kind":"moon","source":"./moons/a","description":"d"}]}`))
	f.Add([]byte(`{"v":1,"entries":[{"name":"a","kind":"moon","source":"./../x","description":"d"}]}`))
	f.Add([]byte(`{"v":1,"entries":[{"name":"a","kind":"pack","source":"github:o/r//p@v","description":"d"}]}`))
	f.Add([]byte(`{"v":1,"entries":[{"name":"a","kind":"pack","source":"github:./..//x","description":"d"}]}`))
	f.Fuzz(func(t *testing.T, b []byte) {
		c, problems := Parse(b)
		if len(problems) > 0 {
			return
		}
		for _, e := range c.Entries {
			r, err := e.Ref("github:o/r//cat@main", "")
			if err != nil {
				t.Fatalf("Parse accepted entry whose Ref fails: %q %v", e.Source, err)
			}
			if e.InRepo() {
				if r.Owner != "o" || r.Repo != "r" || !strings.HasPrefix(r.Path, "cat/") {
					t.Fatalf("in-repo entry left catalogue: %q -> %+v", e.Source, r)
				}
				if p := path.Clean(r.Path); p != r.Path || strings.HasPrefix(p, "../") {
					t.Fatalf("unclean path %q", r.Path)
				}
			}
		}
	})
}

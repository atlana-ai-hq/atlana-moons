package constellations

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	good := `{"v":1,"entries":[{"name":"moon-kit","kind":"moon","source":"github:acme/kit","description":"x"}]}`
	if c, p := Parse([]byte(good)); len(p) > 0 || len(c.Entries) != 1 {
		t.Fatalf("%v %v", c, p)
	}
	for name, bad := range map[string]string{
		"json":      `{`,
		"version":   `{"v":2,"entries":[]}`,
		"kind":      `{"v":1,"entries":[{"name":"ab","kind":"tool","source":"github:a/b","description":"x"}]}`,
		"source":    `{"v":1,"entries":[{"name":"ab","kind":"moon","source":"https://x","description":"x"}]}`,
		"bad ref":   `{"v":1,"entries":[{"name":"ab","kind":"moon","source":"github:a","description":"x"}]}`,
		"duplicate": `{"v":1,"entries":[{"name":"ab","kind":"moon","source":"github:a/b","description":"x"},{"name":"ab","kind":"pack","source":"github:a/c","description":"y"}]}`,
		"extra":     `{"v":1,"entries":[{"name":"ab","kind":"moon","source":"github:a/b","description":"x","run":"rm -rf /"}]}`,
	} {
		if _, p := Parse([]byte(bad)); len(p) == 0 {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSearch(t *testing.T) {
	c := Catalogue{Entries: []Entry{
		{Name: "zeta", Kind: KindMoon, Description: "Reviews Go", Tags: []string{"go"}},
		{Name: "alpha", Kind: KindPack, Description: "Go MCP tools"},
		{Name: "beta", Kind: KindMoon, Description: "Writes docs"},
	}}
	got := c.Search([]string{"GO"}, "")
	if len(got) != 2 || got[0].Name != "alpha" {
		t.Errorf("%v", got)
	}
	if got := c.Search([]string{"go", "reviews"}, KindMoon); len(got) != 1 || got[0].Name != "zeta" {
		t.Errorf("%v", got)
	}
	if got := c.Search(nil, ""); len(got) != 3 || !strings.HasPrefix(got[2].Name, "zeta") {
		t.Errorf("%v", got)
	}
}

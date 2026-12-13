package fallback

import (
	"slices"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

type capable struct {
	fake
	caps []string
}

func (c *capable) Capabilities() []string { return c.caps }

func TestCapabilitiesAreShared(t *testing.T) {
	all := &capable{fake{id: "a"}, []string{"read", "ask", "write"}}
	rw := &capable{fake{id: "b"}, []string{"read", "write"}}
	for _, c := range []struct {
		entries []provider.Driver
		want    []string
	}{
		{[]provider.Driver{all}, []string{"read", "ask", "write"}},
		{[]provider.Driver{all, rw}, []string{"read", "write"}},
		{[]provider.Driver{all, &fake{id: "chat"}}, []string{}},
	} {
		d := &Driver{}
		for _, e := range c.entries {
			d.Entries = append(d.Entries, Entry{Driver: e})
		}
		got := provider.Capabilities(d)
		if len(got) != len(c.want) || (len(got) > 0 && !slices.Equal(got, c.want)) {
			t.Errorf("%v: got %v want %v", c.entries, got, c.want)
		}
	}
}

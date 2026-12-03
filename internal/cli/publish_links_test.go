package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/constellations"
)

// Audit run 2 (h-local): publish --into followed links at checkout/moons and
// checkout/constellations.json and wrote outside the checkout.
func TestPublishIntoRefusesLinks(t *testing.T) {
	tests := []struct {
		name  string
		plant func(t *testing.T, co, outside string)
	}{
		{"moons is a link", func(t *testing.T, co, outside string) {
			if err := os.Symlink(outside, filepath.Join(co, "moons")); err != nil {
				t.Fatal(err)
			}
		}},
		{"catalogue is a link", func(t *testing.T, co, outside string) {
			if err := os.Symlink(filepath.Join(outside, "out.json"), filepath.Join(co, constellations.File)); err != nil {
				t.Fatal(err)
			}
		}},
		{"moons is a file", func(t *testing.T, co, outside string) {
			if err := os.WriteFile(filepath.Join(co, "moons"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}},
		{"catalogue is a folder", func(t *testing.T, co, outside string) {
			if err := os.Mkdir(filepath.Join(co, constellations.File), 0o755); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			moon := filepath.Join(base, "src", "alpha")
			if err := os.MkdirAll(moon, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(moon, "moon.yaml"), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			outside := filepath.Join(base, "outside")
			co := filepath.Join(base, "checkout")
			for _, d := range []string{outside, co} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			tt.plant(t, co, outside)
			e := constellations.Entry{Name: "alpha", Kind: "moon", Source: "./moons/alpha", Description: "d"}
			err := publishInto(co, moon, e, true)
			if err == nil || !strings.Contains(err.Error(), "refusing to write through it") {
				t.Fatalf("err = %v, want a refusal", err)
			}
			if ents, _ := os.ReadDir(outside); len(ents) != 0 {
				t.Fatalf("wrote outside the checkout: %v", ents)
			}
		})
	}
}

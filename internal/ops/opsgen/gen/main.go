// Command gen writes the files opsgen makes, under -root (the repository).
// `go generate ./internal/ops` runs it.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/atlana-ai-hq/atlana-moons/internal/ops/opsgen"
)

func main() {
	root := flag.String("root", ".", "the repository's root")
	flag.Parse()
	defs, err := opsgen.Definitions()
	if err != nil {
		fail(err)
	}
	files, err := opsgen.Files(defs)
	if err != nil {
		fail(err)
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	for _, p := range paths {
		dst := filepath.Join(*root, filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			fail(err)
		}
		if err := os.WriteFile(dst, files[p], 0o644); err != nil {
			fail(err)
		}
	}
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "opsgen:", err)
	os.Exit(1)
}

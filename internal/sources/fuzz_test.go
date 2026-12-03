package sources

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

// FuzzParse checks that an accepted source never carries an unsafe path or
// ref, never names . or .. as owner or repo, and survives a round trip.
func FuzzParse(f *testing.F) {
	for _, s := range []string{
		"github:a/b", "github:a/b//p/q@v1", "github:a/b/p@main", "github:a/b//../x",
		"github:a/b//a/../../x@r", "github:./..//x", "github:0/0/.", "github:a/..@main",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		r, err := Parse(s)
		if err != nil {
			return
		}
		if dots(r.Owner) || dots(r.Repo) {
			t.Fatalf("dot owner or repo accepted: %q -> %+v", s, r)
		}
		if r.Path != "" {
			c := path.Clean(r.Path)
			if c != r.Path || c == ".." || strings.HasPrefix(c, "../") || path.IsAbs(c) {
				t.Fatalf("unsafe path accepted %q -> %q", s, r.Path)
			}
			root := filepath.FromSlash("/root")
			j := filepath.Join(root, filepath.FromSlash(r.Path))
			if j != root && !strings.HasPrefix(j, root+string(filepath.Separator)) {
				t.Fatalf("path escapes join: %q -> %q", s, j)
			}
		}
		if strings.Contains(r.Ref, "..") {
			t.Fatalf("ref with ..: %q", s)
		}
		if r2, err := Parse(r.String()); err != nil || r2 != r {
			t.Fatalf("roundtrip %q -> %q -> %+v %v", s, r.String(), r2, err)
		}
	})
}

type fuzzEntry struct {
	name string
	typ  byte
	body string
	link string
}

func fuzzTarball(es ...fuzzEntry) []byte {
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	for _, e := range es {
		tw.WriteHeader(&tar.Header{Name: e.name, Typeflag: e.typ, Size: int64(len(e.body)), Mode: 0o644, Linkname: e.link})
		if e.typ == tar.TypeReg {
			tw.Write([]byte(e.body))
		}
	}
	tw.Close()
	gz.Close()
	return b.Bytes()
}

// FuzzExtract checks that extract only ever writes regular files and folders
// inside dir, and never more than its limits allow.
func FuzzExtract(f *testing.F) {
	f.Add(fuzzTarball(fuzzEntry{"r-1/", tar.TypeDir, "", ""}, fuzzEntry{"r-1/a/b.txt", tar.TypeReg, "x", ""}), "")
	f.Add(fuzzTarball(fuzzEntry{"r-1/../../evil", tar.TypeReg, "x", ""}), "")
	f.Add(fuzzTarball(fuzzEntry{"r-1/a/l", tar.TypeSymlink, "", "/etc"}), "a")
	f.Add(fuzzTarball(fuzzEntry{"r-1/a/..", tar.TypeReg, "x", ""}), "a")
	f.Add(fuzzTarball(fuzzEntry{"r-1/x/../../y", tar.TypeReg, "x", ""}), "")
	f.Add(fuzzTarball(fuzzEntry{"r-1/big", tar.TypeReg, strings.Repeat("0", 4096), ""}), "")
	const maxBytes, maxEntries = 1024, 16
	f.Fuzz(func(t *testing.T, data []byte, only string) {
		base := t.TempDir()
		dir := filepath.Join(base, "out")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = extract(io.LimitReader(bytes.NewReader(data), 1<<20), dir, only, limits{bytes: maxBytes, entries: maxEntries})
		var total int64
		filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil || p == base {
				return nil
			}
			if p != dir && !strings.HasPrefix(p, dir+string(filepath.Separator)) {
				t.Fatalf("wrote outside dir: %s", p)
			}
			if d.Type()&fs.ModeSymlink != 0 || (!d.IsDir() && !d.Type().IsRegular()) {
				t.Fatalf("non-regular entry: %s", p)
			}
			if fi, err := d.Info(); err == nil && fi.Mode().IsRegular() {
				total += fi.Size()
			}
			return nil
		})
		if total > maxBytes {
			t.Fatalf("wrote %d bytes, over the %d limit", total, maxBytes)
		}
	})
}

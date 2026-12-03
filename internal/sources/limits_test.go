package sources

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"os"
	"testing"
)

// zeroBomb is a gzip'd tarball with one file of size zeros: tiny compressed,
// huge expanded.
func zeroBomb(t *testing.T, size int64) []byte {
	t.Helper()
	var b bytes.Buffer
	gz, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "moons-0123/big", Typeflag: tar.TypeReg, Size: size, Mode: 0o644}); err != nil {
		t.Fatal(err)
	}
	zero := make([]byte, 1<<20)
	for left := size; left > 0; left -= int64(len(zero)) {
		tw.Write(zero[:min(left, int64(len(zero)))])
	}
	tw.Close()
	gz.Close()
	return b.Bytes()
}

// isolateTemp points os.MkdirTemp at a fresh folder so the test can see
// whether Fetch left anything behind.
func isolateTemp(t *testing.T) string {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	return tmp
}

func assertEmpty(t *testing.T, dir string) {
	t.Helper()
	if es, _ := os.ReadDir(dir); len(es) != 0 {
		t.Errorf("temp folder left behind: %v", es)
	}
}

func TestFetchRefusesAGzipBomb(t *testing.T) {
	bomb := zeroBomb(t, 128<<20)
	if len(bomb) > 200<<10 {
		t.Fatalf("bomb is %d bytes compressed; want about 130 KB", len(bomb))
	}
	g := newGitHub(t, bomb)
	tmp := isolateTemp(t)
	fe := g.fetcher()
	fe.MaxExtract = 64 << 20 // well under the 128 MiB it expands to
	r, _ := Parse("github:acme/moons@main")
	f, err := fe.Fetch(context.Background(), r)
	if f != nil {
		f.Cleanup()
	}
	if !errors.Is(err, errTooBig) {
		t.Fatalf("bomb: %v", err)
	}
	assertEmpty(t, tmp)
}

func TestExtractBudgetIsTotal(t *testing.T) {
	tb := tarball(t, file{name: "r-1/a", body: "12345"}, file{name: "r-1/b", body: "12345"})
	if err := extract(bytes.NewReader(tb), t.TempDir(), "", limits{bytes: 9, entries: 10}); !errors.Is(err, errTooBig) {
		t.Errorf("two files over the total: %v", err)
	}
	if err := extract(bytes.NewReader(tb), t.TempDir(), "", limits{bytes: 10, entries: 10}); err != nil {
		t.Errorf("exactly the budget: %v", err)
	}
}

func TestFetchRefusesTooManyEntries(t *testing.T) {
	files := make([]file, 0, DefaultMaxEntries+1)
	files = append(files, file{name: "moons-0123/"})
	for len(files) < DefaultMaxEntries+1 {
		files = append(files, file{name: "moons-0123/d/"})
	}
	g := newGitHub(t, tarball(t, files...))
	tmp := isolateTemp(t)
	if _, err := fetch(t, g, "github:acme/moons@main"); !errors.Is(err, errTooMany) {
		t.Fatalf("20001 entries: %v", err)
	}
	assertEmpty(t, tmp)
	g.tar = tarball(t, files[:DefaultMaxEntries]...)
	if _, err := fetch(t, g, "github:acme/moons@main"); err != nil {
		t.Fatalf("20000 entries: %v", err)
	}
}

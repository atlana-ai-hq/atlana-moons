//go:build unix

package gitinspect

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
)

// objects is every file git keeps, with a digest of its content.
func objects(t *testing.T, r *repo) (list []string) {
	t.Helper()
	err := filepath.WalkDir(filepath.Join(r.dir, ".git"), func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		var b []byte
		if !d.IsDir() {
			b, err = os.ReadFile(p)
		}
		list = append(list, p+" "+Digest(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return list
}

// A trial merge names the conflicts and leaves nothing in the repository.
func TestTrialMerge(t *testing.T) {
	r := newRepo(t)
	r.put("a b.txt", "one\n")
	r.put("dir/ç.txt", "one\n")
	base := r.commit("base")
	r.git("checkout", "-q", "-b", "task")
	r.put("a b.txt", "task\n")
	r.put("dir/ç.txt", "task\n")
	task := r.commit("task")
	r.git("checkout", "-q", "main")
	r.put("other.txt", "main\n")
	apart := r.commit("apart")
	r.put("a b.txt", "main\n")
	r.put("dir/ç.txt", "main\n")
	clash := r.commit("clash")
	r.git("gc", "-q") // the trial reads packed objects too

	getenv := func(k string) string { return map[string]string{"PATH": os.Getenv("PATH"), "HOME": r.home}[k] }
	open := func() *Inspector {
		in, err := Open(context.Background(), r.dir, exec.LookPath, getenv)
		if err != nil {
			t.Fatal(err)
		}
		return in
	}
	before := objects(t, r)
	for onto, want := range map[string][]string{base: nil, apart: nil, clash: {"a b.txt", "dir/ç.txt"}} {
		if got, err := open().TrialMerge(context.Background(), onto, task); err != nil || !slices.Equal(got, want) {
			t.Errorf("onto %s: %q %v, want %q", onto, got, err, want)
		}
	}
	if after := objects(t, r); !slices.Equal(before, after) {
		t.Errorf("the trial changed the repository:\n%q\n%q", before, after)
	}
	if _, err := open().TrialMerge(context.Background(), "main", task); err == nil {
		t.Error("took a branch name")
	}

	// A merge driver is a program of the repository's choice.
	mark := filepath.Join(t.TempDir(), "ran")
	r.git("config", "merge.evil.driver", "touch "+mark)
	r.put(".gitattributes", "* merge=evil\n")
	r.git("add", ".")
	r.git("commit", "-q", "-m", "attributes")
	if _, err := open().TrialMerge(context.Background(), r.git("rev-parse", "HEAD"), task); err == nil {
		t.Error("tried a merge with a driver set")
	}
	if _, err := os.Stat(mark); err == nil {
		t.Error("the driver ran")
	}
}

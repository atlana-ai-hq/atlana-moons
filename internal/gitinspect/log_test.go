//go:build unix

package gitinspect

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLog(t *testing.T) {
	ctx := context.Background()
	r := newRepo(t)
	first := r.commit("first")
	second := r.commit("odd \x1b[2J subject\nover two lines\n\nand a body")
	third := r.commit("third")

	// Settings that make `git log` run a program or print something else.
	ran := filepath.Join(t.TempDir(), "ran")
	prog := filepath.Join(t.TempDir(), "gpg")
	if err := os.WriteFile(prog, []byte("#!/bin/sh\ntouch "+ran+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, kv := range [][2]string{{"log.showSignature", "true"}, {"gpg.program", prog}, {"core.pager", prog}, {"format.pretty", "oneline"}} {
		r.git("config", kv[0], kv[1])
	}

	in := r.open()
	list, more, err := in.Log(ctx, third, "", 50)
	if err != nil || more || len(list) != 3 {
		t.Fatalf("%+v %v %v", list, more, err)
	}
	if c := list[1]; c.Commit != second || c.Author != "t" || c.Subject != "odd \x1b[2J subject over two lines" || time.Since(c.At) > time.Hour {
		t.Errorf("%+v", c)
	}
	if list[0].Commit != third || list[2].Commit != first {
		t.Errorf("the newest comes first: %+v", list)
	}
	if list, more, err = in.Log(ctx, third, "", 2); err != nil || !more || len(list) != 2 {
		t.Errorf("limit: %+v %v %v", list, more, err)
	}
	if list, more, err = in.Log(ctx, third, first, 2); err != nil || more || len(list) != 2 || list[1].Commit != second {
		t.Errorf("without the first: %+v %v %v", list, more, err)
	}
	if list, more, err = in.Log(ctx, third, third, 2); err != nil || more || len(list) != 0 {
		t.Errorf("none: %+v %v %v", list, more, err)
	}
	for _, bad := range []string{"", "HEAD", "main", "--all", third + "^", "..", third[:7]} {
		_, _, err = in.Log(ctx, bad, "", 5)
		wantCode(t, err, CodeUnknownRef)
		if bad != "" {
			_, _, err = in.Log(ctx, third, bad, 5)
			wantCode(t, err, CodeUnknownRef)
		}
	}
	if _, err := os.Stat(ran); err == nil {
		t.Error("a program the repository set ran")
	}
}

func TestTaskBranches(t *testing.T) {
	r := newRepo(t)
	head := r.commit("first")
	if all, err := r.open().TaskBranches(context.Background()); err != nil || len(all) != 0 {
		t.Fatalf("%v %v", all, err)
	}
	r.git("branch", "moons/task-t_1")
	r.git("branch", "other")
	r.git("tag", "moons/task-t_2")
	all, err := r.open().TaskBranches(context.Background())
	if err != nil || len(all) != 1 || all["moons/task-t_1"] != head {
		t.Errorf("%v %v", all, err)
	}
}

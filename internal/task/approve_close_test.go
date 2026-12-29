package task

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/worktree"
)

// A task that committed nothing has nothing to merge, so the state of the
// user's checkout can't stand in the way of closing it.
func TestApproveClosesAnUnchangedTaskOverAnyCheckout(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, root string){
		"dirty":    func(t *testing.T, root string) { write(t, root, "a.txt", "mine\n") },
		"staged":   func(t *testing.T, root string) { write(t, root, "a.txt", "mine\n"); gitT(t, root, "add", "a.txt") },
		"detached": func(t *testing.T, root string) { gitT(t, root, "checkout", "-q", "--detach") },
		// An older commit is checked out: the task's base isn't in it, but
		// that isn't work of the task.
		"older": func(t *testing.T, root string) {
			gitT(t, root, "checkout", "-q", "-b", "old", "HEAD~1")
			write(t, root, "mine.txt", "mine\n")
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, func(provider.Request) string { return "Nothing to do" })
			gitT(t, f.root, "commit", "-q", "--allow-empty", "-m", "second")
			r := f.reported(t, "look around")
			prepare(t, f.root)
			head, st := gitT(t, f.root, "rev-parse", "HEAD"), gitT(t, f.root, "status", "--porcelain", "--branch")
			m, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "")
			if err != nil || m.Commit != "" {
				t.Fatalf("%+v %v", m, err)
			}
			if gitT(t, f.root, "rev-parse", "HEAD") != head || gitT(t, f.root, "status", "--porcelain", "--branch") != st {
				t.Error("the checkout changed")
			}
			if tk := r.Task(); tk.Status != Approved || tk.Merge != "" || branchExists(t, f.root, r.Name()) {
				t.Errorf("not closed: %+v", tk)
			}
		})
	}
}

// Approving removes the task's folder, so work there that no commit of its
// branch has must stop it: with nothing to merge, and with a merge.
func TestApproveKeepsUnsavedWork(t *testing.T) {
	for _, changes := range []bool{false, true} {
		for name, unsaved := range map[string]func(t *testing.T, dir string){
			"edited":    func(t *testing.T, dir string) { write(t, dir, "a.txt", "unsaved\n") },
			"untracked": func(t *testing.T, dir string) { write(t, dir, "new.txt", "unsaved\n") },
			"detached": func(t *testing.T, dir string) {
				gitT(t, dir, "checkout", "-q", "--detach")
				write(t, dir, "b.txt", "elsewhere\n")
				gitT(t, dir, "add", "b.txt")
				gitT(t, dir, "-c", "user.name=x", "-c", "user.email=x@example.com", "commit", "-q", "-m", "elsewhere")
			},
		} {
			t.Run(name, func(t *testing.T) {
				f := setup(t, func(req provider.Request) string {
					if changes {
						write(t, req.Dir, "done.txt", "x\n")
					}
					return "done"
				})
				r := f.reported(t, "go")
				unsaved(t, r.Tree().Path)
				head, there := gitT(t, f.root, "rev-parse", "HEAD"), gitT(t, r.Tree().Path, "rev-parse", "HEAD")
				_, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, "")
				if codeOf(err) != worktree.CodeUnsavedWork || !strings.Contains(err.Error(), "/reject") {
					t.Fatalf("changes %v: %v", changes, err)
				}
				if gitT(t, f.root, "rev-parse", "HEAD") != head || !r.TaskPending() || !branchExists(t, f.root, r.Name()) {
					t.Error("merged, or the approval is gone")
				}
				if gitT(t, r.Tree().Path, "rev-parse", "HEAD") != there {
					t.Error("the task's folder changed")
				}
			})
		}
	}
}

// What git ignores was never kept, and a folder that is gone has nothing to
// lose: neither stops an approval.
func TestApproveIgnoresWhatIsNotWork(t *testing.T) {
	for name, prepare := range map[string]func(t *testing.T, dir string){
		"ignored": func(t *testing.T, dir string) { write(t, dir, "out.log", "x\n") },
		"gone": func(t *testing.T, dir string) {
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := setup(t, func(req provider.Request) string {
				write(t, req.Dir, ".gitignore", "*.log\n")
				return "done"
			})
			r := f.reported(t, "go")
			prepare(t, r.Tree().Path)
			if m, err := f.sup.Approve(context.Background(), r.Name(), r.TaskFacts().Commit, ""); err != nil || m.Commit == "" {
				t.Fatalf("%+v %v", m, err)
			}
			if _, err := os.Stat(filepath.Join(f.root, ".gitignore")); err != nil {
				t.Error(err)
			}
		})
	}
}

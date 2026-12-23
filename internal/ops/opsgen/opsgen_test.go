package opsgen

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/ops"
)

const root = "../../.."

func generate(t *testing.T) map[string][]byte {
	t.Helper()
	defs, err := Definitions()
	if err != nil {
		t.Fatal(err)
	}
	files, err := Files(defs)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// Two generations give the same bytes, and what is committed is what the
// definitions give: a changed definition without `go generate` fails here.
func TestGeneratedFilesAreCurrent(t *testing.T) {
	a, b := generate(t), generate(t)
	if len(a) != 2 {
		t.Fatalf("%d files", len(a))
	}
	for p, want := range a {
		if !bytes.Equal(want, b[p]) {
			t.Errorf("%s differs between two generations", p)
		}
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s is out of date: run go generate ./internal/ops", p)
		}
	}
}

// The order of the definitions doesn't change the output.
func TestOrderDoesntMatter(t *testing.T) {
	defs, err := Definitions()
	if err != nil {
		t.Fatal(err)
	}
	rev := make([]ops.Definition, len(defs))
	for i, d := range defs {
		rev[len(defs)-1-i] = d
	}
	a, _ := Files(defs)
	b, err := Files(rev)
	if err != nil {
		t.Fatal(err)
	}
	for p := range a {
		if !bytes.Equal(a[p], b[p]) {
			t.Errorf("%s depends on the order", p)
		}
	}
}

// Two IDs that would make the same Go name are refused.
func TestNameClash(t *testing.T) {
	d := func(id string) ops.Definition {
		return ops.Definition{ID: id, Version: 1, Needs: []ops.Capability{ops.Read}, Limits: ops.Limits{TimeoutMS: 1, MaxOutputBytes: 1}}
	}
	if _, err := Files([]ops.Definition{d("git.sum_mary"), d("git_sum.mary")}); err == nil {
		t.Error("a clash was accepted")
	}
}

// A generated helper only marshals its input and calls Dispatcher.Run with
// the caller's Allow: it holds no policy and can't go around the
// dispatcher.
func TestHelpersOnlyCallTheDispatcher(t *testing.T) {
	src := generate(t)[BindingsPath]
	f, err := parser.ParseFile(token.NewFileSet(), BindingsPath, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok {
			continue
		}
		n++
		ast.Inspect(fn.Body, func(node ast.Node) bool {
			call, ok := node.(*ast.CallExpr)
			if !ok {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok {
				t.Errorf("%s calls %T", fn.Name.Name, call.Fun)
				return true
			}
			x, _ := sel.X.(*ast.Ident)
			switch {
			case x != nil && x.Name == "json" && sel.Sel.Name == "Marshal":
			case x != nil && x.Name == "d" && sel.Sel.Name == "Run":
				lit := call.Args[1].(*ast.CompositeLit)
				for _, e := range lit.Elts {
					kv := e.(*ast.KeyValueExpr)
					if kv.Key.(*ast.Ident).Name == "Allow" && kv.Value.(*ast.Ident).Name != "allow" {
						t.Errorf("%s sets its own Allow", fn.Name.Name)
					}
				}
			default:
				t.Errorf("%s calls %s.%s", fn.Name.Name, x, sel.Sel.Name)
			}
			return true
		})
	}
	if n == 0 {
		t.Fatal("no helpers")
	}
}

// Generating needs no provider: nothing here can reach a model.
func TestNoModel(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "./...").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.Contains(p, "/internal/provider/") || strings.HasSuffix(p, "/internal/moon") || strings.HasSuffix(p, "/internal/cli") {
			t.Errorf("the generator depends on %s", p)
		}
	}
}

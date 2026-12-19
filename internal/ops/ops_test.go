package ops

import (
	"context"
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"
)

type echoIn struct {
	Text string `json:"text"`
	N    int    `json:"n,omitempty"`
	Up   bool   `json:"up,omitempty"`
}

// one registers a single operation whose job is run.
func one(t *testing.T, def Definition, needs []Capability, run func(context.Context, echoIn) Outcome) *Dispatcher {
	t.Helper()
	if def.ID == "" {
		def.ID = "test.echo"
	}
	def.Version = 1
	if def.Needs == nil {
		def.Needs = []Capability{Read}
	}
	if def.Limits == (Limits{}) {
		def.Limits = Limits{TimeoutMS: 5000, MaxOutputBytes: 1000}
	}
	op, err := New(def, func(_ context.Context, in echoIn) (Job, *Outcome) {
		return Job{Needs: needs, Run: func(ctx context.Context) Outcome { return run(ctx, in) }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{ProjectID: "p"}
	if err := d.Register(op); err != nil {
		t.Fatal(err)
	}
	return d
}

func want(t *testing.T, r Result, st Status, code string) {
	t.Helper()
	got := ""
	if r.Error != nil {
		got = r.Error.Code
	}
	if r.Status != st || got != code {
		t.Fatalf("status %s code %q (%+v), want %s %q", r.Status, got, r.Error, st, code)
	}
}

func TestRunSucceeds(t *testing.T) {
	d := one(t, Definition{}, nil, func(_ context.Context, in echoIn) Outcome {
		return Outcome{Status: Success, Output: in}
	})
	r := d.Run(context.Background(), Request{Operation: "test.echo", Input: json.RawMessage(`{"text":"hi","n":2,"up":true}`), Allow: []Capability{Read}})
	want(t, r, Success, "")
	if string(r.Output.(json.RawMessage)) != `{"text":"hi","n":2,"up":true}` {
		t.Errorf("output %s", r.Output)
	}
	if r.SchemaVersion != 1 || r.Version != 1 || r.RunID == "" || r.ProjectID != "p" || !strings.HasPrefix(r.Definition, "sha256:") || !strings.HasPrefix(r.InputDigest, "sha256:") {
		t.Errorf("incomplete envelope: %+v", r)
	}
}

func TestInputIsStrict(t *testing.T) {
	ran := false
	d := one(t, Definition{}, nil, func(context.Context, echoIn) Outcome { ran = true; return Outcome{Status: Success} })
	for name, in := range map[string]string{
		"unknown field":   `{"text":"a","cwd":"/"}`,
		"wrong case":      `{"Text":"a"}`,
		"missing":         `{}`,
		"empty":           ``,
		"duplicate":       `{"text":"a","text":"b"}`,
		"null":            `{"text":null}`,
		"wrong type":      `{"text":1}`,
		"fraction":        `{"text":"a","n":1.5}`,
		"not an object":   `["a"]`,
		"null input":      `null`,
		"trailing":        `{"text":"a"}{"text":"b"}`,
		"trailing garble": `{"text":"a"} x`,
		"broken":          `{"text":`,
		"unclosed":        `{"text":"a"`,
		"too large":       `{"text":"` + strings.Repeat("a", maxInputBytes) + `"}`,
	} {
		t.Run(name, func(t *testing.T) {
			r := d.Run(context.Background(), Request{Operation: "test.echo", Input: json.RawMessage(in), Allow: []Capability{Read}})
			want(t, r, Blocked, CodeInvalidInput)
		})
	}
	if ran {
		t.Error("a refused input ran")
	}
}

func TestRefusedNeverRuns(t *testing.T) {
	ran := false
	d := one(t, Definition{}, []Capability{Write}, func(context.Context, echoIn) Outcome { ran = true; return Outcome{Status: Success} })
	in := json.RawMessage(`{"text":"a"}`)
	for _, tc := range []struct {
		name string
		req  Request
		st   Status
		code string
	}{
		{"unknown operation", Request{Operation: "sh -c ls", Input: in, Allow: capabilities}, Unsupported, CodeUnknownOperation},
		{"other version", Request{Operation: "test.echo", Version: 2, Input: in, Allow: capabilities}, Unsupported, CodeUnknownOperation},
		{"nothing allowed", Request{Operation: "test.echo", Input: in}, Denied, CodeCapabilityDenied},
		{"the input needs more", Request{Operation: "test.echo", Input: in, Allow: []Capability{Read}}, Denied, CodeCapabilityDenied},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := d.Run(context.Background(), tc.req)
			want(t, r, tc.st, tc.code)
			if r.Status.Ran() || r.Output != nil {
				t.Errorf("%+v", r)
			}
		})
	}
	if ran {
		t.Error("a refused operation ran")
	}
}

func TestTimeoutAndCancel(t *testing.T) {
	block := func(ctx context.Context, _ echoIn) Outcome { <-ctx.Done(); return stopped(ctx) }
	req := Request{Operation: "test.echo", Input: json.RawMessage(`{"text":"a"}`), Allow: []Capability{Read}}

	d := one(t, Definition{Limits: Limits{TimeoutMS: 20, MaxOutputBytes: 10}}, nil, block)
	want(t, d.Run(context.Background(), req), TimedOut, CodeTimedOut)

	d = one(t, Definition{}, nil, block)
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(20*time.Millisecond, cancel)
	want(t, d.Run(ctx, req), Cancelled, CodeCancelled)

	ran := false
	d = one(t, Definition{}, nil, func(context.Context, echoIn) Outcome { ran = true; return Outcome{Status: Success} })
	want(t, d.Run(ctx, req), Cancelled, CodeCancelled)
	if ran {
		t.Error("ran after the cancel")
	}
}

// An operation that ignores its context still doesn't hold the caller.
func TestStuckOperation(t *testing.T) {
	release := make(chan struct{})
	defer close(release)
	d := one(t, Definition{Limits: Limits{TimeoutMS: 10, MaxOutputBytes: 10}}, nil, func(context.Context, echoIn) Outcome {
		<-release
		return Outcome{Status: Success}
	})
	start := time.Now()
	want(t, d.Run(context.Background(), Request{Operation: "test.echo", Input: json.RawMessage(`{"text":"a"}`), Allow: []Capability{Read}}), TimedOut, CodeTimedOut)
	if time.Since(start) > grace+2*time.Second {
		t.Errorf("took %s", time.Since(start))
	}
}

func TestOutcomeContract(t *testing.T) {
	req := Request{Operation: "test.echo", Input: json.RawMessage(`{"text":"a"}`), Allow: []Capability{Read}}
	run := func(o Outcome) Result {
		return one(t, Definition{}, nil, func(context.Context, echoIn) Outcome { return o }).Run(context.Background(), req)
	}
	want(t, run(Outcome{}), Unknown, CodeInvalidResult)
	want(t, run(Outcome{Status: "done"}), Unknown, CodeInvalidResult)
	want(t, run(Outcome{Status: Success, Output: func() {}}), Unknown, CodeInvalidResult)
	want(t, run(Outcome{Status: Failed}), Failed, "failed")
	r := run(Outcome{Status: Failed, Err: &Error{Code: "x"}, Output: strings.Repeat("a", 2000)})
	want(t, r, Failed, "x")
	if !r.Truncated || r.Output != nil {
		t.Errorf("an output over the limit must go and be flagged: %+v", r)
	}
}

func TestRegister(t *testing.T) {
	good := one(t, Definition{}, nil, nil).ops["test.echo"]
	d := &Dispatcher{}
	if err := d.Register(good, good); err == nil {
		t.Error("registered twice")
	}
	for _, change := range []func(*Operation){
		func(o *Operation) { o.ID = "sh" },
		func(o *Operation) { o.ID = "../x.y" },
		func(o *Operation) { o.Version = 0 },
		func(o *Operation) { o.Limits.TimeoutMS = 0 },
		func(o *Operation) { o.Limits.MaxOutputBytes = 0 },
		func(o *Operation) { o.Needs = nil },
		func(o *Operation) { o.Needs = []Capability{"root"} },
		func(o *Operation) { o.prepare = nil },
	} {
		op := good
		change(&op)
		if err := (&Dispatcher{}).Register(op); err == nil {
			t.Errorf("accepted %+v", op.Definition)
		}
	}
	if _, err := New(Definition{ID: "a.b"}, func(context.Context, struct{ A []string }) (Job, *Outcome) { return Job{}, nil }); err == nil {
		t.Error("accepted an input field with no name and a slice type")
	}
}

// The built-in definitions are a contract: a change needs a new version.
func TestBuiltinDefinitions(t *testing.T) {
	list, err := Builtin(Deps{})
	if err != nil {
		t.Fatal(err)
	}
	d := &Dispatcher{}
	if err := d.Register(list...); err != nil {
		t.Fatal(err)
	}
	b, _ := json.MarshalIndent(d.Definitions(), "", "  ")
	const golden = `[
  {
    "id": "project.validate",
    "version": 1,
    "summary": "check the project's and the global moon files",
    "needs": [
      "read"
    ],
    "input": [],
    "limits": {
      "timeout_ms": 30000,
      "max_output_bytes": 262144
    }
  },
  {
    "id": "script.run",
    "version": 1,
    "summary": "run one script a moon declares",
    "needs": [
      "read"
    ],
    "input": [
      {
        "name": "moon",
        "type": "string",
        "required": true
      },
      {
        "name": "script",
        "type": "string",
        "required": true
      }
    ],
    "limits": {
      "timeout_ms": 300000,
      "max_output_bytes": 524288
    },
    "asks": true
  }
]`
	if string(b) != golden {
		t.Errorf("the built-in definitions changed; give them a new version:\n%s", b)
	}
}

// No driver can be reached from this package. internal/provider itself is
// only the contract moonspec validates names with.
func TestNoProviderDriver(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", ".").Output()
	if err != nil {
		t.Skip("no go tool:", err)
	}
	for _, p := range strings.Fields(string(out)) {
		if strings.Contains(p, "/internal/provider/") || slices.Contains([]string{"net/http", "github.com/atlana-ai-hq/atlana-moons/internal/moon"}, p) {
			t.Errorf("internal/ops depends on %s", p)
		}
	}
}

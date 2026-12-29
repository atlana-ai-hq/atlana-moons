package mission

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

func fixture() Input {
	return Input{
		Now:    now,
		Pauses: PauseReading{At: now.Add(-2 * time.Second)},
		Agents: []AgentInput{
			{ID: "tech-lead", Kind: KindOrchestrator, Provider: "claude", Role: "orchestrator", Turn: "idle"},
			{ID: "go-engineer", Kind: KindTemplate, Provider: "claude", Role: "worker", Turn: "idle"},
			{ID: "t_a", Kind: KindTask, Template: "go-engineer", Provider: "claude", Turn: "idle", Task: "reported"},
			{ID: "t_b", Kind: KindTask, Template: "go-engineer", Provider: "claude", Turn: "running", Task: "working"},
			{ID: "t_c", Kind: KindTask, Template: "go-engineer", Provider: "claude", Turn: "idle", Task: "approved"},
			{ID: "sentry", Kind: KindWatcher, Provider: "codex", Role: "watcher", Turn: "idle", Paused: true},
		},
		Decisions: []Decision{
			{ID: "p_1", Kind: DecidePlan, Actor: "tech-lead", Chat: "tech-lead", Seq: 1},
			{ID: "t_a", Kind: DecideMerge, Actor: "go-engineer", About: "t_a", Chat: "t_a", Seq: 2},
			{ID: "q3", Kind: DecidePermission, Actor: "t_b", About: "Bash", Chat: "t_b", Seq: 3},
		},
	}
}

func ids(l []Agent) string {
	var out []string
	for _, a := range l {
		out = append(out, a.ID+"="+string(a.Status))
	}
	return strings.Join(out, ",")
}

func TestProject(t *testing.T) {
	st := Project(fixture())
	for _, tc := range []struct{ name, got, want string }{
		{"orchestrators", ids(st.Orchestrators), "tech-lead=idle"},
		{"active", ids(st.Active), "t_a=report ready,t_b=working"},
		{"finished", ids(st.Finished), "t_c=approved"},
		{"templates", ids(st.Templates), "go-engineer=idle"},
		{"watchers", ids(st.Watchers), "sentry=paused"},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: %s, want %s", tc.name, tc.got, tc.want)
		}
	}
	// Tasks aren't counted as moons of a provider.
	if want := []Provider{{"claude", 2}, {"codex", 1}}; !slices.Equal(st.Providers, want) {
		t.Errorf("providers %v", st.Providers)
	}
	// What stops a turn comes first, then the oldest.
	var order []string
	for _, d := range st.Decisions {
		order = append(order, d.ID)
	}
	if strings.Join(order, ",") != "q3,p_1,t_a" {
		t.Errorf("decisions %v", order)
	}
	if a, ok := st.Agent("t_b"); !ok || a.Waiting != 1 || a.Template != "go-engineer" {
		t.Errorf("t_b: %+v %v", a, ok)
	}
	if _, ok := st.Agent("nobody"); ok {
		t.Error("found nobody")
	}
}

func TestProjectIsPure(t *testing.T) {
	in := fixture()
	a, b := Project(in), Project(in)
	if !reflect.DeepEqual(a, b) {
		t.Error("the same input gave two states")
	}
	if !reflect.DeepEqual(in, fixture()) {
		t.Error("the input changed")
	}
}

// What the app doesn't know is said to be unknown or stale, never fine.
func TestUnknownAndStale(t *testing.T) {
	if st := Project(Input{}); st.Goals.Known != Unknown || st.Runs.Known != Unknown || st.Budget.Known != Unknown || len(st.Decisions) != 0 {
		t.Errorf("empty: %+v", st)
	}
	in := fixture()
	in.Pauses.At = now.Add(-time.Minute)
	if a, _ := Project(in).Agent("sentry"); a.Paused != (Fact[bool]{true, Stale}) || a.Status != StatusPaused {
		t.Errorf("stale: %+v", a)
	}
	in.Pauses.At = time.Time{} // attached: nobody reads the pauses
	if a, _ := Project(in).Agent("sentry"); a.Paused != (Fact[bool]{}) || a.Status != StatusIdle {
		t.Errorf("unknown: %+v", a)
	}
	for _, a := range []AgentInput{{Kind: KindTask, Turn: "idle", Task: "new-status"}, {Kind: KindTemplate, Turn: "new-state"}, {}} {
		if got := status(a, Fact[bool]{}, false); got != StatusUnknown {
			t.Errorf("%+v: %s", a, got)
		}
	}
}

func TestStatus(t *testing.T) {
	for _, tc := range []struct {
		turn, task string
		merge      bool
		want       Status
	}{
		{"running", "reported", true, StatusWorking},
		{"waiting_approval", "working", false, StatusNeedsAnswer},
		{"idle", "reported", false, StatusReported},
		{"idle", "failed", false, StatusFailed},
		{"idle", "paused", false, StatusPaused},
		{"idle", "cancelled", false, StatusCancelled},
	} {
		if got := status(AgentInput{Kind: KindTask, Turn: tc.turn, Task: tc.task}, Fact[bool]{}, tc.merge); got != tc.want {
			t.Errorf("%s/%s: %s, want %s", tc.turn, tc.task, got, tc.want)
		}
	}
	for turn, want := range map[string]Status{"budget_exceeded": StatusOverBudget, "error": StatusFailed} {
		if got := status(AgentInput{Kind: KindTemplate, Turn: turn}, Fresh(false), false); got != want {
			t.Errorf("%s: %s, want %s", turn, got, want)
		}
	}
}

// The projection can't reach the runtime, a file, Git or the screen.
func TestImportsNothingButBasics(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		p, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, im := range p.Imports {
			if path, _ := strconv.Unquote(im.Path.Value); !slices.Contains([]string{"cmp", "slices", "time"}, path) {
				t.Errorf("%s imports %s", f, path)
			}
		}
	}
}

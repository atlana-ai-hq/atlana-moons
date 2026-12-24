package mission

import (
	"strings"
	"testing"
	"time"
)

func overview() Overview {
	return Overview{
		At: now.Add(-time.Second),
		Goals: Section[Goal]{Read: true, More: 2, Items: []Goal{
			{ID: "g_1", Status: "running", Steps: []Step{{N: 1, Status: "done", Task: "t_c"}, {N: 2, Status: "skipped"}, {N: 3, Status: "delegated", Task: "t_b"}, {N: 4, Status: "delegated", Goal: "g_2"}, {N: 5, Status: "planned", Failures: 1}}},
			{ID: "g_2", Status: "done", Parent: "g_1", ParentStep: 4, Steps: []Step{{N: 1, Status: "done"}}},
			{ID: "g_3", Status: "stopped", StopReason: "budget"},
		}},
		Runs: Section[Run]{Read: true, Items: []Run{{ID: "w_1", Workflow: "ship", Chat: "tech-lead", Status: "waiting", Steps: []RunStep{
			{ID: "test", Status: "done"}, {ID: "ok", Status: "waiting", Approval: "a_9", Question: "Ship it?"}, {ID: "work", Status: "waiting", Task: "t_b"},
		}}}},
		Budget: Section[Budget]{Read: true, Items: []Budget{{Tokens: 5}}},
		Pauses: Section[Pause]{Read: true, Items: []Pause{{Moon: "go-engineer", By: "you"}}},
		Alerts: Section[Alert]{Read: true, Items: []Alert{{ID: "al_1"}}},
	}
}

func TestProjectOverview(t *testing.T) {
	in := fixture()
	in.Overview, in.GateSeq = overview(), map[string]int{"a_9": 2}
	in.Decisions[1].Seq = 4
	in.Agents[2].Facts = TaskFacts{ParentKind: "goal", Parent: "g_old"} // its goal names another task now
	st := Project(in)

	g := st.Goals.Items[0]
	if st.Goals.Known != Current || st.Goals.More != 2 || g.Approved != 1 || g.Skipped != 1 || len(g.Steps) != 5 || !g.Open() || st.Goals.Items[1].Open() || st.Goals.Items[2].Open() {
		t.Errorf("goals %+v", st.Goals)
	}
	var order []string
	for _, d := range st.Decisions {
		order = append(order, d.ID)
	}
	if strings.Join(order, ",") != "q3,p_1,a_9,t_a" { // in the order they came; a task step is no gate
		t.Errorf("decisions %v", order)
	}
	if d := st.Decisions[2]; d != (Decision{ID: "a_9", Kind: DecideGate, Actor: "ship", About: "ok", Chat: "tech-lead", Seq: 2, Run: "w_1", Question: "Ship it?", Known: Current}) {
		t.Errorf("gate %+v", d)
	}
	for id, want := range map[string]Agent{"t_a": {Goal: "g_old"}, "t_b": {Goal: "g_1", Step: 3}, "t_c": {Goal: "g_1", Step: 1}, "tech-lead": {}} {
		if a, _ := st.Agent(id); a.Goal != want.Goal || a.Step != want.Step {
			t.Errorf("%s works for %q step %d", id, a.Goal, a.Step)
		}
	}
	if a, _ := st.Agent("tech-lead"); a.Waiting != 2 {
		t.Errorf("the lead's chat answers %d", a.Waiting)
	}
	if st.Budget != Fresh(Budget{Tokens: 5}) || st.Alerts.Known != Current || len(st.Alerts.Items) != 1 {
		t.Errorf("budget %+v alerts %+v", st.Budget, st.Alerts)
	}
}

// The app's own reading of the pauses wins; an attached one uses the overview.
func TestPausesOfTheOverview(t *testing.T) {
	in := fixture()
	in.Overview = overview()
	paused := func(id string) Fact[bool] { a, _ := Project(in).Agent(id); return a.Paused }
	if paused("sentry") != Fresh(true) || paused("go-engineer") != Fresh(false) {
		t.Error("local")
	}
	in.Pauses.At = time.Time{}
	if paused("sentry") != Fresh(false) || paused("go-engineer") != Fresh(true) {
		t.Error("attached")
	}
	in.Overview.Pauses.Read = false // another moon's pause can't be read
	if paused("sentry") != (Fact[bool]{}) || paused("go-engineer") != Fresh(true) {
		t.Error("partly read")
	}
}

// Old readings stay, marked; a part that can't be read is unknown alone.
func TestOverviewUnknownAndStale(t *testing.T) {
	in := Input{Now: now, Overview: overview()}
	in.Overview.Goals.Read, in.Overview.Goals.Err = false, "can't read g_9"
	st := Project(in)
	if st.Goals.Known != Unknown || st.Goals.Err == "" || len(st.Goals.Items) != 3 || st.Runs.Known != Current {
		t.Errorf("%+v", st.Goals)
	}
	in.Now = now.Add(time.Minute)
	st = Project(in)
	if st.Goals.Known != Unknown || st.Runs.Known != Stale || st.Budget.Known != Stale || len(st.Decisions) != 1 || st.Decisions[0].Known != Stale {
		t.Errorf("stale %+v", st)
	}
}

func TestActivity(t *testing.T) {
	at := func(k EventKind, ago time.Duration) LastEvent {
		return LastEvent{Kind: k, Tool: "Bash", At: now.Add(-ago), Seen: now.Add(-ago)}
	}
	slow := at(EventToolCall, 3*time.Minute)
	slow.Seen = now.Add(-time.Second) // a warning came since
	for _, tc := range []struct {
		name, turn string
		last       LastEvent
		want       Activity
	}{
		{"no turn", "idle", at(EventReply, time.Hour), Activity{}},
		{"question", "waiting_approval", at(EventQuestion, time.Hour), Activity{Kind: ActivityQuestion}},
		{"answered", "running", at(EventQuestion, time.Second), Activity{Kind: ActivityNoOutput}},
		{"started", "running", at(EventStarted, time.Second), Activity{Kind: ActivityNoOutput}},
		{"tool ended", "running", at(EventToolResult, time.Second), Activity{Kind: ActivityNoOutput}},
		{"replying", "running", at(EventReply, 59*time.Second), Activity{Kind: ActivityReplying}},
		{"quiet", "running", at(EventReply, time.Minute), Activity{Kind: ActivityReplying, Quiet: time.Minute}},
		{"tool", "running", slow, Activity{Kind: ActivityTool, Tool: "Bash", For: 3 * time.Minute}},
		{"clock ahead", "running", at(EventToolCall, -time.Minute), Activity{Kind: ActivityTool, Tool: "Bash"}},
		{"none known", "running", LastEvent{}, Activity{Kind: ActivityUnknown}},
		{"only the turn before", "running", at(EventEnded, time.Hour), Activity{Kind: ActivityUnknown}},
	} {
		if got := activity(tc.turn, tc.last, now); got != tc.want {
			t.Errorf("%s: %+v, want %+v", tc.name, got, tc.want)
		}
	}
	// Two workers of one moon each have their own.
	in := fixture()
	in.Agents[2].Turn, in.Agents[2].Last, in.Agents[3].Last = "running", at(EventReply, 0), slow
	st := Project(in)
	a, _ := st.Agent("t_a")
	b, _ := st.Agent("t_b")
	if a.Activity.Kind != ActivityReplying || b.Activity.Kind != ActivityTool {
		t.Errorf("%+v %+v", a.Activity, b.Activity)
	}
}

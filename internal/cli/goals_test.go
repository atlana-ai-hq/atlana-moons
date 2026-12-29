//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
)

// planning is a claude-like driver: when its request has the orchestrator's
// server, it calls list_templates and propose_plan on its socket, as the
// real CLI would through `moons orchestrator-mcp`, and replies with what
// they returned.
type planning struct {
	mu   sync.Mutex
	reqs map[string]provider.Request // the last request of each moon, by its first system line
}

func (*planning) ID() string       { return "planning" }
func (*planning) Provider() string { return "claude" }
func (*planning) PassesMCP() bool  { return true }
func (*planning) LimitsTools() bool {
	return true
}
func (*planning) Check(context.Context) (provider.Status, error) {
	return provider.Status{Provider: "claude", State: provider.StateConnected}, nil
}

func (p *planning) Stream(_ context.Context, req provider.Request) (<-chan provider.Event, error) {
	p.mu.Lock()
	p.reqs[strings.SplitN(req.System, ",", 2)[0]] = req
	p.mu.Unlock()
	reply := "ok"
	for _, s := range req.MCP {
		if s.Name != orchmcp.Server {
			continue
		}
		socket := s.Args[slices.Index(s.Args, "--socket")+1]
		list := orchmcp.Forward(socket, orchmcp.Request{Tool: orchmcp.ToolListTemplates, Input: json.RawMessage(`{}`)})
		in, _ := json.Marshal(map[string]any{"steps": []goal.Step{
			{Title: "Write the page", Template: "moon-dev", Prompt: "build login.html"},
			{Title: "Test it", Template: "moon-dev", Prompt: "add a test"},
		}})
		plan := orchmcp.Forward(socket, orchmcp.Request{Tool: orchmcp.ToolProposePlan, Input: in})
		reply = list.Text + "\n" + plan.Text
	}
	ch := make(chan provider.Event, 2)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: reply}
	ch <- provider.Event{Kind: provider.EventDone}
	close(ch)
	return ch, nil
}

func (p *planning) request(name string) provider.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.reqs["You are "+name]
}

// US-42 through the app: the orchestrator gets its tools, proposes a plan,
// and only the approved plan is stored as a goal.
func TestGoalThroughTheApp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "", nil }, Getenv: os.Getenv}
	put(t, env.Cwd+"/.moons", map[string]string{
		"moons/lead/moon.yaml": moonFile("moon-lead", "sonnet") + "role: orchestrator\n",
		"moons/dev/moon.yaml":  moonFile("moon-dev", "sonnet") + "access: write\n",
	})
	drv := &planning{reqs: map[string]provider.Request{}}
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{drv}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok || s.GoalState() == nil {
		t.Fatalf("session: %s", out.String())
	}
	defer s.Close()
	g := s.GoalState()
	if name, _, err := g.Orchestrator("", ""); err != nil || name != "moon-lead" {
		t.Fatalf("orchestrator %q %v", name, err)
	}
	var lead, dev tui.Moon
	for _, m := range s.Moons() {
		switch m.Name() {
		case "moon-lead":
			lead = m
		case "moon-dev":
			dev = m
		}
	}
	replies := make(chan string, 4)
	go func() {
		for e := range lead.Events() {
			if e.Kind == moon.EventTurnDone {
				replies <- e.Text
			}
		}
	}()
	go func() {
		for range dev.Events() {
		}
	}()
	waitPlan := func() tui.GoalAsk {
		t.Helper()
		select {
		case p := <-g.AskUpdates():
			return p
		case <-time.After(5 * time.Second):
			t.Fatal("no plan")
		}
		return tui.GoalAsk{}
	}
	waitReply := func() string {
		t.Helper()
		select {
		case r := <-replies:
			return r
		case <-time.After(5 * time.Second):
			t.Fatal("no reply")
		}
		return ""
	}

	// Rejected: nothing is stored, and the model reads why.
	if err := lead.Send(context.Background(), "add a login page"); err != nil {
		t.Fatal(err)
	}
	p := waitPlan()
	if p.Moon != "moon-lead" || len(p.Steps) != 2 || p.Steps[1].N != 2 || len(g.Asks()) != 1 {
		t.Fatalf("plan %+v", p)
	}
	if err := g.Answer(context.Background(), p.ID, tui.PlanNo, "one step is enough", nil); err != nil {
		t.Fatal(err)
	}
	reply := waitReply()
	if !strings.Contains(reply, `"answer":"no"`) || !strings.Contains(reply, "one step is enough") {
		t.Errorf("reply %q", reply)
	}
	if !strings.Contains(reply, `{"name":"moon-dev","role":"worker","access":"write","provider":"claude","purpose":"p","kind":"worker"}`) || strings.Contains(reply, `"name":"moon-lead"`) {
		t.Errorf("templates in %q", reply)
	}
	if goals, _ := a.goalsDir().List(); len(goals) != 0 {
		t.Fatalf("stored %+v", goals)
	}
	waitPlan() // its Done

	// Approved: stored as a goal with the user's message.
	if err := lead.Send(context.Background(), "add a login page, in one go"); err != nil {
		t.Fatal(err)
	}
	p = waitPlan()
	if err := g.Answer(context.Background(), p.ID, tui.PlanYes, "", nil); err != nil {
		t.Fatal(err)
	}
	if reply := waitReply(); !strings.Contains(reply, `"answer":"yes"`) || !strings.Contains(reply, p.Goal) {
		t.Errorf("reply %q", reply)
	}
	gl, err := a.goalsDir().Get(p.Goal)
	if err != nil || gl.Request != "add a login page, in one go" || gl.Orchestrator != "moon-lead" || len(gl.Steps) != 2 || gl.Status != goal.Running {
		t.Fatalf("goal %+v %v", gl, err)
	}

	// Only the orchestrator gets the tools; they never ask.
	req := drv.request("moon-lead")
	if !slices.Contains(req.AllowedTools, "mcp__moons_orchestrator__propose_plan") || !strings.Contains(req.System, "You are the orchestrator") {
		t.Errorf("orchestrator request: %v", req.AllowedTools)
	}
	if err := dev.Send(context.Background(), "hi"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	for _, s := range drv.request("moon-dev").MCP {
		if s.Name == orchmcp.Server {
			t.Error("a worker got the orchestrator's tools")
		}
	}
}

func TestNoOrchestrator(t *testing.T) {
	for _, c := range []struct {
		name, files, want string
	}{
		{"none", "", CodeOrchestratorMissing},
		{"chat only", "role: orchestrator\nauth: api_key\n", CodeOrchestratorToolsNeeded},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "", nil }, Getenv: os.Getenv}
			put(t, env.Cwd+"/.moons", map[string]string{"moons/lead/moon.yaml": moonFile("moon-lead", "sonnet") + c.files})
			var out bytes.Buffer
			a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
			s, ok := a.localSession(slog.New(slog.DiscardHandler))
			if !ok {
				t.Fatal(out.String())
			}
			defer s.Close()
			_, _, err := s.GoalState().Orchestrator("", "")
			if err == nil || !strings.HasPrefix(err.Error(), c.want+": ") {
				t.Errorf("%v", err)
			}
		})
	}
}

// US-52: several orchestrators run, each with its own socket; a goal goes
// to --to, the open chat's, the default or the only one, else the user
// picks; a step's task updates reach only its goal's orchestrator.
func TestManyOrchestrators(t *testing.T) {
	for _, c := range []struct {
		name, settings, to, open, want, code string
		choose                               bool
	}{
		{name: "pick", choose: true},
		{name: "to", to: "@moon-front", want: "moon-front"},
		{name: "open chat", open: "moon-back", want: "moon-back"},
		{name: "a worker's chat", open: "moon-dev", choose: true},
		{name: "default", settings: "orchestrator:\n  default: moon-front\n", open: "moon-dev", want: "moon-front"},
		{name: "unknown", to: "moon-dev", code: CodeUnknownOrchestrator},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "", nil }, Getenv: os.Getenv}
			files := map[string]string{
				"moons/back/moon.yaml":  moonFile("moon-back", "sonnet") + "role: orchestrator\n",
				"moons/front/moon.yaml": moonFile("moon-front", "sonnet") + "role: orchestrator\n",
				"moons/dev/moon.yaml":   moonFile("moon-dev", "sonnet") + "access: write\n",
			}
			if c.settings != "" {
				files["moons.yaml"] = c.settings
			}
			put(t, env.Cwd+"/.moons", files)
			var out bytes.Buffer
			a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
			s, ok := a.localSession(slog.New(slog.DiscardHandler))
			if !ok {
				t.Fatal(out.String())
			}
			defer s.Close()
			name, choose, err := s.GoalState().Orchestrator(c.to, c.open)
			switch {
			case c.code != "":
				if err == nil || !strings.HasPrefix(err.Error(), c.code+": ") || !strings.Contains(err.Error(), "moon-back, moon-front") {
					t.Errorf("%q %v", name, err)
				}
			case c.choose:
				if err != nil || name != "" || strings.Join(choose, ",") != "moon-back,moon-front" {
					t.Errorf("%q %v %v", name, choose, err)
				}
			default:
				if err != nil || name != c.want || choose != nil {
					t.Errorf("%q %v %v", name, choose, err)
				}
			}
		})
	}
}

// US-52: each orchestrator has its own socket and planner; a task's
// update changes only its own goal, and task_status on another
// orchestrator's task is unknown_task.
func TestOrchestratorsKeepTheirGoals(t *testing.T) {
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "", nil }, Getenv: os.Getenv}
	put(t, env.Cwd+"/.moons", map[string]string{
		"moons/back/moon.yaml":  moonFile("moon-back", "sonnet") + "role: orchestrator\n",
		"moons/front/moon.yaml": moonFile("moon-front", "sonnet") + "role: orchestrator\n",
		"moons/dev/moon.yaml":   moonFile("moon-dev", "sonnet") + "access: write\n",
	})
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	g := s.GoalState().(*appGoals)
	back, front := g.orch("moon-back"), g.orch("moon-front")
	if back == nil || front == nil || back.ln.Socket() == front.ln.Socket() {
		t.Fatal("not one runtime each")
	}
	if g.tools("moon-dev") != nil || g.tools("moon-back") == nil {
		t.Error("tools go to orchestrators only")
	}
	store := a.goalsDir()
	for _, gl := range []goal.Goal{
		{ID: "g_00000000000b", Orchestrator: "moon-back", Status: goal.Running, Steps: []goal.Step{{N: 1, Title: "api", Template: "moon-dev", Prompt: "p", Status: goal.Delegated, TaskID: "t_b"}}},
		{ID: "g_00000000000f", Orchestrator: "moon-front", Status: goal.Running, Steps: []goal.Step{{N: 1, Title: "ui", Template: "moon-dev", Prompt: "p", Status: goal.Delegated, TaskID: "t_f"}, {N: 2, Title: "more", Template: "moon-dev", Prompt: "p"}}},
	} {
		if err := store.Save(gl); err != nil {
			t.Fatal(err)
		}
	}
	g.onTask(task.Task{ID: "t_f", Moon: "moon-dev", Status: task.Approved, Parent: task.Parent{Kind: "goal", ID: "g_00000000000f"}}, "", false, 10)
	if gl, _ := store.Get("g_00000000000f"); gl.Steps[0].Status != goal.StepDone || gl.Spent["t_f"] != 10 {
		t.Errorf("front goal %+v", gl)
	}
	if gl, _ := store.Get("g_00000000000b"); gl.Steps[0].Status != goal.Delegated {
		t.Errorf("back goal %+v", gl)
	}
	for _, c := range []struct {
		o     *orchGoals
		other string
	}{{back, "moon-front"}, {front, "moon-back"}} {
		tpl, err := c.o.templates()
		var got []string
		for _, x := range tpl {
			got = append(got, x.Name+":"+x.Kind)
		}
		slices.Sort(got)
		if want := c.other + ":orchestrator,moon-dev:worker"; err != nil || strings.Join(got, ",") != want && strings.Join(got, ",") != "moon-dev:worker,"+c.other+":orchestrator" {
			t.Errorf("templates %v %v", got, err)
		}
	}
	if err := g.Resume("g_00000000000b", 0); err == nil || !strings.Contains(err.Error(), "isn't stopped") {
		t.Errorf("resume reaches the goal's orchestrator: %v", err)
	}
}

// US-52 through the app: moon-back delegates a step to moon-front, the
// user approves it; moon-front gets the sub-goal and plans it; when its
// step's task is approved, moon-back's step is done.
func TestSubGoalThroughTheApp(t *testing.T) {
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "", nil }, Getenv: os.Getenv}
	put(t, env.Cwd+"/.moons", map[string]string{
		"moons/back/moon.yaml":  moonFile("moon-back", "sonnet") + "role: orchestrator\n",
		"moons/front/moon.yaml": moonFile("moon-front", "sonnet") + "role: orchestrator\n",
		"moons/dev/moon.yaml":   moonFile("moon-dev", "sonnet") + "access: write\n",
	})
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	g := s.GoalState().(*appGoals)
	back, front := g.orch("moon-back"), g.orch("moon-front")
	store := a.goalsDir()
	root := goal.Goal{ID: "g_00000000000a", Orchestrator: "moon-back", Status: goal.Running,
		Steps: []goal.Step{{N: 1, Title: "ui", Template: "moon-front", Prompt: "build the settings UI", Status: goal.Planned}}}
	if err := store.Save(root); err != nil {
		t.Fatal(err)
	}
	call := func(o *orchGoals, tool string, in any) <-chan orchmcp.Result {
		b, _ := json.Marshal(in)
		ch := make(chan orchmcp.Result, 1)
		go func() { ch <- o.planner.Handle(context.Background(), orchmcp.Request{Tool: tool, Input: b}) }()
		return ch
	}
	answer := func() tui.GoalAsk {
		t.Helper()
		for {
			select {
			case p := <-g.AskUpdates():
				if p.Done || p.ID == "" {
					continue
				}
				if err := g.Answer(context.Background(), p.ID, tui.PlanYes, "", nil); err != nil {
					t.Fatal(err)
				}
				return p
			case <-time.After(5 * time.Second):
				t.Fatal("nothing to approve")
			}
		}
	}
	result := func(ch <-chan orchmcp.Result) string {
		t.Helper()
		select {
		case r := <-ch:
			if r.IsError {
				t.Fatalf("tool: %s", r.Text)
			}
			return r.Text
		case <-time.After(5 * time.Second):
			t.Fatal("the tool didn't return")
		}
		return ""
	}

	res := call(back, orchmcp.ToolDelegate, map[string]any{"goal_id": root.ID, "step": 1})
	answer()
	var started struct {
		Goal string `json:"goal_id"`
	}
	_ = json.Unmarshal([]byte(result(res)), &started)
	child, err := store.Get(started.Goal)
	if err != nil || child.Orchestrator != "moon-front" || child.Parent == nil || child.Parent.Goal != root.ID || child.Status != goal.Proposed {
		t.Fatalf("child %+v %v", child, err)
	}

	res = call(front, orchmcp.ToolProposePlan, map[string]any{"goal_id": child.ID, "steps": []goal.Step{{Title: "page", Template: "moon-dev", Prompt: "write it"}}})
	if p := answer(); p.Parent != root.ID || p.Moon != "moon-front" {
		t.Errorf("plan ask %+v", p)
	}
	result(res)
	child, _ = store.Get(child.ID)
	child.Steps[0].Status, child.Steps[0].TaskID = goal.Delegated, "t_000000000009"
	if err := store.Save(child); err != nil {
		t.Fatal(err)
	}
	g.onTask(task.Task{ID: "t_000000000009", Moon: "moon-dev", Status: task.Approved, Parent: task.Parent{Kind: "goal", ID: child.ID, Chat: "moon-front"}}, "", false, 70)
	if c, _ := store.Get(child.ID); c.Status != goal.Done {
		t.Fatalf("child %+v", c)
	}
	r, _ := store.Get(root.ID)
	if r.Status != goal.Done || r.Steps[0].Status != goal.StepDone || r.Used() != 70 {
		t.Fatalf("root %+v", r)
	}
}

func TestOrchestratorMCPCommand(t *testing.T) {
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir()}
	if code, _, e := run(env, "orchestrator-mcp"); code != ExitError || !strings.Contains(e, "needs --socket") {
		t.Errorf("%d %q", code, e)
	}
	ln, err := orchmcp.Listen("", func(_ context.Context, r orchmcp.Request) orchmcp.Result {
		return orchmcp.JSON([]string{r.Tool})
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var stdout, stderr bytes.Buffer
	a := &App{Stdin: strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_templates"}}` + "\n"),
		Stdout: &stdout, Stderr: &stderr, Env: env}
	if code := a.Run([]string{"orchestrator-mcp", "--socket", ln.Socket()}); code != ExitOK {
		t.Fatalf("%d %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), `[\"list_templates\"]`) {
		t.Errorf("out %s", stdout.String())
	}
}

// stepping is an orchestrator that runs a two-step goal through its tools:
// it proposes the plan and delegates step 1; on moons' turn after a merge
// it delegates step 2 with a prompt from the report; on the last it says
// the goal is done. Other moons just answer.
type stepping struct {
	mu    sync.Mutex
	goal  string
	calls []string // tool results, in order
}

func (*stepping) ID() string       { return "stepping" }
func (*stepping) Provider() string { return "claude" }
func (*stepping) PassesMCP() bool  { return true }
func (*stepping) LimitsTools() bool {
	return true
}
func (*stepping) Check(context.Context) (provider.Status, error) {
	return provider.Status{Provider: "claude", State: provider.StateConnected}, nil
}

func (p *stepping) call(socket, tool string, in any) string {
	b, _ := json.Marshal(in)
	res := orchmcp.Forward(socket, orchmcp.Request{Tool: tool, Input: b})
	p.mu.Lock()
	p.calls = append(p.calls, tool+" "+res.Text)
	p.mu.Unlock()
	return res.Text
}

func (p *stepping) Stream(_ context.Context, req provider.Request) (<-chan provider.Event, error) {
	reply := "ok"
	input := req.Messages[len(req.Messages)-1].Text
	for _, s := range req.MCP {
		if s.Name != orchmcp.Server {
			continue
		}
		socket := s.Args[slices.Index(s.Args, "--socket")+1]
		switch {
		case strings.HasPrefix(input, "moons: step 1 ") && strings.Contains(input, " was approved"):
			report := input[strings.Index(input, "<report>")+len("<report>\n"):]
			report = report[:strings.Index(report, "\n</report>")]
			reply = p.call(socket, orchmcp.ToolDelegate, map[string]any{"goal_id": p.goal, "step": 2, "prompt": "test what the last step did: " + report})
		case strings.Contains(input, "every step of the goal is done"):
			reply = "the goal is done"
		case !strings.HasPrefix(input, "moons: "):
			plan := p.call(socket, orchmcp.ToolProposePlan, map[string]any{"steps": []goal.Step{
				{Title: "Write the page", Template: "dev", Prompt: "build login.html"},
				{Title: "Test it", Template: "dev", Prompt: "add a test"},
			}})
			var out goal.Plan
			_ = json.Unmarshal([]byte(plan), &out)
			p.mu.Lock()
			p.goal = out.Goal
			p.mu.Unlock()
			reply = p.call(socket, orchmcp.ToolDelegate, map[string]any{"goal_id": out.Goal, "step": 1})
		}
	}
	ch := make(chan provider.Event, 2)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: reply}
	ch <- provider.Event{Kind: provider.EventDone}
	close(ch)
	return ch, nil
}

// US-43 through the app, with real worktrees: the orchestrator delegates
// step 1; the user approves it, then the task's merge; the orchestrator
// gets the report and delegates step 2; /approve-rest and the merge end
// the goal.
func TestGoalDelegatesThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	put(t, ta.env.Cwd+"/.moons", map[string]string{"moons/lead/moon.yaml": moonFile("moon-lead", "sonnet") + "role: orchestrator\n"})
	for _, args := range [][]string{{"add", "."}, {"commit", "-qm", "lead"}} {
		if out, err := exec.Command("git", append([]string{"-C", ta.env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	was := notifyPoll
	notifyPoll = 5 * time.Millisecond
	t.Cleanup(func() { notifyPoll = was })
	drv := &stepping{}
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: ta.env, Drivers: []provider.Driver{drv}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	go func() {
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	g, d := s.GoalState(), s.Delegator()
	var lead tui.Moon
	for _, m := range s.Moons() {
		if m.Name() == "moon-lead" {
			lead = m
		}
		drainMoon(m)
	}
	ctx := context.Background()
	ask := func(kind string) tui.GoalAsk {
		t.Helper()
		timeout := time.After(10 * time.Second)
		for {
			select {
			case a := <-g.AskUpdates():
				if !a.Done && a.Kind == kind {
					return a
				}
			case <-timeout:
				t.Fatalf("no %s ask", kind)
			}
		}
	}
	// merge waits for task id's merge approval, then approves it.
	merge := func(id string) {
		t.Helper()
		timeout := time.After(10 * time.Second)
		for {
			select {
			case u := <-d.Updates():
				if u.ID == id && u.Pending {
					if u.Chat != "moon-lead" {
						t.Errorf("reports go to %q", u.Chat)
					}
					if _, err := d.Approve(ctx, id, u.Facts.Commit, ""); err != nil {
						t.Fatal(err)
					}
					return
				}
			case <-timeout:
				t.Fatalf("%s didn't report", id)
			}
		}
	}
	stepTask := func(goalID string, n int) string {
		t.Helper()
		gl, err := a.goalsDir().Get(goalID)
		if err != nil || len(gl.Steps) < n || gl.Steps[n-1].TaskID == "" {
			t.Fatalf("step %d: %+v %v", n, gl, err)
		}
		return gl.Steps[n-1].TaskID
	}

	if err := lead.Send(ctx, "add a login page"); err != nil {
		t.Fatal(err)
	}
	plan := ask(tui.AskPlan)
	if err := g.Answer(ctx, plan.ID, tui.PlanYes, "", nil); err != nil {
		t.Fatal(err)
	}
	step := ask(tui.AskDelegate)
	if step.Goal != plan.Goal || step.Steps[0].N != 1 || step.Steps[0].Template != "dev" {
		t.Fatalf("delegation %+v", step)
	}
	if err := g.Answer(ctx, step.ID, tui.PlanYes, "", nil); err != nil {
		t.Fatal(err)
	}
	t1 := stepTask(plan.Goal, 1)
	tk, err := a.tasksDir().Load(t1)
	if err != nil || tk.Parent.Kind != "goal" || tk.Parent.ID != plan.Goal || tk.Parent.Chat != "moon-lead" || tk.Prompt != "build login.html" {
		t.Fatalf("task %+v %v", tk, err)
	}
	merge(t1)

	// The orchestrator read the report and asks for step 2 with it.
	step = ask(tui.AskDelegate)
	if step.Steps[0].N != 2 || !step.Changed || !strings.HasPrefix(step.Steps[0].Prompt, "test what the last step did: ok") {
		t.Fatalf("delegation %+v", step)
	}
	if err := g.Answer(ctx, step.ID, tui.PlanRest, "", nil); err != nil {
		t.Fatal(err)
	}
	merge(stepTask(plan.Goal, 2))

	deadline := time.Now().Add(10 * time.Second)
	for {
		gl, _ := a.goalsDir().Get(plan.Goal)
		drv.mu.Lock()
		last := drv.calls
		drv.mu.Unlock()
		if gl.Status == goal.Done && len(last) == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("goal %+v calls %v", gl, last)
		}
		time.Sleep(10 * time.Millisecond)
	}
	log, _ := approve.Log(a.tasksDir().Dir)
	var kinds []string
	for _, l := range log {
		kinds = append(kinds, string(l.Kind))
	}
	if strings.Join(kinds, ",") != "plan,delegate,merge,delegate,plan_rest,merge" {
		t.Errorf("log %v", kinds)
	}
}

// proposing is an orchestrator that proposes moon-docs, then lists the
// templates.
type proposing struct{ planning }

func (p *proposing) Stream(_ context.Context, req provider.Request) (<-chan provider.Event, error) {
	reply := "ok"
	for _, s := range req.MCP {
		if s.Name != orchmcp.Server {
			continue
		}
		socket := s.Args[slices.Index(s.Args, "--socket")+1]
		in, _ := json.Marshal(map[string]any{"name": "moon-docs", "provider": "claude", "purpose": "writes the docs", "tasks": []string{"README"}, "access": "read"})
		res := orchmcp.Forward(socket, orchmcp.Request{Tool: orchmcp.ToolProposeMoon, Input: in})
		list := orchmcp.Forward(socket, orchmcp.Request{Tool: orchmcp.ToolListTemplates, Input: json.RawMessage(`{}`)})
		reply = res.Text + "\n" + list.Text
	}
	ch := make(chan provider.Event, 2)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: reply}
	ch <- provider.Event{Kind: provider.EventDone}
	close(ch)
	return ch, nil
}

// US-44 through the app: a proposed moon approved as it is (what an
// attached terminal does) is written in the project and is a template at
// once; a proposed orchestrator is refused.
func TestProposeMoonThroughTheApp(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "", nil }, Getenv: os.Getenv}
	put(t, env.Cwd+"/.moons", map[string]string{"moons/lead/moon.yaml": moonFile("moon-lead", "sonnet") + "role: orchestrator\n"})
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{&proposing{}}}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	g := s.GoalState()
	var lead tui.Moon
	for _, m := range s.Moons() {
		if m.Name() == "moon-lead" {
			lead = m
		}
	}
	replies := make(chan string, 2)
	go func() {
		for e := range lead.Events() {
			if e.Kind == moon.EventTurnDone {
				replies <- e.Text
			}
		}
	}()
	if err := lead.Send(context.Background(), "document the project"); err != nil {
		t.Fatal(err)
	}
	var ask tui.GoalAsk
	select {
	case ask = <-g.AskUpdates():
	case <-time.After(5 * time.Second):
		t.Fatal("no proposal")
	}
	if ask.Kind != tui.AskMoon || ask.Proposal == nil || ask.Proposal.Name != "moon-docs" || ask.Clash {
		t.Fatalf("ask %+v", ask)
	}
	if err := g.Answer(context.Background(), ask.ID, tui.PlanYes, "", nil); err != nil {
		t.Fatal(err)
	}
	var reply string
	select {
	case reply = <-replies:
	case <-time.After(5 * time.Second):
		t.Fatal("no reply")
	}
	if !strings.Contains(reply, `{"created":true,"name":"moon-docs"}`) || !strings.Contains(reply, `"name":"moon-docs","role":"worker","access":"read"`) {
		t.Errorf("reply %q", reply)
	}
	b, err := os.ReadFile(env.Cwd + "/.moons/moons/moon-docs/moon.yaml")
	if err != nil || !strings.Contains(string(b), "writes the docs") || !strings.Contains(string(b), "access: read") {
		t.Fatalf("file %s %v", b, err)
	}
	if code, o, e := run(env, "validate"); code != ExitOK {
		t.Errorf("validate: %d %s %s", code, o, e)
	}
}

// watching is an orchestrator that adds a watcher (twice), then plans and
// delegates one step to moon leaky; it keeps the turns moons gives it.
type watching struct {
	mu    sync.Mutex
	calls []string
	turns []string
}

func (*watching) ID() string       { return "watching" }
func (*watching) Provider() string { return "claude" }
func (*watching) PassesMCP() bool  { return true }
func (*watching) LimitsTools() bool {
	return true
}
func (*watching) Check(context.Context) (provider.Status, error) {
	return provider.Status{Provider: "claude", State: provider.StateConnected}, nil
}

func (p *watching) Stream(_ context.Context, req provider.Request) (<-chan provider.Event, error) {
	input := req.Messages[len(req.Messages)-1].Text
	for _, s := range req.MCP {
		if s.Name != orchmcp.Server {
			continue
		}
		socket := s.Args[slices.Index(s.Args, "--socket")+1]
		call := func(tool string, in any) string {
			b, _ := json.Marshal(in)
			res := orchmcp.Forward(socket, orchmcp.Request{Tool: tool, Input: b})
			p.mu.Lock()
			p.calls = append(p.calls, tool+" "+res.Text)
			p.mu.Unlock()
			return res.Text
		}
		if strings.HasPrefix(input, "moons: ") {
			p.mu.Lock()
			p.turns = append(p.turns, input)
			p.mu.Unlock()
			break
		}
		call(orchmcp.ToolAddWatcher, map[string]string{"name": "moon-watch"})
		call(orchmcp.ToolAddWatcher, map[string]string{"name": "moon-eye"})
		var plan goal.Plan
		_ = json.Unmarshal([]byte(call(orchmcp.ToolProposePlan, map[string]any{"steps": []goal.Step{{Title: "Config", Template: "leaky", Prompt: "add the config"}}})), &plan)
		call(orchmcp.ToolDelegate, map[string]any{"goal_id": plan.Goal, "step": 1})
	}
	ch := make(chan provider.Event, 2)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: "ok"}
	ch <- provider.Event{Kind: provider.EventDone}
	close(ch)
	return ch, nil
}

func (p *watching) seen() ([]string, []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls), slices.Clone(p.turns)
}

// US-45 through the app, under --auto-approve: the orchestrator adds a
// watcher without asking; a step's task that writes a key is paused, and
// the orchestrator hears the alert (never the key); the task stays paused.
func TestWatcherAlertsThroughTheApp(t *testing.T) {
	ta := newTaskApp(t)
	put(t, ta.env.Cwd+"/.moons", map[string]string{
		"moons/lead/moon.yaml":  moonFile("moon-lead", "sonnet") + "role: orchestrator\n",
		"moons/leaky/moon.yaml": moonFile("leaky", "sonnet") + "access: write\nscripts:\n  - {name: leak, run: sh -c 'printf \"key = AKIA%s\\n\" Z7Q3XK9W2MPLV4RB > leak.txt'}\n",
	})
	for _, args := range [][]string{{"add", "."}, {"commit", "-qm", "lead"}} {
		if out, err := exec.Command("git", append([]string{"-C", ta.env.Cwd}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	was := notifyPoll
	notifyPoll = 5 * time.Millisecond
	t.Cleanup(func() { notifyPoll = was })
	drv := &watching{}
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: ta.env, Drivers: []provider.Driver{drv}, autoApprove: true}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	go func() {
		for r := range s.Approvals().Requests() {
			r.Reply <- true
		}
	}()
	for _, m := range s.Moons() {
		drainMoon(m)
		if m.Name() == "moon-lead" {
			if err := m.Send(context.Background(), "add the config"); err != nil {
				t.Fatal(err)
			}
		}
	}
	go func() {
		for range s.Delegator().Updates() {
		}
	}()
	var turns []string
	deadline := time.Now().Add(15 * time.Second)
	for len(turns) == 0 {
		if time.Now().After(deadline) {
			calls, _ := drv.seen()
			t.Fatalf("no alert turn; calls %v", calls)
		}
		time.Sleep(10 * time.Millisecond)
		_, turns = drv.seen()
	}
	calls, _ := drv.seen()
	if calls[0] != `add_watcher {"created":true}` || calls[1] != `add_watcher {"error":"exists"}` {
		t.Errorf("calls %v", calls)
	}
	if !strings.Contains(turns[0], "rule secret_leak, severity high") || !strings.Contains(turns[0], "paused the task") || strings.Contains(turns[0], "Z7Q3XK9W2MPLV4RB") {
		t.Errorf("turn %q", turns[0])
	}
	b, err := os.ReadFile(ta.env.Cwd + "/.moons/moons/moon-watch/moon.yaml")
	if err != nil || !strings.Contains(string(b), "role: watcher") || !strings.Contains(string(b), "access: read") {
		t.Fatalf("watcher %s %v", b, err)
	}
	if code, o, e := run(ta.env, "validate"); code != ExitOK {
		t.Errorf("validate: %s %s", o, e)
	}
	// Auto-approve never resumes it.
	time.Sleep(100 * time.Millisecond)
	gl, _ := a.goalsDir().List()
	if len(gl) != 1 || gl[0].Steps[0].TaskID == "" {
		t.Fatalf("goals %+v", gl)
	}
	tk, _ := a.tasksDir().Load(gl[0].Steps[0].TaskID)
	if tk.Status != "paused" || len(tk.Commits) != 0 {
		t.Errorf("task %+v", tk)
	}
}

// A step's update says when approving it merged nothing.
func TestStepEventSaysWhatWasMerged(t *testing.T) {
	for name, c := range map[string]struct {
		t       task.Task
		noMerge bool
	}{
		"merged":              {task.Task{Status: task.Approved, Merge: "abc"}, false},
		"report only":         {task.Task{Status: task.Approved}, true},
		"resolved by another": {task.Task{Status: task.Approved, ResolvedBy: "t_1"}, false},
		"not approved yet":    {task.Task{Status: task.Reported}, false},
	} {
		if got := stepEvent(c.t, "", false, 0).NoMerge; got != c.noMerge {
			t.Errorf("%s: NoMerge %v", name, got)
		}
	}
}

// extending asks for a second step in the same turn as the first, so the
// first can be approved while the second waits.
type extending struct{ stepping }

func (p *extending) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	input := req.Messages[len(req.Messages)-1].Text
	i := slices.IndexFunc(req.MCP, func(s provider.MCPServer) bool { return s.Name == orchmcp.Server })
	reply := "ok"
	if i >= 0 && !strings.HasPrefix(input, "moons: ") {
		args := req.MCP[i].Args
		socket := args[slices.Index(args, "--socket")+1]
		var plan goal.Plan
		_ = json.Unmarshal([]byte(p.call(socket, orchmcp.ToolProposePlan, map[string]any{"steps": []goal.Step{{Title: "Write the page", Template: "dev", Prompt: "build login.html"}}})), &plan)
		p.call(socket, orchmcp.ToolDelegate, map[string]any{"goal_id": plan.Goal, "step": 1})
		reply = p.call(socket, orchmcp.ToolDelegate, map[string]any{"goal_id": plan.Goal, "step": 2, "template": "dev", "title": "Test it", "prompt": "add a test"})
	}
	ch := make(chan provider.Event, 2)
	ch <- provider.Event{Kind: provider.EventTextDelta, Text: reply}
	ch <- provider.Event{Kind: provider.EventDone}
	close(ch)
	return ch, nil
}

// A goal the last run left open, with every step approved, closes when the
// app starts.
func TestStartClosesGoalsLeftWaiting(t *testing.T) {
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "", nil }, Getenv: os.Getenv}
	put(t, env.Cwd+"/.moons", map[string]string{"moons/lead/moon.yaml": moonFile("lead", "sonnet") + "role: orchestrator\n"})
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
	g := goal.Goal{ID: "g_00000000000a", Orchestrator: "lead", Status: goal.Running, Steps: []goal.Step{{N: 1, Status: goal.StepDone, TaskID: "t_00000000000a"}}}
	if err := a.goalsDir().Save(g); err != nil {
		t.Fatal(err)
	}
	s, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		t.Fatal(out.String())
	}
	defer s.Close()
	if g, _ = a.goalsDir().Get(g.ID); g.Status != goal.Done {
		t.Errorf("goal %+v", g)
	}
}

// A goal that another moons on the project may hold open stays open, until
// that one is gone.
func TestSecondMoonsLeavesGoalsOpen(t *testing.T) {
	env := Env{ConfigDir: t.TempDir(), Cwd: t.TempDir(), DataDir: t.TempDir(), LookPath: func(string) (string, error) { return "", nil }, Getenv: os.Getenv}
	put(t, env.Cwd+"/.moons", map[string]string{"moons/lead/moon.yaml": moonFile("lead", "sonnet") + "role: orchestrator\n"})
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: env, Drivers: []provider.Driver{quiet{}}}
	open := func() session.Session {
		t.Helper()
		s, ok := a.localSession(slog.New(slog.DiscardHandler))
		if !ok {
			t.Fatal(out.String())
		}
		return s
	}
	first := open()
	g := goal.Goal{ID: "g_00000000000a", Orchestrator: "lead", Status: goal.Running, Steps: []goal.Step{{N: 1, Status: goal.StepDone, TaskID: "t_00000000000a"}}}
	if err := a.goalsDir().Save(g); err != nil {
		t.Fatal(err)
	}
	second := open()
	status := func(want goal.Status, when string) {
		t.Helper()
		if g, err := a.goalsDir().Get(g.ID); err != nil || g.Status != want {
			t.Errorf("%s: goal is %s, want %s (%v)", when, g.Status, want, err)
		}
	}
	status(goal.Running, "beside the first")
	first.Close()
	third := open()
	status(goal.Running, "beside the second")
	second.Close()
	third.Close()
	open().Close()
	status(goal.Done, "alone")
}

//go:build unix

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/goal"
	"github.com/atlana-ai-hq/atlana-moons/internal/moon"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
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
	if name, err := g.Orchestrator(); err != nil || name != "moon-lead" {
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
	waitPlan := func() tui.PlanAsk {
		t.Helper()
		select {
		case p := <-g.PlanUpdates():
			return p
		case <-time.After(5 * time.Second):
			t.Fatal("no plan")
		}
		return tui.PlanAsk{}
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
	if p.Moon != "moon-lead" || len(p.Steps) != 2 || p.Steps[1].N != 2 || len(g.Plans()) != 1 {
		t.Fatalf("plan %+v", p)
	}
	if err := g.AnswerPlan(context.Background(), p.ID, tui.PlanNo, "one step is enough", nil); err != nil {
		t.Fatal(err)
	}
	reply := waitReply()
	if !strings.Contains(reply, `"answer":"no"`) || !strings.Contains(reply, "one step is enough") {
		t.Errorf("reply %q", reply)
	}
	if !strings.Contains(reply, `{"name":"moon-dev","role":"worker","access":"write","provider":"claude","purpose":"p"}`) || strings.Contains(reply, `"name":"moon-lead"`) {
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
	if err := g.AnswerPlan(context.Background(), p.ID, tui.PlanYes, "", nil); err != nil {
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
			_, err := s.GoalState().Orchestrator()
			if err == nil || !strings.HasPrefix(err.Error(), c.want+": ") {
				t.Errorf("%v", err)
			}
		})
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

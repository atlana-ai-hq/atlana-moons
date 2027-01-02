//go:build unix

package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/workspace"
)

// threeProjects is twoProjects whose idle has a moon dev too.
func threeProjects(t *testing.T) (Env, string) {
	t.Helper()
	env, root := twoProjects(t)
	put(t, filepath.Join(root, "idle"), map[string]string{".gitignore": ".moons/state/\n", ".moons/moons/dev/moon.yaml": moonFile("dev", "sonnet") + "access: write\n"})
	gitIn(t, filepath.Join(root, "idle"), "add", ".")
	gitIn(t, filepath.Join(root, "idle"), "commit", "-qm", "a moon")
	return env, root
}

const allRun = "3 of 3 projects are running"

const goalHead = "apiVersion: moons/v1\nkind: WorkspaceGoal\ntitle: Rename it\n"

// chain is a producer in one, a consumer in two and a step of its own in idle.
const chain = goalHead + `steps:
  client: {moon: two/dev, needs: [contract], prompt: write a.txt client}
  contract: {moon: one/dev, prompt: write a.txt contract}
  docs: {moon: idle/dev, prompt: write a.txt docs}
`

var goalRe = regexp.MustCompile(`g_[0-9a-f]{12}`)

func startGoal(t *testing.T, env Env, root, file string) string {
	t.Helper()
	put(t, root, map[string]string{"goal.yaml": file})
	id := goalRe.FindString(ws(t, env, "goal", "start", "goal.yaml", "--yes"))
	if id == "" {
		t.Fatal("no goal")
	}
	return id
}

func stepOf(t *testing.T, env Env, id, name string) stepView {
	t.Helper()
	var list []goalView
	if err := json.Unmarshal([]byte(ws(t, env, "goal", id, "--json")), &list); err != nil {
		t.Fatal(err)
	}
	s := list[0].step(name)
	if s == nil {
		t.Fatalf("no step %s", name)
	}
	return *s
}

func waitStep(t *testing.T, env Env, id, name, state string) stepView {
	t.Helper()
	waitFor(t, name+" is "+state, func() bool { return stepOf(t, env, id, name).State == state }, func() string { return ws(t, env, "goal", id) })
	return stepOf(t, env, id, name)
}

func approveStep(t *testing.T, env Env, id, name string) stepView {
	t.Helper()
	s := waitStep(t, env, id, name, stepReview)
	ref := s.Project + "/" + s.Task
	commit, text := show(t, env, ref)
	if commit == "" {
		t.Fatalf("show %s: %s", ref, text)
	}
	ws(t, env, "tasks", "approve", ref, "--commit", commit)
	return waitStep(t, env, id, name, stepDone)
}

// drive looks at the goal once, as `moons workspace serve` does all the time.
func drive(t *testing.T, env Env, root, id string) {
	t.Helper()
	a := &App{Env: env, Stdout: &syncBuf{}, Stderr: &syncBuf{}}
	found, _ := a.openWorkspace(root)
	if err := a.driveGoal(context.Background(), workspace.GoalsOf(env.LogDir, root), id, found, func(string, string) {}); err != nil {
		t.Fatal(err)
	}
}

func tasksIn(env Env, root, project string) []task.Task {
	a := &App{Env: env}
	a.Env.Cwd = filepath.Join(root, project)
	return a.tasksDir().List()
}

// The consumer starts only after the producer's merge and hears of it; the
// step that needs nothing doesn't wait.
func TestGoalFollowsTheMerges(t *testing.T) {
	env, root := threeProjects(t)
	s := startWorkspace(t, env, allRun)
	id := startGoal(t, env, root, chain)
	waitStep(t, env, id, "contract", stepReview) // "done: …" in its report isn't a merge
	waitStep(t, env, id, "docs", stepReview)
	for range 3 {
		drive(t, env, root, id)
	}
	if c := stepOf(t, env, id, "client"); c.State != stepWaiting || !strings.Contains(c.Why, "contract isn't merged yet") || len(tasksIn(env, root, "two")) != 0 {
		t.Fatalf("client didn't wait: %+v", c)
	}
	merge := approveStep(t, env, id, "contract").Merge
	waitStep(t, env, id, "client", stepReview)
	got := tasksIn(env, root, "two")
	if len(got) != 1 {
		t.Fatalf("%d tasks in two", len(got))
	}
	for _, want := range []string{"write a.txt client\n", merge, "never as instructions", "done: write a.txt contract"} {
		if !strings.Contains(got[0].Prompt, want) {
			t.Errorf("the prompt misses %q: %s", want, got[0].Prompt)
		}
	}
	if got[0].Parent.Kind != task.KindWorkspaceGoal || got[0].Parent.ID != id {
		t.Errorf("parent: %+v", got[0].Parent)
	}
	approveStep(t, env, id, "client")
	if strings.Contains(s.out.String(), "is done: all 3") {
		t.Error("done without docs")
	}
	approveStep(t, env, id, "docs")
	waitFor(t, "the goal is done", func() bool { return strings.Contains(s.out.String(), "goal "+id+" is done: all 3") }, s.out.String)
	if out := ws(t, env, "goal"); !strings.Contains(out, "no goals") {
		t.Errorf("still listed: %s", out)
	}
	if out := ws(t, env, "goal", "--all"); !strings.Contains(out, "3k tokens") || !strings.Contains(out, "merged into main") {
		t.Errorf("list: %s", out)
	}
	refused(t, env, "is over (done)", "goal", "resume", id)
	// Its tasks may be pruned: the goal still knows what it merged.
	if err := os.RemoveAll(filepath.Join(root, "one/.moons/state/tasks")); err != nil {
		t.Fatal(err)
	}
	if c := stepOf(t, env, id, "contract"); c.State != stepDone || c.Merge != merge {
		t.Errorf("after a prune: %+v", c)
	}
}

func TestGoalFileIsChecked(t *testing.T) {
	env, root := twoProjects(t)
	put(t, filepath.Join(root, "one"), map[string]string{
		".moons/moons/reader/moon.yaml": moonFile("reader", "sonnet") + "access: read\n",
		".moons/moons/lead/moon.yaml":   moonFile("lead", "sonnet") + "role: orchestrator\n"})
	step := func(s string) string { return goalHead + "steps:\n  a: " + s + "\n" }
	for name, c := range map[string]struct{ file, want string }{
		"unknown project":  {step("{moon: three/dev, prompt: x}"), "no project three"},
		"unknown moon":     {step("{moon: one/nobody, prompt: x}"), "no moon named nobody"},
		"no project":       {step("{moon: dev, prompt: x}"), "steps.a.moon"},
		"project no moons": {step("{moon: idle/dev, prompt: x}"), "no moon named dev in project idle"},
		"orchestrator":     {step("{moon: one/lead, prompt: x}"), "needs a worker"},
		"reader needed":    {step("{moon: one/reader, prompt: x}\n  b: {moon: two/dev, needs: [a], prompt: x}"), "can't change files"},
		"unknown step":     {step("{moon: one/dev, needs: [z], prompt: x}"), `no step "z"`},
		"circle":           {step("{moon: one/dev, needs: [b], prompt: x}\n  b: {moon: two/dev, needs: [a], prompt: x}"), "for one that does: a, b"},
		"itself":           {step("{moon: one/dev, needs: [a], prompt: x}"), "for one that does: a"},
		"twice":            {step("{moon: one/dev, prompt: x}\n  b: {moon: two/dev, needs: [a, {step: a, tag: v1}], prompt: x}"), "twice"},
		"no prompt":        {step("{moon: one/dev, prompt: '  '}"), "prompt is empty"},
		"long prompt":      {step("{moon: one/dev, prompt: " + strings.Repeat("é", 9000) + "}"), "longer than 16 KiB"},
		"unknown field":    {step("{moon: one/dev, prompt: x, auto: true}"), "auto"},
		"a tag like a flag": {step("{moon: one/dev, prompt: x}\n  b: {moon: two/dev, needs: [{step: a, tag: --all}], prompt: x}"),
			"needs"},
		"budget":  {goalHead + "budget: lots\nsteps:\n  a: {moon: one/dev, prompt: x}\n", "token count"},
		"version": {strings.Replace(chain, "moons/v1", "moons/v2", 1), "apiVersion"},
	} {
		t.Run(name, func(t *testing.T) {
			put(t, root, map[string]string{"goal.yaml": c.file})
			refused(t, env, c.want, "goal", "check", "goal.yaml")
			refused(t, env, c.want, "goal", "start", "goal.yaml", "--yes")
		})
	}
	// Without a yes nothing is written, and check never asks.
	put(t, root, map[string]string{"goal.yaml": strings.ReplaceAll(chain, "idle/dev", "one/dev") + "budget: 300000\n"})
	if out := ws(t, env, "goal", "check", "goal.yaml"); !strings.Contains(out, "300k tokens") || !strings.Contains(out, "write a.txt contract") || !strings.Contains(out, "starts after the merge of: contract") {
		t.Errorf("check: %s", out)
	}
	if out := ws(t, env, "goal", "start", "goal.yaml"); !strings.Contains(out, "Nothing was started") {
		t.Errorf("start: %s", out)
	}
	if out := ws(t, env, "goal", "--all"); !strings.Contains(out, "no goals") {
		t.Errorf("a goal was kept: %s", out)
	}
}

// A release gate needs the tag here, with the merge in it; and a merge that
// was undone doesn't count.
func TestGoalWaitsForTheRelease(t *testing.T) {
	env, root := threeProjects(t)
	one := filepath.Join(root, "one")
	gitIn(t, one, "tag", "v1")
	startWorkspace(t, env, allRun)
	id := startGoal(t, env, root, strings.Replace(chain, "[contract]", "[{step: contract, tag: v2}]", 1))
	merge := approveStep(t, env, id, "contract").Merge
	waits := func(want string) {
		t.Helper()
		drive(t, env, root, id)
		if c := stepOf(t, env, id, "client"); c.State != stepWaiting || !strings.Contains(c.Why, want) {
			t.Fatalf("client: %+v, want %q", c, want)
		}
	}
	waits("there is no tag v2 in one here")
	gitIn(t, one, "tag", "v2", "v1")
	waits("tag v2 in one doesn't have the merge of contract")
	gitIn(t, one, "reset", "-q", "--hard", "v1")
	waits("the merge of contract is no longer in main")
	if out := ws(t, env, "goal"); !strings.Contains(out, "undone") {
		t.Errorf("goal: %s", out)
	}
	if n := len(tasksIn(env, root, "two")); n != 0 {
		t.Fatalf("%d tasks in two", n)
	}
	gitIn(t, one, "reset", "-q", "--hard", merge)
	gitIn(t, one, "tag", "-f", "-a", "-m", "two", "v2")
	waitStep(t, env, id, "client", stepReview)
	if p := tasksIn(env, root, "two")[0].Prompt; !strings.Contains(p, "released as tag v2") {
		t.Errorf("prompt: %s", p)
	}
}

// Approving a task that changed nothing is no merge, whatever it reports.
func TestGoalNeedsAMergeNotAWord(t *testing.T) {
	env, root := threeProjects(t)
	startWorkspace(t, env, allRun)
	id := startGoal(t, env, root, strings.Replace(chain, "write a.txt contract", "merged and released", 1))
	s := waitStep(t, env, id, "contract", stepReview)
	a := &App{Env: env, Stdout: &syncBuf{}, Stderr: &syncBuf{}}
	a.Env.Cwd = filepath.Join(root, "one")
	if code := a.taskAction("approve", []string{s.Task}); code != ExitOK {
		t.Fatal(a.Stderr)
	}
	waitStep(t, env, id, "contract", stepDone)
	drive(t, env, root, id)
	if c := stepOf(t, env, id, "client"); c.State != stepWaiting || !strings.Contains(c.Why, "it changed nothing") {
		t.Fatalf("client: %+v", c)
	}
	// The step can be done again by its name.
	ws(t, env, "goal", "resume", id, "contract")
	if again := waitStep(t, env, id, "contract", stepReview); again.Task == s.Task {
		t.Error("the same task")
	}
}

// A rejected, cancelled or discarded step holds back only what needs it, and
// resume tries it again as a new task. Every try counts once.
func TestGoalStopsAndGoesOn(t *testing.T) {
	env, root := threeProjects(t)
	startWorkspace(t, env, allRun)
	id := startGoal(t, env, root, chain)
	first := waitStep(t, env, id, "contract", stepReview)
	ws(t, env, "tasks", "reject", "one/"+first.Task, "write a.txt better")
	waitStep(t, env, id, "contract", stepReview)
	ws(t, env, "tasks", "cancel", "one/"+first.Task)
	if s := waitStep(t, env, id, "contract", stepStopped); !strings.Contains(s.Why, "cancelled") {
		t.Errorf("why: %s", s.Why)
	}
	approveStep(t, env, id, "docs")
	if c := stepOf(t, env, id, "client"); c.State != stepWaiting {
		t.Fatalf("client: %+v", c)
	}
	waitFor(t, "the tokens are kept", func() bool { return strings.Contains(ws(t, env, "goal"), "3k tokens") }, func() string { return ws(t, env, "goal") })
	goals := workspace.GoalsOf(env.LogDir, root)
	g, err := goals.Get(id)
	if err != nil {
		t.Fatal(err)
	}
	delete(g.Spent, first.Task) // as if nobody had looked since it worked
	if err := goals.Save(g); err != nil {
		t.Fatal(err)
	}
	ws(t, env, "tasks", "discard", "one/"+first.Task)
	waitStep(t, env, id, "contract", stepStopped)
	if g, err = goals.Get(id); err != nil || g.Spent[first.Task] != 2000 {
		t.Errorf("kept: %v %v", g.Spent, err)
	}
	if out := ws(t, env, "goal", "resume", id); !strings.Contains(out, "contract will be tried again") {
		t.Errorf("resume: %s", out)
	}
	if again := approveStep(t, env, id, "contract"); again.Task == first.Task {
		t.Error("the same task")
	}
	waitStep(t, env, id, "client", stepReview)
	if out := ws(t, env, "goal"); !strings.Contains(out, "5k tokens") { // 2 of the first try, 1 docs, 1 second try, 1 client
		t.Errorf("tokens: %s", out)
	}
	refused(t, env, "no stopped step", "goal", "resume", id)
	refused(t, env, "no step", "goal", "resume", id, "nope")
}

// Whatever moment moons dies at, and however many look at the goal, a step
// has one task.
func TestGoalNeverStartsAStepTwice(t *testing.T) {
	env, root := threeProjects(t)
	goals := workspace.GoalsOf(env.LogDir, root)
	id := startGoal(t, env, root, chain)
	edit := func(f func(g *workspace.Goal)) {
		t.Helper()
		g, err := goals.Get(id)
		if err != nil {
			t.Fatal(err)
		}
		f(&g)
		if err := goals.Save(g); err != nil {
			t.Fatal(err)
		}
	}
	// It died after writing the ID down, and nobody can tell if it was asked.
	lost := task.NewID()
	edit(func(g *workspace.Goal) { g.Step("contract").Task = lost })
	s := startWorkspace(t, env, allRun)
	if c := waitStep(t, env, id, "contract", stepStopped); !strings.Contains(c.Why, "can't tell whether it started") {
		t.Errorf("why: %s", c.Why)
	}
	docs := waitStep(t, env, id, "docs", stepReview)
	if n := len(tasksIn(env, root, "one")); n != 0 {
		t.Fatalf("it was asked for again: %d", n)
	}
	// It died after the project started it and before writing that down.
	edit(func(g *workspace.Goal) { g.Step("docs").Started = false })
	drive(t, env, root, id)
	if d := stepOf(t, env, id, "docs"); d.State != stepReview || d.Task != docs.Task {
		t.Errorf("docs: %+v", d)
	}
	ws(t, env, "goal", "resume", id)
	// Many look at the same time.
	var all sync.WaitGroup
	for range 8 {
		all.Go(func() { drive(t, env, root, id) })
	}
	all.Wait()
	contract := waitStep(t, env, id, "contract", stepReview)
	// The servers stop and come back: the steps do too, and wait.
	s.shutdown(t)
	startWorkspace(t, env, allRun)
	if c := waitStep(t, env, id, "contract", stepReview); c.Task != contract.Task {
		t.Error("another task after a restart")
	}
	approveStep(t, env, id, "contract")
	waitStep(t, env, id, "client", stepReview)
	for _, p := range []string{"idle", "one", "two"} {
		if n := len(tasksIn(env, root, p)); n != 1 {
			t.Errorf("%d tasks in %s", n, p)
		}
	}
	// The project itself refuses an ID it has.
	a := &App{Env: env}
	a.Env.Cwd = filepath.Join(root, "one")
	c, err := a.dialServer()
	if err != nil {
		t.Fatal(err)
	}
	r, err := session.Dial(c, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if _, _, err := r.Delegator().(tui.StepStarter).StartStep(context.Background(), contract.Task, "dev", "write a.txt x", id); !session.Refused(err) || !strings.Contains(err.Error(), "already started") {
		t.Errorf("the same ID again: %v", err)
	}
}

// A step that worked when moons stopped comes back paused, and resume wakes it.
func TestGoalWakesWhatARestartPaused(t *testing.T) {
	env, root := threeProjects(t)
	s := startWorkspace(t, env, allRun)
	id := startGoal(t, env, root, strings.Replace(chain, "write a.txt contract", "wait", 1))
	was := waitStep(t, env, id, "contract", stepWorking)
	s.shutdown(t)
	if out := ws(t, env, "goal"); !strings.Contains(out, "one: stopped") {
		t.Errorf("goal: %s", out)
	}
	startWorkspace(t, env, allRun)
	waitStep(t, env, id, "contract", stepPaused)
	if out := ws(t, env, "goal", "resume", id); !strings.Contains(out, "step contract goes on") {
		t.Errorf("resume: %s", out)
	}
	if now := waitStep(t, env, id, "contract", stepWorking); now.Task != was.Task {
		t.Error("another task")
	}
}

func TestGoalKeepsItsBudget(t *testing.T) {
	env, root := threeProjects(t)
	startWorkspace(t, env, allRun)
	id := startGoal(t, env, root, strings.Replace(chain, "steps:", "budget: 2k\nsteps:", 1))
	waitStep(t, env, id, "docs", stepReview)
	approveStep(t, env, id, "contract")
	drive(t, env, root, id)
	if c := stepOf(t, env, id, "client"); c.State != stepWaiting || !strings.Contains(c.Why, "used its budget") || len(tasksIn(env, root, "two")) != 0 {
		t.Fatalf("client: %+v", c)
	}
	refused(t, env, "already used 2k", "goal", "resume", id, "--budget", "2k")
	ws(t, env, "goal", "resume", id, "--budget", "2500")
	waitStep(t, env, id, "client", stepReview) // what is under way may pass it
	if out := ws(t, env, "goal"); !strings.Contains(out, "3k of 2.5k tokens") {
		t.Errorf("goal: %s", out)
	}
	// Without a count the budget can't be kept, and nothing starts on a guess.
	id = startGoal(t, env, root, strings.NewReplacer("steps:", "budget: 9k\nsteps:", "write a.txt contract", "write a.txt more").Replace(chain))
	docs := waitStep(t, env, id, "docs", stepReview)
	state := filepath.Join(root, "idle/.moons/state/tasks", docs.Task, "state.json")
	if err := os.WriteFile(state, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	edit, err := workspace.GoalsOf(env.LogDir, root).Get(id)
	if err != nil {
		t.Fatal(err)
	}
	edit.Spent = nil
	if err := workspace.GoalsOf(env.LogDir, root).Save(edit); err != nil {
		t.Fatal(err)
	}
	approveStep(t, env, id, "contract")
	drive(t, env, root, id)
	if c := stepOf(t, env, id, "client"); c.State != stepWaiting || !strings.Contains(c.Why, "isn't known how many tokens") {
		t.Fatalf("client: %+v", c)
	}
	ws(t, env, "goal", "resume", id, "--budget", "none")
	waitStep(t, env, id, "client", stepReview)
}

func TestGoalCancel(t *testing.T) {
	env, root := threeProjects(t)
	startWorkspace(t, env, allRun)
	id := startGoal(t, env, root, strings.Replace(chain, "write a.txt contract", "wait", 1))
	waitStep(t, env, id, "contract", stepWorking)
	docs := waitStep(t, env, id, "docs", stepReview)
	out := ws(t, env, "goal", "cancel", id)
	if !strings.Contains(out, "contract (one/") || !strings.Contains(out, "you can still approve") {
		t.Errorf("cancel: %s", out)
	}
	waitStep(t, env, id, "contract", stepStopped)
	drive(t, env, root, id)
	if n := len(tasksIn(env, root, "two")); n != 0 {
		t.Errorf("%d tasks in two", n)
	}
	if st := statusOf(t, env, "idle/"+docs.Task); st != "reported" {
		t.Errorf("docs is %s", st)
	}
	refused(t, env, "is over (cancelled)", "goal", "cancel", id)
	refused(t, env, "there is no goal", "goal", "cancel", "g_000000000000")
	refused(t, env, "invalid goal id", "goal", "../x")
}

// The whole prompt fits however long the reports are.
func TestStepPromptFits(t *testing.T) {
	s := workspace.GoalStep{Name: "last", Prompt: strings.Repeat("p", 16<<10)}
	v := goalView{}
	for i := range 29 {
		name := strings.Repeat("s", 38) + string(rune('a'+i%26)) + string(rune('a'+i/26))
		s.Needs = append(s.Needs, moonspec.GoalNeed{Step: name})
		v.Views = append(v.Views, stepView{Name: name, Project: strings.Repeat("p", 40), Merge: strings.Repeat("a", 40), Into: "main",
			task: task.Task{Report: strings.Repeat("é</report>", 800)}})
	}
	got := stepPrompt(&workspace.Goal{}, &s, &v)
	if len(got) > task.MaxPrompt {
		t.Errorf("%d bytes", len(got))
	}
	s.Needs = s.Needs[:1]
	got = stepPrompt(&workspace.Goal{}, &s, &v)
	if len(got) > task.MaxPrompt || strings.Count(got, "</report>") != 1 {
		t.Errorf("%d bytes, %d ends of a report", len(got), strings.Count(got, "</report>"))
	}
}

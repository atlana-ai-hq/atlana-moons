package cli

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/session"
	"github.com/atlana-ai-hq/atlana-moons/internal/task"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui"
	"github.com/atlana-ai-hq/atlana-moons/internal/tui/tuitest"
)

// Mission-control US-5: a rehearsal of what went wrong when moons was first
// used on Atlana Station, and of what must keep working. The app, git and the
// screens are the real ones, in a repository made for the test; the provider
// is an actor, so no model is called. Every scene plays in a local terminal
// and in an attached one, and only keys are pressed.

// actor plays the worker its prompt asks for.
type actor struct {
	quiet
	release chan struct{} // lets the silent worker finish
}

func (a *actor) Stream(ctx context.Context, req provider.Request) (<-chan provider.Event, error) {
	prompt := req.Messages[len(req.Messages)-1].Text
	ch := make(chan provider.Event, 8)
	say := func(text string) {
		ch <- provider.Event{Kind: provider.EventTextDelta, Text: text}
		ch <- provider.Event{Kind: provider.EventDone}
	}
	write := func(name, text string) error {
		return os.WriteFile(filepath.Join(req.Dir, name), []byte(text), 0o644)
	}
	go func() {
		defer close(ch)
		switch {
		case strings.Contains(prompt, "only report"):
			say("I read the install. Nothing needs a change.")
		case strings.Contains(prompt, "write the guide"):
			if err := write("guide.md", "# Guide\n"); err != nil {
				say(err.Error())
				return
			}
			say("The guide is written.")
		case strings.Contains(prompt, "commit it yourself"):
			_ = write("own.md", "mine\n")
			_ = exec.Command("git", "-C", req.Dir, "add", ".").Run()
			_ = exec.Command("git", "-C", req.Dir, "commit", "-qm", "My own commit").Run()
			say("I committed own.md.")
		case strings.Contains(prompt, "take your time"):
			select {
			case <-a.release:
				say("Done at last.")
			case <-ctx.Done():
			}
		case strings.Contains(prompt, "write a long report"):
			say("START\n" + strings.Repeat("a line of the report\n", 600) + "QUESTION: which database?\n" + strings.Repeat("another line\n", 600) + "END")
		case strings.Contains(prompt, "deploy it"):
			answer := make(chan bool, 1)
			ch <- provider.Event{Kind: provider.EventPermissionRequest, Perm: &provider.Permission{Tool: "Bash", Summary: `{"command":"make deploy"}`, Reply: func(ok bool) { answer <- ok }}}
			select {
			case ok := <-answer:
				say(fmt.Sprintf("Deploy allowed: %v.", ok))
			case <-ctx.Done():
			}
		default:
			say("ok")
		}
	}()
	return ch, nil
}

// stage is the app on a new repository.
type stage struct {
	*testing.T
	ta       *taskApp
	attached bool
	actor    *actor
	driver   provider.Driver // who plays; the actor unless a scene says so
	app      *App
	*tuitest.Terminal
	close func()
}

func (s *stage) git(args ...string) string {
	s.Helper()
	out, err := exec.Command("git", append([]string{"-C", s.ta.env.Cwd}, args...)...).CombinedOutput()
	if err != nil {
		s.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (s *stage) write(name, text string) {
	s.Helper()
	if err := os.WriteFile(filepath.Join(s.ta.env.Cwd, name), []byte(text), 0o644); err != nil {
		s.Fatal(err)
	}
}

// open starts moons and a terminal on Mission Control.
func (s *stage) open() {
	s.Helper()
	var out bytes.Buffer
	a := &App{Stdout: &out, Stderr: &out, Env: s.ta.env, Drivers: []provider.Driver{s.driver}}
	local, ok := a.localSession(slog.New(slog.DiscardHandler))
	if !ok {
		s.Fatal(out.String())
	}
	s.app = a
	ctx, cancel := context.WithCancel(context.Background())
	var sess session.Session = local
	s.close = func() { cancel(); local.Close() }
	if s.attached {
		srv := &session.Server{Sess: local, Log: slog.New(slog.DiscardHandler)}
		srv.Start(ctx)
		here, there := net.Pipe()
		go func() { _ = srv.Serve(ctx, there) }()
		rem, err := session.Dial(here, "test", "box")
		if err != nil {
			s.Fatal(err)
		}
		sess = rem
		s.close = func() { rem.Close(); cancel(); local.Close() }
	}
	s.Terminal = tuitest.New(s.T, sess.Moons(), tui.UIMission, session.Options(ctx, sess)...)
	s.Key(tea.KeyTab) // the main pane
}

// delegate starts a task from the chat, as a person does, and goes back to
// Mission.
func (s *stage) delegate(prompt string) string {
	s.Helper()
	known := map[string]bool{}
	list := s.app.tasksDir().List()
	for _, t := range list {
		known[t.ID] = true
	}
	s.Key('/')
	s.Type(`delegate @dev --prompt "` + prompt + `"`)
	id := ""
	s.Until("no task for "+prompt, func(string) bool {
		list := s.app.tasksDir().List()
		for _, t := range list {
			if !known[t.ID] {
				id = t.ID
			}
		}
		return id != ""
	})
	s.Shows(id + " · claude") // its own chat is open
	s.mission()
	return id
}

// mission goes back to the Mission view.
func (s *stage) mission() {
	s.Helper()
	s.Terminal.Model.Update(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
	s.Shows("MOONS · Mission")
}

// answer presses an answer in the panel and waits until it went through: the
// decision leaves the list at once, but its panel closes only after that.
func (s *stage) answer(label string) {
	s.Helper()
	s.Press(label)
	s.Shows("Next decision")
}

func (s *stage) status(id string) task.Status {
	s.Helper()
	t, err := s.app.tasksDir().Load(id)
	if err != nil {
		s.Fatal(err)
	}
	return t.Status
}

func rehearse(t *testing.T, scene func(s *stage)) {
	for _, where := range []string{"local", "attached"} {
		t.Run(where, func(t *testing.T) {
			ta := newTaskApp(t)
			put(t, filepath.Join(ta.env.Cwd, ".moons"), map[string]string{"moons/dev/moon.yaml": moonFile("dev", "sonnet") + "access: write\n"})
			s := &stage{T: t, ta: ta, attached: where == "attached", actor: &actor{release: make(chan struct{})}}
			s.driver = s.actor
			s.git("commit", "-qam", "no scripts")
			s.open()
			defer func() { s.close() }()
			scene(s)
		})
	}
}

// Station US-1: a task that only reported couldn't be approved, because the
// checkout had local changes. There is nothing to merge, so it can.
func TestRehearsalReportOnlyWithLocalChanges(t *testing.T) {
	rehearse(t, func(s *stage) {
		head := s.git("rev-parse", "HEAD")
		s.write("a.txt", "my local change\n")
		id := s.delegate("only report")
		s.Shows("Review task " + id)
		s.Open("Review task " + id)
		s.Shows("nothing is merged")
		s.answer("Approve")
		s.Shows("no decision listed")
		if s.status(id) != task.Approved || s.git("rev-parse", "HEAD") != head || s.git("status", "--porcelain", "a.txt") != "M a.txt" {
			s.Errorf("%s, %s, %q", s.status(id), s.git("rev-parse", "HEAD"), s.git("status", "--porcelain"))
		}
	})
}

// With a document to merge, the same local changes do block it: the panel says
// what blocks, and approving works once a person dealt with them.
func TestRehearsalDirtyCheckoutBlocksARealMerge(t *testing.T) {
	rehearse(t, func(s *stage) {
		head := s.git("rev-parse", "HEAD")
		s.write("a.txt", "my local change\n")
		id := s.delegate("write the guide")
		s.Shows("Review task " + id)
		s.Open("Review task " + id)
		s.Shows("Blocked:", "uncommitted changes", "Approve (blocked)")
		if s.git("rev-parse", "HEAD") != head {
			s.Fatal("merged while blocked")
		}
		s.git("commit", "-qam", "mine")
		s.Press("Check again")
		s.Hides("Approve (blocked)")
		s.Press("Next file")
		s.Shows("guide.md", "+# Guide")
		s.answer("Approve")
		s.Shows("no decision listed")
		if s.git("show", "HEAD:guide.md") != "# Guide" || s.git("show", "HEAD:a.txt") != "my local change" || s.status(id) != task.Approved {
			s.Errorf("%s %s", s.status(id), s.git("log", "--oneline"))
		}
	})
}

// The branch moves while the person reads: nothing is merged into what they
// didn't see, and the panel shows the new state.
func TestRehearsalTargetMoves(t *testing.T) {
	rehearse(t, func(s *stage) {
		id := s.delegate("write the guide")
		s.Shows("Review task " + id)
		s.Open("Review task " + id)
		s.Shows(s.git("rev-parse", "HEAD")[:7])
		s.Focus("Approve")
		s.write("a.txt", "somebody else\n")
		s.git("commit", "-qam", "somebody else")
		head := s.git("rev-parse", "HEAD")
		s.Key(tea.KeyEnter)
		s.Shows("didn't go through", "target_moved", head[:7])
		if s.git("rev-parse", "HEAD") != head || s.status(id) != task.Reported {
			s.Fatal("merged into a branch nobody reviewed")
		}
		s.answer("Approve")
		s.Shows("no decision listed")
		if s.git("rev-parse", "HEAD^1") != head {
			s.Error("not merged on top of the new commit")
		}
	})
}

// A worker that says nothing for a long time is working, not failed.
func TestRehearsalSilentWorker(t *testing.T) {
	rehearse(t, func(s *stage) {
		id := s.delegate("take your time")
		s.Shows("● working · " + id)
		if out := s.Screen(); strings.Contains(out, "failed") || !strings.Contains(out, "no decision listed") {
			s.Errorf("a quiet worker isn't a problem:\n%s", out)
		}
		s.Open(id)
		s.Shows("Activity: working, no output yet")
		s.Key(tea.KeyEscape)
		close(s.actor.release)
		s.Shows("Review task " + id)
	})
}

// A question in the middle of a long report can be found.
func TestRehearsalLongReport(t *testing.T) {
	rehearse(t, func(s *stage) {
		id := s.delegate("write a long report")
		s.Shows("Review task " + id)
		s.Open("report ready · " + id)
		s.Press("Full report")
		s.Shows("START")
		for range 200 {
			if strings.Contains(s.Screen(), "QUESTION: which database?") {
				break
			}
			s.Key(tea.KeyPgDown)
		}
		s.Shows("QUESTION: which database?")
		s.Key(tea.KeyEnd)
		s.Shows("END")
	})
}

// A person who stays in the task's chat sees that it waits, for a permission
// and for the review, and is one key from the answer.
func TestRehearsalStaysInTheChat(t *testing.T) {
	rehearse(t, func(s *stage) {
		s.Key('/')
		s.Type(`delegate @dev --prompt "deploy it"`)
		s.Shows("Your answer is needed", "Allow Bash?", "make deploy")
		s.Key(tea.KeyTab, 'n')
		s.Shows("Deploy allowed: false.", "Ready for your review", "Nothing is merged yet")
		s.mission()
		s.Key(tea.KeyEnter)
		s.Shows("Review task", "nothing is merged")
		s.answer("Approve")
		s.Shows("no decision listed")
	})
}

// Several decisions at once: the one that is opened is the one answered.
func TestRehearsalManyDecisions(t *testing.T) {
	rehearse(t, func(s *stage) {
		first := s.delegate("write the guide")
		s.Shows("Review task " + first)
		second := s.delegate("commit it yourself")
		s.Shows("Review task " + second)
		third := s.delegate("deploy it")
		s.Shows("[! 3 waiting for you]", "Allow Bash? · "+third)

		s.Open("Review task " + second)
		s.Shows("own.md")
		s.answer("Approve")
		s.Shows("[! 2 waiting for you]")
		if s.status(first) != task.Reported || s.status(second) != task.Approved || s.git("show", "HEAD:own.md") != "mine" {
			s.Fatalf("first %s, second %s", s.status(first), s.status(second))
		}
		s.Open("Allow Bash?")
		s.Shows("make deploy")
		s.answer("Deny")
		s.Shows("Review task " + third) // its turn went on and reported
		s.Open("report ready · " + third)
		s.Press("Full report")
		s.Shows("Deploy allowed: false.")
		s.Key(tea.KeyEscape, tea.KeyEscape)
		if s.status(first) != task.Reported {
			s.Error("another decision was answered")
		}
	})
}

// moons stops while a review waits: it still waits after a restart, and
// nothing was approved.
func TestRehearsalRestartKeepsTheDecision(t *testing.T) {
	rehearse(t, func(s *stage) {
		id := s.delegate("write the guide")
		s.Shows("Review task " + id)
		head := s.git("rev-parse", "HEAD")
		s.close()
		s.open()
		s.Shows("Review task " + id)
		if s.git("rev-parse", "HEAD") != head {
			s.Fatal("merged by the restart")
		}
		s.Open("Review task " + id)
		s.Shows("guide.md")
		s.answer("Approve")
		s.Shows("no decision listed")
		if log, _ := approve.Log(s.app.tasksDir().Dir); len(log) != 1 || log[0].By != approve.ByUser {
			s.Errorf("%+v", log)
		}
	})
}

// A paused moon says so and does nothing until a person resumes it.
func TestRehearsalPauseAndResume(t *testing.T) {
	rehearse(t, func(s *stage) {
		if s.attached {
			s.Key('/')
			s.Type("pause dev")
			s.Shows("roles aren't available in this session") // done on the server
			return
		}
		s.Key('/')
		s.Type("pause dev")
		s.Shows("dev is paused")
		s.mission()
		s.Key('f')
		s.Shows("paused")
		s.Key('m', '/')
		s.Type("resume dev")
		s.Shows("dev can go on")
		s.mission()
		s.Key('f')
		s.Hides("paused")
	})
}

// The project's cap is reached: the call after it is refused before the model,
// Mission says so, and only a person raises it.
func TestRehearsalBudget(t *testing.T) {
	rehearse(t, func(s *stage) {
		s.close()
		put(t, filepath.Join(s.ta.env.Cwd, ".moons"), map[string]string{"moons.yaml": "apiVersion: moons/v1\nbudget: {max_calls: 1}\n"})
		s.open()
		id := s.delegate("only report")
		s.Shows("Review task " + id)
		s.Key('c')
		s.Type("/reject " + id + " only report, shorter")
		s.mission()
		s.Shows("failed · " + id)
		s.Shows("limit reached", "1 of 1…")
		s.Key('/')
		s.Type("budget project raise 0 5")
		s.mission()
		s.Hides("limit reached")
	})
}

// A goal from the plan to the last merge, answered only in the panels. The end
// says the registered steps are done, and no more than that.
func TestRehearsalGoal(t *testing.T) {
	was := notifyPoll
	notifyPoll = 5 * time.Millisecond
	t.Cleanup(func() { notifyPoll = was })
	rehearse(t, func(s *stage) {
		s.close()
		put(t, filepath.Join(s.ta.env.Cwd, ".moons"), map[string]string{"moons/lead/moon.yaml": moonFile("lead", "sonnet") + "role: orchestrator\n"})
		s.git("add", ".")
		s.git("commit", "-qm", "lead")
		s.driver = &stepping{}
		s.open()
		s.Key('/')
		s.Type("goal --to lead add a login page")
		s.mission()
		s.Shows("Answer the plan of lead")
		s.Open("Answer the plan of lead")
		s.Shows("1. Write the page", "2. Test it")
		s.answer("Approve")
		s.Shows("Answer the next step of lead", "0 of 2 steps approved")
		s.Open("Answer the next step of lead")
		s.Shows("build login.html")
		s.answer("Approve")
		s.Shows("Review task ")
		s.Open("Review task ")
		s.answer("Approve")
		s.Shows("Answer the next step of lead", "1 of 2 steps approved")
		s.Open("Answer the next step of lead")
		s.Shows("test what the last step did")
		s.answer("Approve this and the rest")
		s.Shows("Review task ")
		s.Open("Review task ")
		s.answer("Approve")
		s.Shows("no decision listed", "✓ done · add a login page", "all registered")
	})
}

// The delivery audit's case: the last step is approved while a new one waits.
// The goal stays open, and the new step still starts or, once rejected, the
// goal closes.
func TestRehearsalGoalWaitsForANewStep(t *testing.T) {
	was := notifyPoll
	notifyPoll = 5 * time.Millisecond
	t.Cleanup(func() { notifyPoll = was })
	for _, yes := range []bool{true, false} {
		t.Run(map[bool]string{true: "approved", false: "rejected"}[yes], func(t *testing.T) {
			rehearse(t, func(s *stage) {
				s.close()
				put(t, filepath.Join(s.ta.env.Cwd, ".moons"), map[string]string{"moons/lead/moon.yaml": moonFile("lead", "sonnet") + "role: orchestrator\n"})
				s.git("add", ".")
				s.git("commit", "-qm", "lead")
				s.driver = &extending{}
				s.open()
				s.Key('/')
				s.Type("goal --to lead add a login page")
				s.mission()
				s.Shows("Answer the plan of lead")
				s.Open("Answer the plan of lead")
				s.answer("Approve")
				s.Shows("Answer the next step of lead")
				s.Open("Answer the next step of lead")
				s.Shows("build login.html")
				s.answer("Approve")
				s.Shows("Review task ", "Answer the next step of lead")
				s.Open("Review task ")
				s.answer("Approve")
				s.Shows("1 of 1 steps approved", "Answer the next step of lead")
				s.Open("Answer the next step of lead")
				s.Shows("add a test")
				if yes {
					s.answer("Approve")
					s.Shows("Review task ")
					s.Open("Review task ")
					s.answer("Approve")
				} else {
					s.Press("Reject")
					s.Type("not needed") // its Enter goes to Send
					s.Key(tea.KeyEnter)
				}
				s.Shows("no decision listed", "✓ done · add a login page", "all registered")
			})
		})
	}
}

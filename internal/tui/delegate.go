package tui

// US-38: /delegate starts a task, a new instance of a moon with its own
// chat, branch and worktree. The task's chat opens beside the moons.

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Delegator starts delegated tasks.
type Delegator interface {
	// Delegate starts a task of the moon named name on prompt. The task
	// runs the prompt as its first turn. note, when not empty, goes first
	// in the task's chat (for example: the moon can't change files).
	Delegate(ctx context.Context, name, prompt string) (task Moon, note string, err error)
}

// WithDelegate turns on /delegate.
func WithDelegate(d Delegator) Option { return func(m *Model) { m.tasks = d } }

// taskRun is a Moon that is a task: the sidebar shows its template.
type taskRun interface{ TaskOf() string }

func isTask(mo Moon) bool {
	_, ok := mo.(taskRun)
	return ok
}

// delegatedMsg ends a /delegate started in the background.
type delegatedMsg struct {
	task Moon
	note string
	from string // the chat /delegate was typed in
	err  error
}

func init() {
	registerCommand("delegate", "/delegate <@moon> --prompt <text>", func(m *Model, args []string) error {
		if m.tasks == nil {
			return i18n.New("/delegate works only in the app on this machine, not attached to a session")
		}
		name, prompt, ok := delegateArgs(args)
		if !ok {
			return usageErr(commands["delegate"])
		}
		if mo := m.byName(name); mo == nil || isTask(mo) {
			return i18n.Errorf("unknown_moon: there is no moon named %s", name)
		}
		from, d, ctx := m.currentName(), m.tasks, m.ctx
		m.note(from, roleNote, i18n.Sprintf("starting a task of %s…", name))
		// git makes the worktree: off the update loop.
		m.after = append(m.after, func() tea.Msg {
			t, note, err := d.Delegate(ctx, name, prompt)
			return delegatedMsg{task: t, note: note, from: from, err: err}
		})
		return nil
	})
}

// delegateArgs reads `@moon --prompt "…"`, or `@moon` and the prompt as
// the rest of the line.
func delegateArgs(args []string) (name, prompt string, ok bool) {
	if len(args) == 0 {
		return "", "", false
	}
	name = strings.TrimPrefix(args[0], "@")
	var rest []string
	for i := 1; i < len(args); i++ {
		if args[i] == "--prompt" && i+1 < len(args) && prompt == "" {
			prompt = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if prompt != "" && len(rest) > 0 {
		return "", "", false
	}
	if prompt == "" {
		prompt = strings.Join(rest, " ")
	}
	prompt = strings.TrimSpace(prompt)
	return name, prompt, name != "" && prompt != ""
}

// onDelegated opens the new task's chat, or says why it didn't start.
func (m *Model) onDelegated(msg delegatedMsg) tea.Cmd {
	if msg.err != nil {
		m.note(msg.from, roleError, msg.err.Error())
		return nil
	}
	name := msg.task.Name()
	m.moons = append(m.moons, msg.task)
	m.chats[name] = &chat{}
	if msg.note != "" {
		m.note(name, roleNote, msg.note)
	}
	m.note(msg.from, roleNote, i18n.Sprintf("task %s started; its chat is open", name))
	m.SelectMoon(name)
	return listen(msg.task)
}

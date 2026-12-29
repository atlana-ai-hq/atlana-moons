package tui

// US-12: the command palette. Typing "/" lists the slash commands, filtered
// as you type; a command picked with missing arguments asks for each one
// (moon and channel pickers, number and text inputs) instead of failing.

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// ArgKind is what a command argument holds.
type ArgKind int

const (
	ArgText    ArgKind = iota // free text, one argument (a topic)
	ArgNumber                 // a number, or a word the command accepts (/budget end)
	ArgMoon                   // one moon: "@name"
	ArgMoons                  // two or more moons: "@a @b"
	ArgChannel                // one channel: "#name"
)

// ArgSpec is one argument of a command. Optional ones are never prompted.
type ArgSpec struct {
	Name     string // i18n key shown when asking, e.g. "topic"
	Kind     ArgKind
	Optional bool
}

// commandInfo is a command's palette entry: a description (an i18n key) and
// its arguments in order. Every registered command has one (TestEveryCommandIsDescribed).
type commandInfo struct {
	desc string
	args []ArgSpec
}

var commandInfos = map[string]commandInfo{
	"channel":    {"open a channel", []ArgSpec{{"channel", ArgChannel, false}}},
	"invite":     {"add a moon to a channel", []ArgSpec{{"moon", ArgMoon, false}, {"channel", ArgChannel, false}}},
	"budget":     {"raise the token budget (or end the session at it); project for the project's budget", []ArgSpec{{"tokens, or end", ArgNumber, false}}},
	"group":      {"open a group discussion", []ArgSpec{{"topic", ArgText, false}, {"members", ArgMoons, false}}},
	"open-group": {"pick moons and a topic, then open a group", []ArgSpec{{"members", ArgMoons, false}, {"topic", ArgText, false}}},
	"close":      {"close the group", []ArgSpec{{"topic", ArgText, true}}},
	"extend":     {"let a group stopped at a limit continue", []ArgSpec{{"turns", ArgNumber, true}}},
	"resume":     {"resume a paused moon, or the group in a group view", []ArgSpec{{"moon", ArgMoon, true}}},
	"pause":      {"pause a moon", []ArgSpec{{"moon", ArgMoon, true}}},
	"alerts":     {"show the watcher's latest alerts", []ArgSpec{{"moon", ArgMoon, true}}},
	"summarize":  {"write or retry a closed group's decision summary", []ArgSpec{{"topic", ArgText, true}}},
	"new":        {"create a moon with a short wizard", nil},
	"usage":      {"show tokens used per moon, channel or group", []ArgSpec{{"moon, channel or group", ArgText, true}}},
	"delegate":   {"start a task on a new instance of a moon", []ArgSpec{{"moon", ArgMoon, false}, {"prompt", ArgText, false}}},
	"cancel":     {"cancel a task; its branch keeps the work", []ArgSpec{{"task", ArgText, true}}},
	"discard":    {"delete a cancelled task's branch, worktree and chat", []ArgSpec{{"task", ArgText, true}}},
}

func init() {
	registerCommand("open-group", "/open-group", func(m *Model, args []string) error {
		// The prompts give members first, then the topic; /group takes any order.
		return commands["group"].run(m, args)
	})
}

func required(name string) []ArgSpec {
	var out []ArgSpec
	for _, a := range commandInfos[name].args {
		if !a.Optional {
			out = append(out, a)
		}
	}
	return out
}

// palette is the "/" list; asking is the argument prompt in progress.
type palette struct {
	open      bool
	tasks     bool // it lists tasks, not commands
	sel       int
	dismissed string // the prompt text Esc closed the list on

	asking *argPrompt
}

// argPrompt collects a command's missing arguments one by one.
type argPrompt struct {
	cmd     string
	specs   []ArgSpec    // the command's required arguments, in order
	values  [][]string   // per spec: its tokens, given or answered
	rest    []string     // given arguments no spec took (flags, extras)
	at      int          // the spec being asked
	options []string     // picker choices for moon and channel kinds
	sel     int          // picker cursor
	picked  map[int]bool // ArgMoons: chosen options
	flag    string       // put before the answers when set: /goal's --to (US-52)
}

// paletteRows is how many commands the list shows at once.
const paletteRows = 6

// matches lists the commands whose name contains the filter's letters in
// order, prefix matches first, then by name.
func matches(filter string) []string {
	filter = strings.ToLower(filter)
	var pre, sub []string
	for name := range commands {
		switch {
		case strings.HasPrefix(name, filter):
			pre = append(pre, name)
		case subsequence(filter, name):
			sub = append(sub, name)
		}
	}
	sort.Strings(pre)
	sort.Strings(sub)
	return append(pre, sub...)
}

func subsequence(needle, s string) bool {
	i := 0
	for _, r := range s {
		if i < len(needle) && rune(needle[i]) == r {
			i++
		}
	}
	return i == len(needle)
}

// syncPalette opens the list while the prompt is a bare "/word" being typed,
// or the task ID of a command that takes one.
func (m *Model) syncPalette() {
	v := m.ta.Value()
	if list := m.taskChoices(v); len(list) > 0 && v != m.pal.dismissed {
		_, typed, _ := taskWord(v)
		switch {
		case typed == "":
			m.pal.sel = -1 // nothing is chosen until ↑, ↓ or a letter
		case !m.pal.open || !m.pal.tasks || m.pal.sel < 0:
			m.pal.sel = 0
		}
		m.pal.open, m.pal.tasks = true, true
		m.pal.sel = min(m.pal.sel, len(list)-1)
		return
	}
	m.pal.tasks = false
	m.pal.sel = max(m.pal.sel, 0)
	m.pal.open = strings.HasPrefix(v, "/") && !strings.ContainsAny(v, " \n") && v != m.pal.dismissed
	if !m.pal.open {
		m.pal.sel = 0
	}
	if n := len(matches(strings.TrimPrefix(v, "/"))); m.pal.sel >= n {
		m.pal.sel = max(n-1, 0)
	}
}

// paletteKey handles keys while the list or an argument prompt is shown.
func (m *Model) paletteKey(k string) (handled bool) {
	if m.pal.asking != nil {
		return m.askKey(k)
	}
	if !m.pal.open {
		return false
	}
	if m.pal.tasks {
		list := m.taskChoices(m.ta.Value())
		if len(list) == 0 { // the last one was answered elsewhere
			m.syncPalette()
			return false
		}
		m.pal.sel = min(m.pal.sel, len(list)-1)
		return m.taskListKey(k, list)
	}
	list := matches(strings.TrimPrefix(m.ta.Value(), "/"))
	switch k {
	case "up":
		m.pal.sel = max(m.pal.sel-1, 0)
	case "down":
		m.pal.sel = min(m.pal.sel+1, max(len(list)-1, 0))
	case "esc":
		m.pal.open, m.pal.dismissed = false, m.ta.Value()
	case "tab":
		if len(list) > 0 {
			m.fill(list[m.pal.sel])
		}
	case "enter":
		if len(list) == 0 {
			return false // runs as typed: "unknown command"
		}
		name := list[m.pal.sel]
		if _, exact := commands[strings.TrimPrefix(m.ta.Value(), "/")]; exact && m.pal.sel == 0 {
			m.pal.open = false
			return false // typed in full: send() runs it, asking for what is missing
		}
		switch {
		case len(required(name)) > 0:
			m.ta.Reset()
			m.pal.open = false
			m.startAsking(name, nil)
		case len(commandInfos[name].args) == 0:
			m.ta.SetValue("/" + name)
			m.pal.open = false
			return false // let send() run it
		default: // only optional arguments: type them
			m.fill(name)
		}
	default:
		return false
	}
	m.refresh()
	return true
}

func (m *Model) fill(name string) {
	m.ta.SetValue("/" + name + " ")
	m.ta.MoveToEnd()
	m.syncPalette() // a command that takes a task lists them
	m.refresh()
}

// takes reports whether a given argument fills a spec of this kind.
func takes(k ArgKind, a string) bool {
	switch k {
	case ArgMoon, ArgMoons:
		return strings.HasPrefix(a, "@")
	case ArgChannel:
		return strings.HasPrefix(a, "#")
	default:
		return !strings.HasPrefix(a, "@") && !strings.HasPrefix(a, "#") && !strings.HasPrefix(a, "--")
	}
}

// startAsking matches the given arguments to the command's required ones and
// asks for what is missing. It reports false when nothing is missing.
func (m *Model) startAsking(name string, args []string) bool {
	specs := required(name)
	if len(specs) == 0 {
		return false
	}
	p := &argPrompt{cmd: name, specs: specs, values: make([][]string, len(specs))}
	used := make([]bool, len(args))
	isFlagValue := func(i int) bool { return i > 0 && strings.HasPrefix(args[i-1], "--") }
	// A flag named after a text argument gives it: /delegate @a --prompt "…".
	for i := 0; i+1 < len(args); i++ {
		for s, spec := range specs {
			if spec.Kind == ArgText && args[i] == "--"+spec.Name && p.values[s] == nil {
				p.values[s] = []string{args[i+1]}
				used[i], used[i+1] = true, true
			}
		}
	}
	for s, spec := range specs {
		for i, a := range args {
			if used[i] || isFlagValue(i) || !takes(spec.Kind, a) {
				continue
			}
			if spec.Kind != ArgMoons && len(p.values[s]) == 1 {
				break
			}
			p.values[s] = append(p.values[s], a)
			used[i] = true
		}
	}
	for i, a := range args {
		if used[i] {
			continue
		}
		if !isFlagValue(i) && !strings.HasPrefix(a, "--") && !strings.HasPrefix(a, "#") {
			return false // an argument that fits nothing: run it as typed, so the usage shows
		}
		p.rest = append(p.rest, a)
	}
	p.at = -1
	if !m.nextQuestion(p) {
		return false // everything was given
	}
	m.pal.asking = p
	m.refresh()
	return true
}

func complete(s ArgSpec, v []string) bool {
	if s.Kind == ArgMoons {
		return len(v) >= 2
	}
	return len(v) >= 1
}

// nextQuestion moves to the next spec still missing, setting up its picker.
func (m *Model) nextQuestion(p *argPrompt) bool {
	for p.at++; p.at < len(p.specs); p.at++ {
		if complete(p.specs[p.at], p.values[p.at]) {
			continue
		}
		p.sel, p.options, p.picked = 0, nil, map[int]bool{}
		switch p.specs[p.at].Kind {
		case ArgMoon, ArgMoons:
			for _, mo := range m.moons {
				if !isTask(mo) { // a task isn't a moon commands work on
					p.options = append(p.options, "@"+mo.Name())
				}
			}
		case ArgChannel:
			for _, c := range m.channels {
				p.options = append(p.options, c.Name)
			}
		}
		m.ta.Reset()
		return true
	}
	return false
}

func (p *argPrompt) picker() bool {
	k := p.specs[p.at].Kind
	return k == ArgMoon || k == ArgMoons || k == ArgChannel
}

// askKey answers the current question: pickers move with ↑/↓, Space
// toggles a moon in a multi-select, Enter confirms, Esc cancels the command.
func (m *Model) askKey(k string) bool {
	p := m.pal.asking
	spec := p.specs[p.at]
	switch k {
	case "esc":
		m.pal.asking = nil
		m.ta.Reset()
		m.note(m.currentName(), roleNote, i18n.Sprintf("/%s cancelled", p.cmd))
		m.refresh()
		return true
	case "up", "down":
		if !p.picker() {
			return false
		}
		if k == "up" {
			p.sel = max(p.sel-1, 0)
		} else {
			p.sel = min(p.sel+1, max(len(p.options)-1, 0))
		}
	case "space":
		if spec.Kind != ArgMoons || len(p.options) == 0 {
			return p.picker() // pickers ignore typing
		}
		p.picked[p.sel] = !p.picked[p.sel]
	case "enter":
		if err := m.answerArg(p); err != nil {
			m.note(m.currentName(), roleError, err.Error())
			return true
		}
		if !m.nextQuestion(p) {
			m.pal.asking = nil
			m.runAsked(p)
		}
	default:
		return p.picker() // typing goes to the prompt only for text and numbers
	}
	m.refresh()
	return true
}

// answerArg stores the current question's answer, or says what is wrong.
func (m *Model) answerArg(p *argPrompt) error {
	spec := p.specs[p.at]
	switch spec.Kind {
	case ArgMoon, ArgChannel:
		if len(p.options) == 0 {
			return i18n.Errorf("there is no %s to pick", i18n.T(spec.Name))
		}
		p.values[p.at] = []string{p.options[p.sel]}
	case ArgMoons:
		var v []string
		for i, o := range p.options {
			if p.picked[i] {
				v = append(v, o)
			}
		}
		if len(v)+len(p.values[p.at]) < 2 {
			return i18n.New("pick at least two moons with Space")
		}
		p.values[p.at] = append(p.values[p.at], v...)
	default:
		v := strings.TrimSpace(m.ta.Value())
		if v == "" {
			return i18n.Errorf("type the %s", i18n.T(spec.Name))
		}
		p.values[p.at] = []string{v}
	}
	return nil
}

func (m *Model) runAsked(p *argPrompt) {
	var args []string
	if p.flag != "" {
		args = append(args, p.flag)
	}
	for _, v := range p.values {
		args = append(args, v...)
	}
	args = append(args, p.rest...)
	m.ta.Reset()
	if err := commands[p.cmd].run(m, args); err != nil {
		m.note(m.currentName(), roleError, err.Error())
	}
}

// paletteLines is the list or the question, drawn over the bottom of the
// chat; nil when neither is shown.
func (m *Model) paletteLines(w int) []string {
	if p := m.pal.asking; p != nil {
		return m.askLines(p, w)
	}
	if !m.pal.open {
		return nil
	}
	if m.pal.tasks {
		if list := m.taskChoices(m.ta.Value()); len(list) > 0 {
			return m.taskListLines(list, w)
		}
		return nil
	}
	list := matches(strings.TrimPrefix(m.ta.Value(), "/"))
	if len(list) == 0 {
		return []string{styleNote.Render(fit(i18n.T("no matching command"), w))}
	}
	start := max(0, min(m.pal.sel-paletteRows+1, len(list)-paletteRows))
	end := min(len(list), start+paletteRows)
	var out []string
	for i := start; i < end; i++ {
		name := list[i]
		line := fmt.Sprintf("%s  %s", commands[name].usage, i18n.T(commandInfos[name].desc))
		if i == m.pal.sel {
			out = append(out, styleApprove.Render(fit("› "+line, w)))
		} else {
			out = append(out, fit("  "+line, w))
		}
	}
	return append(out, styleNote.Render(fit(i18n.T("↑/↓ choose · Enter pick · Tab fill · Esc close"), w)))
}

func (m *Model) askLines(p *argPrompt, w int) []string {
	spec := p.specs[p.at]
	head := styleMoon.Render(fit(i18n.Sprintf("/%s · %s", p.cmd, i18n.T(spec.Name)), w))
	if !p.picker() {
		return []string{head, styleNote.Render(fit(i18n.T("type it below · Enter confirm · Esc cancel"), w))}
	}
	out := append([]string{head}, pickerRows(p.options, p.sel, spec.Kind == ArgMoons, p.picked, w)...)
	hint := i18n.T("↑/↓ choose · Enter confirm · Esc cancel")
	if spec.Kind == ArgMoons {
		hint = i18n.T("↑/↓ choose · Space pick · Enter confirm · Esc cancel")
	}
	return append(out, styleNote.Render(fit(hint, w)))
}

// pickerRows draws a picker: the cursor row highlighted, [x]/[ ] marks for a
// multi-select, scrolled to keep the cursor in view. The palette's argument
// prompts and the new-moon wizard (US-10) share it.
func pickerRows(options []string, sel int, multi bool, picked map[int]bool, w int) []string {
	var out []string
	start := max(0, min(sel-paletteRows+1, len(options)-paletteRows))
	for i := start; i < min(len(options), start+paletteRows); i++ {
		mark := "  "
		if multi {
			mark = "[ ] "
			if picked[i] {
				mark = "[x] "
			}
		}
		line := mark + cleanText(options[i])
		if i == sel {
			out = append(out, styleApprove.Render(fit("› "+line, w)))
		} else {
			out = append(out, fit("  "+line, w))
		}
	}
	return out
}

// overlay puts lines over the bottom of a block of text.
func overlay(view string, lines []string) string {
	if len(lines) == 0 {
		return view
	}
	rows := strings.Split(view, "\n")
	start := max(0, len(rows)-len(lines))
	for i, l := range lines {
		if start+i < len(rows) {
			rows[start+i] = l
		}
	}
	return strings.Join(rows, "\n")
}

// fit clips s to one row of w cells.
func fit(s string, w int) string { return ansi.Truncate(s, max(w-1, 1), "…") }

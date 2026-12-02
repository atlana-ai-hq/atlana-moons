package tui

import (
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

// Command is a parsed slash command: "/invite @moon-a #frontend" is
// {Name: "invite", Args: ["@moon-a", "#frontend"]}.
type Command struct {
	Name string
	Args []string
}

// ErrNotCommand means the line doesn't start with "/".
var ErrNotCommand = i18n.Sentinel("not a slash command")

// ParseCommand splits a prompt line into a command and its arguments.
// Arguments are separated by spaces; double quotes group words
// (`/group "refactor the UI" @a @b`) and \" is a literal quote.
func ParseCommand(line string) (Command, error) {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "/") {
		return Command{}, ErrNotCommand
	}
	var (
		args    []string
		cur     strings.Builder
		inQuote bool
		has     bool
	)
	rs := []rune(line[1:])
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case r == '\\' && inQuote && i+1 < len(rs) && rs[i+1] == '"':
			cur.WriteRune('"')
			i++
		case r == '"':
			inQuote, has = !inQuote, true
		case !inQuote && (r == ' ' || r == '\t' || r == '\n'):
			if has {
				args = append(args, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
			has = true
		}
	}
	if inQuote {
		return Command{}, i18n.New("unclosed quote in the command")
	}
	if has {
		args = append(args, cur.String())
	}
	if len(args) == 0 || args[0] == "" {
		return Command{}, i18n.New("empty command; try /channel #name or /invite @moon #channel")
	}
	return Command{Name: args[0], Args: args[1:]}, nil
}

// commandSpec is a registered slash command.
type commandSpec struct {
	usage string // e.g. "/channel <#name>"
	run   func(m *Model, args []string) error
}

var commands = map[string]commandSpec{}

// registerCommand adds a slash command. Each feature registers its own from
// an init func in its own file (US-6 /budget, US-8 /group, ...).
func registerCommand(name, usage string, run func(m *Model, args []string) error) {
	commands[name] = commandSpec{usage: usage, run: run}
}

func usageErr(c commandSpec) error {
	return i18n.Errorf("usage: %s", c.usage)
}

// runCommand parses and runs a slash command line.
func (m *Model) runCommand(line string) error {
	c, err := ParseCommand(line)
	if err != nil {
		return err
	}
	spec, ok := commands[c.Name]
	if !ok {
		return i18n.Errorf("unknown command /%s", c.Name)
	}
	return spec.run(m, c.Args)
}

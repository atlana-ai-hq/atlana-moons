package tui

import "github.com/atlana-ai-hq/atlana-moons/internal/i18n"

// US-16: /detach leaves an attached session; the server keeps running.
func init() {
	registerCommand("detach", "/detach", func(m *Model, args []string) error {
		if len(args) > 0 {
			return usageErr(commands["detach"])
		}
		if m.attached == "" {
			return i18n.New("this TUI isn't attached to a server; ctrl+c quits")
		}
		m.detaching = true
		return nil
	})
	commandInfos["detach"] = commandInfo{"leave the server running and close this terminal", nil}
}

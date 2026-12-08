package cli

import (
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
)

// memory: `moons memory [--root dir] [--json]` shows each moon's Basalto
// memory: mode, the scope it writes and reads, and how its model reads it:
// "tools" (the driver passes MCP), "recall" (chat-only: Moons adds recalled
// snippets to the system prompt) or "-" when memory is off.
func (a *App) memory(args []string) int {
	fs := flag.NewFlagSet("memory", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	root := fs.String("root", "", i18n.T("project moons folder (default ./.moons)"))
	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	dir := *root
	if dir != "" && !filepath.IsAbs(dir) {
		dir = filepath.Join(a.Env.Cwd, dir)
	}
	res, ok := a.load(a.roots(dir))
	if !ok {
		return ExitError
	}
	drivers := map[string]provider.Driver{}
	for _, d := range a.drivers() {
		drivers[d.Provider()+"/"+string(driverMode(d))] = d
	}
	type row struct {
		Name  string `json:"name"`
		Mode  string `json:"mode"`
		Write string `json:"write,omitempty"`
		Read  string `json:"read,omitempty"`
		Via   string `json:"via"`
	}
	rows := []row{}
	for _, l := range res.Moons {
		r := row{Name: l.Moon.Name, Mode: "off", Via: "-"}
		if l.Moon.Memory != nil && l.Moon.Memory.Mode != "" {
			r.Mode = l.Moon.Memory.Mode
		}
		if srv, on := l.Moon.MemoryServer(); on {
			for i := 0; i+1 < len(srv.Args); i++ {
				switch srv.Args[i] {
				case "--write":
					r.Write = srv.Args[i+1]
				case "--read":
					r.Read = srv.Args[i+1]
				}
			}
			r.Via = "recall"
			if d, ok := a.driverFor(drivers, l.Moon); ok && provider.PassesMCP(d) {
				r.Via = "tools"
			}
		}
		rows = append(rows, r)
	}
	if *asJSON {
		a.printJSON(rows)
		return ExitOK
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("no moons found (create .moons/moons/<name>/moon.yaml)"))
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("MOON\tMEMORY\tWRITES\tREADS\tVIA"))
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", r.Name, r.Mode, dash(r.Write), dash(strings.ReplaceAll(r.Read, ",", ", ")), r.Via)
	}
	tw.Flush()
	return ExitOK
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

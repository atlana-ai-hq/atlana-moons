package cli

import (
	"flag"
	"fmt"
	"path/filepath"
	"text/tabwriter"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/usage"
)

// usageReport is `moons usage` (US-13): tokens per moon, channel or group,
// read from the project and global state folders.
func (a *App) usageReport(args []string) int {
	fs := flag.NewFlagSet("usage", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	sinceArg := fs.String("since", "", i18n.T("only usage since a duration (7d, 12h) or a date (2026-11-30)"))
	byArg := fs.String("by", "moon", i18n.T("group rows by moon, channel, group or model"))
	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	by := usage.By(*byArg)
	if by != usage.ByMoon && by != usage.ByChannel && by != usage.ByGroup && by != usage.ByModel {
		a.errorf(i18n.Sprintf("--by must be moon, channel, group or model, not %q", *byArg))
		return ExitInvalid
	}
	since, ok := usage.ParseSince(*sinceArg, time.Now())
	if !ok {
		a.errorf(i18n.Sprintf("--since must be a duration like 7d or 12h, or a date like 2026-11-30, not %q", *sinceArg))
		return ExitInvalid
	}
	rows, err := usage.Report(a.usageDirs(), by, since)
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	if *asJSON {
		a.printJSON(rows)
		return ExitOK
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("no token usage recorded yet"))
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, usageHeader(by))
	var total usage.Row
	total.CostKnown = true
	for _, r := range rows {
		name := cell(r.Name)
		if r.Label != "" {
			name = cell(r.Label) + " (" + cell(r.Name) + ")"
		}
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\n", name, r.In, r.Cached, r.Out, r.Tokens(), cost(r))
		total.In += r.In
		total.Cached += r.Cached
		total.Out += r.Out
		total.CostUSD += r.CostUSD
		total.CostKnown = total.CostKnown && r.CostKnown
	}
	if len(rows) > 1 {
		fmt.Fprintf(tw, "%s\t%d\t%d\t%d\t%d\t%s\n", i18n.T("total"), total.In, total.Cached, total.Out, total.Tokens(), cost(total))
	}
	tw.Flush()
	fmt.Fprintln(a.Stdout, i18n.T("CACHED is the part of IN the provider read from its cache."))
	if by == usage.ByMoon {
		fmt.Fprintln(a.Stdout, i18n.T("A moon's row includes its tasks, group turns and channel summary refreshes. Tasks on a remote worker and tasks whose folders were removed aren't counted."))
	}
	return ExitOK
}

// usageHeader is the table header for a grouping.
func usageHeader(by usage.By) string {
	switch by {
	case usage.ByChannel:
		return i18n.T("CHANNEL\tIN\tCACHED\tOUT\tTOKENS\tCOST")
	case usage.ByGroup:
		return i18n.T("GROUP\tIN\tCACHED\tOUT\tTOKENS\tCOST")
	case usage.ByModel:
		return i18n.T("MOON · MODEL\tIN\tCACHED\tOUT\tTOKENS\tCOST")
	default:
		return i18n.T("MOON\tIN\tCACHED\tOUT\tTOKENS\tCOST")
	}
}

func cost(r usage.Row) string {
	if !r.CostKnown {
		return "—"
	}
	return fmt.Sprintf("$%.4f", r.CostUSD)
}

// usageDirs are the state folders: the project's and the global one.
func (a *App) usageDirs() []string {
	dirs := []string{filepath.Join(a.Env.Cwd, ".moons", "state")}
	if a.Env.DataDir != "" {
		dirs = append(dirs, a.Env.DataDir)
	}
	return dirs
}

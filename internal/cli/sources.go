package cli

import (
	"context"
	"flag"
	"fmt"
	"path/filepath"
	"strings"
	"text/tabwriter"

	"github.com/atlana-ai-hq/atlana-moons/internal/constellations"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/scripts"
	"github.com/atlana-ai-hq/atlana-moons/internal/sources"
)

// sourceRoot is where `moons add` installs: ./.moons, or the global root.
func (a *App) sourceRoot(global bool) string {
	if global {
		return a.Env.GlobalDir
	}
	return filepath.Join(a.Env.Cwd, ".moons")
}

func (a *App) fetcher() *sources.Fetcher {
	f := &sources.Fetcher{}
	if a.Env.Sources != nil {
		c := *a.Env.Sources
		f = &c
	}
	if f.Client == nil {
		f.Client = a.Env.HTTP
	}
	if a.Env.Getenv != nil && f.Token == "" {
		f.Token = a.Env.Getenv("GITHUB_TOKEN") // used for the download only, never written
	}
	return f
}

// atlanaValidate runs `station validate <dir>` when Station is installed; it
// reports false when it couldn't run.
func (a *App) atlanaValidate(dir string) (bool, error) {
	if a.Env.LookPath == nil || a.Env.Run == nil {
		return false, nil
	}
	if _, err := a.Env.LookPath("station"); err != nil {
		return false, nil
	}
	out, err := a.Env.Run(context.Background(), "station", "validate", dir)
	if err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return true, fmt.Errorf("%s", msg)
	}
	return true, nil
}

// add is `moons add <source> [--to moon] [--global] [--force]` (US-11).
func (a *App) add(args []string) int {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	to := fs.String("to", "", i18n.T("install a pack into this moon"))
	global := fs.Bool("global", false, i18n.T("install into the global folder instead of ./.moons"))
	force := fs.Bool("force", false, i18n.T("replace what is already installed"))
	yes := fs.Bool("yes", false, i18n.T("install a Constellations entry without asking"))
	refresh := fs.Bool("refresh", false, i18n.T("download the Constellations catalogue again"))
	role := fs.String("role", "", i18n.T("set this role in the installed moon: worker, orchestrator or watcher"))
	src, rest := splitFirst(args)
	if err := fs.Parse(rest); err != nil || src == "" || fs.NArg() > 0 {
		a.errorf(i18n.T("usage: moons add <source|name> [--to moon] [--global] [--force] [--yes]"))
		return ExitInvalid
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	// A plain name is looked up in Constellations (US-17).
	var entry *constellations.Found
	var catRef *sources.Ref
	if constellations.IsName(src) {
		cats, ok := a.catalogues(res.Settings.Constellations, *refresh)
		if !ok {
			return ExitError
		}
		e, err := constellations.Lookup(cats, src)
		if err != nil {
			a.errorf(err.Error())
			return ExitInvalid
		}
		switch {
		case e.Kind == constellations.KindPack && *to == "":
			a.errorf(i18n.Sprintf("%s is a pack: add it to a moon with `moons add %s --to <moon>`", e.Name, e.Name))
			return ExitInvalid
		case e.Kind == constellations.KindMoon && *to != "":
			a.errorf(i18n.Sprintf("%s is a moon, not a pack: leave out --to", e.Name))
			return ExitInvalid
		}
		r, err := e.Ref(e.Catalogue, e.Commit)
		if err != nil {
			a.errorf(err.Error())
			return ExitInvalid
		}
		entry, catRef = &e, &r
	}
	var ref sources.Ref
	if catRef != nil {
		ref = *catRef
	} else {
		r, err := sources.Parse(src)
		if err != nil {
			a.errorf(err.Error())
			return ExitInvalid
		}
		ref = r
	}
	switch moonspec.Role(*role) {
	case "", moonspec.RoleWorker, moonspec.RoleOrchestrator, moonspec.RoleWatcher:
	default:
		a.errorf(i18n.Sprintf("%s: --role is worker, orchestrator or watcher", moonspec.CodeInvalidRole))
		return ExitInvalid
	}
	if *role != "" && *to != "" {
		a.errorf(i18n.T("--role is for moons; a pack takes the role of the moon it is added to"))
		return ExitInvalid
	}
	var declared []string
	for _, c := range res.Settings.Channels {
		declared = append(declared, c.Name)
	}
	root := a.sourceRoot(*global)
	var target moonspec.Loaded
	if *to != "" {
		l, found := res.Find(*to)
		if !found {
			a.errorf(i18n.Sprintf("there is no moon %q (see `moons ls`)", *to))
			return ExitInvalid
		}
		target = l
		root = filepath.Dir(filepath.Dir(l.Dir)) // <root>/moons/<name>
	}

	fmt.Fprintln(a.Stderr, i18n.Sprintf("downloading %s…", ref.String()))
	f, err := a.fetcher().Fetch(context.Background(), ref)
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	defer f.Cleanup()
	short := f.Commit[:12]
	// US-19: show the MCP commands it would let a moon start.
	if cmds := sources.MCPCommands(f, *to != ""); len(cmds) > 0 {
		fmt.Fprintln(a.Stderr, i18n.T("It declares these MCP server commands (each asks before it first starts):"))
		for _, c := range cmds {
			fmt.Fprintln(a.Stderr, "  "+cell(c))
		}
	}
	kind := ""
	if entry != nil {
		kind = cell(entry.Kind)
	}
	if *to == "" { // US-32: say what each moon may do before it is installed
		if *role != "" {
			if err := sources.SetRole(f, moonspec.Role(*role)); err != nil {
				a.errorf(err.Error())
				return ExitInvalid
			}
		}
		kind = a.showRoles(sources.MoonRoles(f), kind)
	}
	if entry != nil {
		f.Constellation, f.Catalogue = entry.Name, entry.Catalogue
		if !*yes && !a.confirm(i18n.Sprintf("Install %s (%s) by %s from %s at %s, listed in %s? Its content is untrusted; its scripts and MCP servers will ask before they run. [y/N] ", cell(entry.Name), kind, cell(orUnknown(entry.Author)), ref.String(), short, cell(entry.Label()))) {
			fmt.Fprintln(a.Stdout, i18n.T("Nothing was installed."))
			return ExitOK
		}
	}

	if *to == "" {
		names, err := sources.InstallMoons(f, root, declared, *force)
		if err != nil {
			a.errorf(err.Error())
			if sources.IsInstalled(err) {
				return ExitInvalid
			}
			return ExitError
		}
		for _, n := range names {
			a.clearApprovals(n)
			fmt.Fprintln(a.Stdout, i18n.Sprintf("installed %s from %s at %s", n, ref.String(), short))
		}
		fmt.Fprintln(a.Stdout, i18n.T("Its scripts and MCP servers run only after you approve them, the first time they're used (and again when they change)."))
		return ExitOK
	}

	ran := false
	pack, err := sources.InstallPack(f, root, target.Moon.Name, target.Dir, func(dir string) error {
		var err error
		ran, err = a.atlanaValidate(dir)
		return err
	}, *force)
	if err != nil {
		a.errorf(err.Error())
		if sources.IsInstalled(err) {
			return ExitInvalid
		}
		return ExitError
	}
	a.clearApprovals(target.Moon.Name)
	if !ran {
		fmt.Fprintln(a.Stderr, i18n.T("Station isn't installed, so `station validate` was skipped; its skills and mcp.json were still checked"))
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("installed pack %s into %s from %s at %s", pack, target.Moon.Name, ref.String(), short))
	fmt.Fprintln(a.Stdout, i18n.Sprintf("Nothing in it is used until moon.yaml lists it: skills as packs/%s/skills/<name>, MCP servers with `pack: %s`.", pack, pack))
	return ExitOK
}

// clearApprovals forgets a moon's script, MCP and endpoint approvals after it was installed,
// reinstalled or changed, so every script and MCP server asks again (US-19).
func (a *App) clearApprovals(moon string) {
	if err := scripts.ClearApprovals(a.Env.DataDir, moon); err != nil {
		fmt.Fprintln(a.Stderr, i18n.Sprintf("couldn't clear the approvals of %s: %v", moon, err))
	}
}

// splitFirst takes the first argument that isn't a flag, so the source can
// come before or after the flags.
func splitFirst(args []string) (string, []string) {
	for i, a := range args {
		if !strings.HasPrefix(a, "-") && (i == 0 || !needsValue(args[i-1])) {
			return a, append(append([]string{}, args[:i]...), args[i+1:]...)
		}
	}
	return "", args
}

func needsValue(flag string) bool {
	f := strings.TrimLeft(flag, "-")
	return (f == "to" || f == "from" || f == "pack" || f == "root" || f == "stream" || f == "ui" || f == "commit") && !strings.Contains(flag, "=")
}

// remove is `moons remove <moon>` or `moons remove --pack <pack> --from <moon>`.
func (a *App) remove(args []string) int {
	fs := flag.NewFlagSet("remove", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	pack := fs.String("pack", "", i18n.T("the pack to remove"))
	from := fs.String("from", "", i18n.T("the moon to remove the pack from"))
	global := fs.Bool("global", false, i18n.T("remove from the global folder instead of ./.moons"))
	name, rest := splitFirst(args)
	if err := fs.Parse(rest); err != nil || fs.NArg() > 0 || (*pack == "") == (name == "") || (*pack != "" && *from == "") {
		a.errorf(i18n.T("usage: moons remove <moon> | moons remove --pack <pack> --from <moon>"))
		return ExitInvalid
	}
	if *pack == "" {
		if err := sources.RemoveMoon(a.sourceRoot(*global), name); err != nil {
			a.errorf(err.Error())
			return ExitError
		}
		a.clearApprovals(name)
		fmt.Fprintln(a.Stdout, i18n.Sprintf("removed %s", name))
		return ExitOK
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	l, found := res.Find(*from)
	if !found {
		a.errorf(i18n.Sprintf("there is no moon %q (see `moons ls`)", *from))
		return ExitInvalid
	}
	if err := sources.RemovePack(filepath.Dir(filepath.Dir(l.Dir)), l.Moon.Name, l.Dir, *pack); err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	a.clearApprovals(l.Moon.Name)
	fmt.Fprintln(a.Stdout, i18n.Sprintf("removed pack %s from %s", *pack, *from))
	return ExitOK
}

// lsSources is `moons ls --sources`: what moons.lock pinned, in both roots.
func (a *App) lsSources(asJSON bool) int {
	type row struct {
		Root string `json:"root"`
		sources.Entry
	}
	rows := []row{}
	for _, r := range []string{a.Env.GlobalDir, filepath.Join(a.Env.Cwd, ".moons")} {
		if r == "" {
			continue
		}
		lock, err := sources.LoadLock(r)
		if err != nil {
			a.errorf(err.Error())
			return ExitError
		}
		for _, e := range lock.Sources {
			rows = append(rows, row{r, e})
		}
	}
	if asJSON {
		a.printJSON(rows)
		return ExitOK
	}
	if len(rows) == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("nothing installed with `moons add`"))
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("SOURCE\tCOMMIT\tINSTALLED"))
	for _, r := range rows {
		what := strings.Join(r.Moons, ", ")
		if r.Pack != "" {
			what = i18n.Sprintf("pack %s → %s", r.Pack, r.Into)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\n", r.Source, r.Commit[:min(12, len(r.Commit))], what)
	}
	tw.Flush()
	return ExitOK
}

// showRoles tells the role of each moon about to be installed, warning about
// one that sets none, and returns kind with the role when there is one moon.
func (a *App) showRoles(roles []sources.MoonRole, kind string) string {
	for _, r := range roles {
		if r.Role == "" {
			fmt.Fprintln(a.Stderr, i18n.Sprintf("%s sets no role, so nothing limits what it can do; add --role to set one", cell(r.Name)))
		}
		if r.Access != "" { // US-37: what it may change, before it is installed
			fmt.Fprintln(a.Stderr, i18n.Sprintf("%s: access %s (it may use the provider's file and shell tools)", cell(r.Name), cell(r.Access)))
		}
	}
	if len(roles) == 1 && roles[0].Role != "" {
		return i18n.Sprintf("%s, role %s", kind, cell(roles[0].Role))
	}
	if len(roles) > 1 {
		for _, r := range roles {
			if r.Role != "" {
				fmt.Fprintln(a.Stderr, i18n.Sprintf("%s: role %s", cell(r.Name), cell(r.Role)))
			}
		}
	}
	return kind
}

package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"path/filepath"
	"text/tabwriter"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// roots returns the global root then the project root, so the project wins.
func (a *App) roots(projectDir string) []moonspec.Root {
	if projectDir == "" {
		projectDir = filepath.Join(a.Env.Cwd, ".moons")
	}
	var r []moonspec.Root
	if a.Env.GlobalDir != "" {
		r = append(r, moonspec.Root{Dir: a.Env.GlobalDir, Source: moonspec.SourceGlobal})
	}
	return append(r, moonspec.Root{Dir: projectDir, Source: moonspec.SourceProject})
}

func (a *App) load(roots []moonspec.Root) (*moonspec.Result, bool) {
	res, err := moonspec.Load(roots)
	if err != nil {
		a.errorf(err.Error())
		return nil, false
	}
	return res, true
}

func (a *App) printJSON(v any) {
	enc := json.NewEncoder(a.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

// validate checks a root given on the command line, or the global and project roots.
func (a *App) validate(args []string) int {
	fs := flag.NewFlagSet("validate", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	roots := a.roots("")
	if fs.NArg() > 0 {
		dir := fs.Arg(0)
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(a.Env.Cwd, dir)
		}
		roots = []moonspec.Root{{Dir: dir, Source: moonspec.SourcePath}}
	}
	res, ok := a.load(roots)
	if !ok {
		return ExitError
	}
	if *asJSON {
		a.printJSON(map[string]any{"ok": res.OK(), "moons": names(res), "roles": roles(res), "issues": orEmpty(res.Issues)})
	} else {
		for _, is := range res.Issues {
			fmt.Fprintln(a.Stdout, is.String())
		}
		if res.OK() {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("ok: %d moon(s) valid", len(res.Moons)))
			for _, m := range res.Moons {
				fmt.Fprintf(a.Stdout, "  %s (%s, %s, %s)\n", m.Moon.Name, m.Moon.EffectiveRole(), m.Moon.Provider, i18n.T(string(m.Source)))
			}
		} else {
			fmt.Fprintln(a.Stdout, i18n.Sprintf("%d error(s)", len(res.Issues)))
		}
	}
	if !res.OK() {
		return ExitInvalid
	}
	return ExitOK
}

func names(res *moonspec.Result) []string {
	out := []string{}
	for _, m := range res.Moons {
		out = append(out, m.Moon.Name)
	}
	return out
}

// roles maps each moon's name to its role.
func roles(res *moonspec.Result) map[string]moonspec.Role {
	out := map[string]moonspec.Role{}
	for _, m := range res.Moons {
		out[m.Moon.Name] = m.Moon.EffectiveRole()
	}
	return out
}

func orEmpty(is []moonspec.Issue) []moonspec.Issue {
	if is == nil {
		return []moonspec.Issue{}
	}
	return is
}

// ls lists the moons with their source, provider and status.
func (a *App) ls(args []string) int {
	fs := flag.NewFlagSet("ls", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	root := fs.String("root", "", i18n.T("project moons folder (default ./.moons)"))
	withSources := fs.Bool("sources", false, i18n.T("list what `moons add` installed and pinned"))
	if err := fs.Parse(args); err != nil {
		return ExitInvalid
	}
	if *withSources {
		return a.lsSources(*asJSON)
	}
	dir := *root
	if dir != "" && !filepath.IsAbs(dir) {
		dir = filepath.Join(a.Env.Cwd, dir)
	}
	res, ok := a.load(a.roots(dir))
	if !ok {
		return ExitError
	}
	type row struct {
		Name      string `json:"name"`
		Source    string `json:"source"`
		Role      string `json:"role"`
		Enforced  bool   `json:"role_enforced"`
		Access    string `json:"access"` // "" when unset (US-37)
		Provider  string `json:"provider"`
		Status    string `json:"status"`
		Dir       string `json:"dir"`
		Overrides string `json:"overrides,omitempty"`
	}
	rows := []row{}
	for _, m := range res.Moons {
		st := "valid"
		if !m.Valid {
			st = "invalid"
		}
		rows = append(rows, row{m.Moon.Name, string(m.Source), string(m.Moon.EffectiveRole()), m.Moon.RoleEnforced(), m.Moon.Access, m.Moon.Provider, st, m.Dir, m.Overrides})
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
	fmt.Fprintln(tw, i18n.T("NAME\tSOURCE\tROLE\tACCESS\tPROVIDER\tSTATUS"))
	unset := false
	for _, r := range rows {
		src := i18n.T(r.Source)
		if r.Overrides != "" {
			src = i18n.Sprintf("%s (overrides global)", src)
		}
		role := r.Role
		if !r.Enforced {
			role = i18n.Sprintf("%s (not enforced)", role)
		}
		access := r.Access
		if access == "" {
			access, unset = "-", true
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", r.Name, src, role, access, r.Provider, i18n.T(r.Status))
	}
	tw.Flush()
	if unset {
		fmt.Fprintln(a.Stdout, i18n.T("ACCESS -: set access: to let it change files (read, ask or write)"))
	}
	if !res.OK() {
		fmt.Fprintln(a.Stdout, i18n.T("some moons are invalid; run `moons validate` for details"))
	}
	return ExitOK
}

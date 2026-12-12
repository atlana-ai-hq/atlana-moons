package cli

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/constellations"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/termtext"
)

// Constellations (US-17): the shared catalogue of moons and packs.

// loader reads one catalogue, with its own cache file.
func (a *App) loader(source string) *constellations.Loader {
	l := &constellations.Loader{Fetcher: a.fetcher()}
	if a.Env.DataDir != "" {
		sum := sha256.Sum256([]byte(source))
		l.Cache = filepath.Join(a.Env.DataDir, "cache", "constellations-"+hex.EncodeToString(sum[:])[:12]+".json")
	}
	return l
}

// catalogues loads every catalogue in moons.yaml (the public one when none
// is listed), saying when one came from an old cache. One failing catalogue
// stops the command: results from the others alone could install the wrong
// entry of the same name.
func (a *App) catalogues(list moonspec.Catalogues, refresh bool) ([]constellations.Loaded, bool) {
	if len(list) == 0 {
		list = moonspec.Catalogues{constellations.Default}
	}
	var out []constellations.Loaded
	for _, src := range list {
		c, err := a.loader(src).Load(context.Background(), src, refresh)
		if err != nil {
			a.errorf(i18n.Sprintf("can't read Constellations: %v", err))
			return nil, false
		}
		if c.Stale {
			fmt.Fprintln(a.Stderr, i18n.Sprintf("offline: using %s from %s ago", constellations.Label(src), time.Since(c.Fetched).Round(time.Minute)))
		}
		out = append(out, c)
	}
	return out, true
}

// confirm asks a yes/no question on stdin; anything but y is no.
func (a *App) confirm(q string) bool {
	fmt.Fprint(a.Stderr, q)
	if a.Stdin == nil {
		fmt.Fprintln(a.Stderr)
		return false
	}
	line, _ := bufio.NewReader(a.Stdin).ReadString('\n')
	ans := strings.ToLower(strings.TrimSpace(line))
	return ans == "y" || ans == "yes" || ans == "s" || ans == "sim"
}

// orDash is s, or "-" when it is empty.
func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func orUnknown(s string) string {
	if s == "" {
		return i18n.T("an unknown author")
	}
	return s
}

// search is `moons search <words> [--kind moon|pack] [--json] [--refresh]`.
func (a *App) search(args []string) int {
	fs := flag.NewFlagSet("search", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	kind := fs.String("kind", "", i18n.T("only moons or only packs"))
	asJSON := fs.Bool("json", false, i18n.T("print JSON"))
	refresh := fs.Bool("refresh", false, i18n.T("download the Constellations catalogue again"))
	var words []string
	var flags []string
	for _, x := range args { // words and flags in any order
		if strings.HasPrefix(x, "-") || (len(flags) > 0 && flags[len(flags)-1] == "--kind") {
			flags = append(flags, x)
		} else {
			words = append(words, x)
		}
	}
	if err := fs.Parse(flags); err != nil || fs.NArg() > 0 || (*kind != "" && *kind != constellations.KindMoon && *kind != constellations.KindPack) {
		a.errorf(i18n.T("usage: moons search [words] [--kind moon|pack] [--json] [--refresh]"))
		return ExitInvalid
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	cats, ok := a.catalogues(res.Settings.Constellations, *refresh)
	if !ok {
		return ExitError
	}
	found := constellations.SearchAll(cats, words, *kind)
	if *asJSON {
		type row struct {
			constellations.Entry
			Catalogue string `json:"catalogue"`
		}
		rows := []row{}
		for _, f := range found {
			rows = append(rows, row{f.Entry, f.Catalogue})
		}
		a.printJSON(rows)
		return ExitOK
	}
	if len(found) == 0 {
		fmt.Fprintln(a.Stdout, i18n.T("nothing in Constellations matches"))
		return ExitOK
	}
	tw := tabwriter.NewWriter(a.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("NAME\tKIND\tROLE\tDESCRIPTION\tTAGS\tCATALOGUE"))
	for _, f := range found {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\n", cell(f.Name), cell(f.Kind), cell(orDash(f.Role)), cell(f.Description), cell(strings.Join(f.Tags, ",")), cell(f.Label()))
	}
	tw.Flush()
	fmt.Fprintln(a.Stdout, i18n.T("Install one with `moons add <name>` (packs: `moons add <name> --to <moon>`; a name in several catalogues: owner/repo/name)."))
	return ExitOK
}

// publish is `moons publish <moon> --source github:… [--tags a,b] [--author x]`:
// it validates the moon and prints the constellations.json entry to submit.
// Nothing is sent anywhere.
func (a *App) publish(args []string) int {
	fs := flag.NewFlagSet("publish", flag.ContinueOnError)
	fs.SetOutput(a.Stderr)
	source := fs.String("source", "", i18n.T("where others download it: github:owner/repo//path@ref"))
	tags := fs.String("tags", "", i18n.T("comma-separated tags"))
	author := fs.String("author", "", i18n.T("the author to show"))
	into := fs.String("into", "", i18n.T("a catalogue checkout: copy the moon into its moons/ folder and add the entry"))
	allowSecrets := fs.Bool("allow-secret-files", false, i18n.T("with --into: copy files that look like secrets (.env, keys, credentials) too"))
	name, rest := splitFirst(args)
	if err := fs.Parse(rest); err != nil || name == "" || fs.NArg() > 0 || (*source == "") == (*into == "") {
		a.errorf(i18n.T("usage: moons publish <moon> (--source github:owner/repo//path@ref | --into <catalogue checkout>) [--tags a,b] [--author name]"))
		return ExitInvalid
	}
	res, ok := a.load(a.roots(""))
	if !ok {
		return ExitError
	}
	l, found := res.Find(name)
	if !found {
		a.errorf(i18n.Sprintf("there is no moon %q (see `moons ls`)", name))
		return ExitInvalid
	}
	var declared []string
	for _, c := range res.Settings.Channels {
		declared = append(declared, c.Name)
	}
	if _, issues := moonspec.CheckDir(l.Dir, declared); len(issues) > 0 {
		for _, is := range issues {
			fmt.Fprintln(a.Stderr, is.String())
		}
		a.errorf(i18n.Sprintf("%s doesn't validate; fix it before publishing", name))
		return ExitInvalid
	}
	src := *source
	if *into != "" {
		src = "./moons/" + l.Moon.Name
	}
	e := constellations.Entry{Name: l.Moon.Name, Kind: constellations.KindMoon, Source: src, Description: l.Moon.Goals.Purpose, Author: *author}
	if *tags != "" {
		for _, t := range strings.Split(*tags, ",") {
			e.Tags = append(e.Tags, strings.TrimSpace(t))
		}
	}
	if _, problems := constellations.Parse(mustJSON(constellations.Catalogue{V: 1, Entries: []constellations.Entry{e}})); len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(a.Stderr, p)
		}
		a.errorf(i18n.T("the entry isn't valid for Constellations"))
		return ExitInvalid
	}
	if *into != "" {
		if err := publishInto(*into, l.Dir, e, *allowSecrets); err != nil {
			a.errorf(err.Error())
			return ExitError
		}
		fmt.Fprintln(a.Stdout, i18n.Sprintf("copied %s into %s and listed it in %s; commit it and open a pull request. Nothing was pushed.", e.Name, filepath.Join(*into, "moons", e.Name), constellations.File))
		return ExitOK
	}
	a.printJSON(e)
	fmt.Fprintln(a.Stderr, i18n.Sprintf("Add this entry to %s in %s with a pull request. Nothing was sent.", constellations.File, constellations.Default))
	return ExitOK
}

// publishInto copies a moon folder into <checkout>/moons/<name> (replacing
// an older copy) and adds or updates its entry in the checkout's
// constellations.json. Only regular files with a single link are copied;
// files that look like secrets stop the copy unless allowSecrets is set.
// The copy is staged in a fresh temp folder and renamed into place.
func publishInto(checkout, moonDir string, e constellations.Entry, allowSecrets bool) error {
	file := filepath.Join(checkout, constellations.File)
	parent := filepath.Join(checkout, "moons")
	// A link at either path would send the copy or the catalogue outside
	// the checkout.
	if err := realOrMissing(file, false); err != nil {
		return err
	}
	if err := realOrMissing(parent, true); err != nil {
		return err
	}
	cat := constellations.Catalogue{V: 1, Entries: []constellations.Entry{}}
	if b, err := os.ReadFile(file); err == nil {
		c, problems := constellations.Parse(b)
		if len(problems) > 0 {
			return i18n.Errorf("%s is invalid: %s", file, strings.Join(problems, "; "))
		}
		cat = c
	} else if !os.IsNotExist(err) {
		return err
	}
	for _, old := range cat.Entries {
		if old.Name == e.Name && !old.InRepo() {
			return i18n.Errorf("%s is already listed with source %s; change or remove that entry first", e.Name, old.Source)
		}
	}
	if !allowSecrets {
		if secrets, err := secretFiles(moonDir); err != nil {
			return err
		} else if len(secrets) > 0 {
			return i18n.Errorf("%s holds files that look like secrets: %s; remove them or pass --allow-secret-files", moonDir, strings.Join(secrets, ", "))
		}
	}
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	dest := filepath.Join(parent, e.Name)
	tmp, err := os.MkdirTemp(parent, "."+e.Name+".tmp-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp) // gone after the rename; cleans up on error
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	if err := copyMoonFolder(moonDir, tmp); err != nil {
		return err
	}
	if err := replaceDir(tmp, dest); err != nil {
		return err
	}
	replaced := false
	for i, old := range cat.Entries {
		if old.Name == e.Name {
			cat.Entries[i], replaced = e, true
		}
	}
	if !replaced {
		cat.Entries = append(cat.Entries, e)
	}
	b, err := json.MarshalIndent(cat, "", "  ")
	if err != nil {
		return err
	}
	if err := realOrMissing(file, false); err != nil {
		return err
	}
	return os.WriteFile(file, append(b, '\n'), 0o644)
}

// realOrMissing refuses p when it exists and is a symbolic link or not a
// real folder (dir) or regular file (!dir).
func realOrMissing(p string, dir bool) error {
	fi, err := os.Lstat(p)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if dir && !fi.IsDir() {
		return i18n.Errorf("%s is a link or not a real folder; refusing to write through it", p)
	}
	if !dir && !fi.Mode().IsRegular() {
		return i18n.Errorf("%s is a link or not a regular file; refusing to write through it", p)
	}
	return nil
}

// cell makes remote text (a catalogue entry's fields) safe for one table
// cell: escape sequences, control and format characters are dropped and
// line breaks and tabs become spaces.
func cell(s string) string {
	return strings.Join(strings.Fields(termtext.Clean(s)), " ")
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

// constellationsCmd is `moons constellations check [file]`, for the
// catalogue repo's CI.
func (a *App) constellationsCmd(args []string) int {
	if len(args) == 0 || args[0] != "check" || len(args) > 2 {
		a.errorf(i18n.T("usage: moons constellations check [constellations.json]"))
		return ExitInvalid
	}
	file := constellations.File
	if len(args) == 2 {
		file = args[1]
	}
	if !filepath.IsAbs(file) {
		file = filepath.Join(a.Env.Cwd, file)
	}
	b, err := os.ReadFile(file)
	if err != nil {
		a.errorf(err.Error())
		return ExitError
	}
	c, problems := constellations.Parse(b)
	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintln(a.Stdout, p)
		}
		return ExitInvalid
	}
	fmt.Fprintln(a.Stdout, i18n.Sprintf("%s is valid: %d entries", filepath.Base(file), len(c.Entries)))
	return ExitOK
}

// isSecretName reports whether a file name looks like it holds a secret.
func isSecretName(name string) bool {
	n := strings.ToLower(name)
	switch n {
	case "credentials", "credentials.json", ".npmrc", ".netrc", ".pypirc":
		return true
	}
	for _, ext := range []string{".pem", ".key", ".p12", ".pfx", ".ppk", ".jks"} {
		if strings.HasSuffix(n, ext) {
			return true
		}
	}
	return strings.HasPrefix(n, ".env") || strings.HasPrefix(n, "id_") ||
		strings.HasPrefix(n, "service-account") && strings.HasSuffix(n, ".json")
}

// secretFiles lists the files under dir (relative, slash separated) whose
// names look like secrets. .git is skipped.
func secretFiles(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() && isSecretName(d.Name()) {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out, err
}

// copyMoonFolder copies regular files with a single link from src into
// dst; links, hard-linked files and special files are left out.
func copyMoonFolder(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		switch {
		case d.IsDir():
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		case d.Type().IsRegular():
			info, err := d.Info()
			if err != nil {
				return err
			}
			if linkCount(info) > 1 {
				return nil // a hard link may point anywhere: leave it out
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			mode := os.FileMode(0o644)
			if info.Mode()&0o111 != 0 {
				mode = 0o755
			}
			return os.WriteFile(target, b, mode)
		}
		return nil
	})
}

// replaceDir puts staged at dest, moving an older dest aside first and
// back if the rename fails.
func replaceDir(staged, dest string) error {
	old := ""
	if _, err := os.Lstat(dest); err == nil {
		o, err := os.MkdirTemp(filepath.Dir(dest), "."+filepath.Base(dest)+".old-*")
		if err != nil {
			return err
		}
		old = filepath.Join(o, "d")
		if err := os.Rename(dest, old); err != nil {
			os.RemoveAll(o)
			return err
		}
		defer os.RemoveAll(o)
	}
	if err := os.Rename(staged, dest); err != nil {
		if old != "" {
			_ = os.Rename(old, dest)
		}
		return err
	}
	return nil
}

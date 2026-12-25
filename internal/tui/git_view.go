package tui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/mission"
)

// The Git state of the project or a task (docs/adr/0012-engineering-views.md):
// its branch, what changed and its commits. It only reads, and looking at a
// change here isn't a review for a merge.

// Row keys of the view: what a row is, then its path or ID.
const (
	gitUncommitted = "u:" // a changed file with a patch
	gitCommitted   = "c:"
	gitName        = "n:" // a file with only its name
	gitTask        = "t:"
	gitCommit      = "s:"
	gitMore        = "more:" // then gitUncommitted or gitCommitted
)

type gitView struct {
	task    string // "" is the project
	gen     int
	loading bool
	have    bool
	page    mission.GitPage // the whole state, with the file pages read so far
	moved   bool            // it changed while a page was asked for
	err     string
	sel     string
	top     int
}

// patchView is one changed file, over the list.
type patchView struct {
	pager
	of          *gitView
	file        mission.ReviewFile
	uncommitted bool
	head        string // the commit it was opened at
	page        mission.GitPage
	changed     bool // the patch became another one while it was read
}

type gitMsg struct {
	gen  int
	q    mission.GitRequest
	page mission.GitPage
	err  error
}

// toggleGit is the g key: the project's Git, or back.
func (m *Model) toggleGit() {
	s := &m.shell
	on := slices.ContainsFunc(s.layers, func(l layer) bool { return l.git != nil && l.git.task == "" })
	s.layers = slices.DeleteFunc(s.layers, func(l layer) bool { return l.git != nil || l.patch != nil })
	if !on {
		m.openGit("")
	}
}

func (m *Model) openGit(task string) {
	v := &gitView{task: task}
	m.shell.layers = append(m.shell.layers, layer{kind: layerGit, key: task, git: v})
	m.askGit(v, mission.GitRequest{Task: task})
}

func (m *Model) readGit(gen int, q mission.GitRequest) tea.Msg {
	r, ok := m.tasks.(GitReader)
	if !ok {
		return gitMsg{gen: gen, q: q, err: i18n.New("this session can't read Git")}
	}
	p, err := r.Git(m.ctx, q)
	return gitMsg{gen: gen, q: q, page: p, err: err}
}

func (m *Model) askGit(v *gitView, q mission.GitRequest) {
	m.shell.gen++
	v.gen, v.loading, v.err = m.shell.gen, true, ""
	gen := v.gen
	m.after = append(m.after, func() tea.Msg { return m.readGit(gen, q) })
}

func (m *Model) askPatch(v *patchView) {
	q := mission.GitRequest{Task: v.of.task, Uncommitted: v.uncommitted, Path: v.file.Path, Offset: v.next, Head: v.head, Version: v.page.Version}
	m.ask(&v.pager, func(gen int) tea.Msg { return m.readGit(gen, q) })
}

// onGit takes an answer, unless its view closed or asked again since.
func (m *Model) onGit(msg gitMsg) {
	for _, l := range m.shell.layers {
		switch {
		case l.patch != nil && l.patch.gen == msg.gen && l.patch.loading:
			m.showPatch(l.patch, msg)
			return
		case l.kind == layerGit && l.git.gen == msg.gen && l.git.loading:
			l.git.show(msg)
			return
		}
	}
}

func (v *gitView) show(msg gitMsg) {
	v.loading = false
	if msg.err != nil {
		v.err = msg.err.Error()
		return
	}
	if msg.page.Files == nil {
		v.have, v.page, v.moved = true, msg.page, msg.page.Moved
		return
	}
	list, kind := v.page.Committed, gitCommitted
	if msg.q.Uncommitted {
		list, kind = v.page.Uncommitted, gitUncommitted
	}
	if more := msg.page.Files; list != nil {
		list.Files, list.Next = append(list.Files, more.Files...), more.Next
		if v.sel == gitMore+kind && len(more.Files) > 0 { // that row went away
			v.sel = kind + more.Files[0].Path
		}
	}
}

func (m *Model) showPatch(v *patchView, msg gitMsg) {
	if !v.answered(msg.err) {
		return
	}
	if msg.page.Moved || msg.page.Patch == nil { // the list it was opened from is old too
		v.of.gen, v.of.loading = 0, false
		v.of.have, v.of.page, v.of.moved, v.of.err = true, msg.page, true, ""
		m.shell.layers = slices.DeleteFunc(m.shell.layers, func(l layer) bool { return l.patch == v })
		return
	}
	other := v.have && msg.page.Version != v.page.Version
	v.changed = v.changed || other
	v.page, v.file = msg.page, msg.page.Patch.ReviewFile
	v.add(msg.page.Patch.Text, msg.page.Next, other)
	m.settle(&v.pager, func(w int) []string { return m.patchLines(v, w) }, func() { m.askPatch(v) })
}

func (m *Model) patchKey(v *patchView, k string) {
	m.pagerKey(&v.pager, k, func(w int) []string { return m.patchLines(v, w) }, func() { m.askPatch(v) })
}

func (m *Model) gitKey(v *gitView, k string) {
	switch k {
	case "esc":
		m.closeTop()
		return
	case "r":
		if !v.loading {
			m.askGit(v, mission.GitRequest{Task: v.task})
		}
		return
	}
	rows := m.gitRows(v)
	i := rowIndex(rows, v.sel)
	if i < 0 {
		return
	}
	first := nextRow(rows, -1, 1)
	step := map[string]int{"up": -1, "down": 1, "pgup": -10, "pgdown": 10, "home": -len(rows), "end": len(rows)}[k]
	switch {
	case k == "enter":
		m.openGitRow(v, rows[i].key)
		return
	case step == 0:
		return
	}
	for range max(step, -step) {
		i = nextRow(rows, i, max(min(step, 1), -1))
	}
	v.sel = rows[i].key
	if i == first {
		v.top = 0 // show what is above it too
	}
}

func (m *Model) openGitRow(v *gitView, key string) {
	v.sel = key
	if id, ok := strings.CutPrefix(key, gitTask); ok {
		m.openGit(id)
		return
	}
	kind, more := strings.CutPrefix(key, gitMore)
	if !more {
		kind = key[:strings.IndexByte(key, ':')+1]
	}
	list := v.page.Committed
	switch kind {
	case gitUncommitted:
		list = v.page.Uncommitted
	case gitCommitted:
	default:
		return // a name or a commit has nothing more to show
	}
	if more {
		if !v.loading {
			m.askGit(v, mission.GitRequest{Task: v.task, Uncommitted: kind == gitUncommitted, Offset: list.Next, Head: v.page.Head, Version: list.Version})
		}
		return
	}
	for _, f := range list.Files {
		if kind+f.Path == key {
			p := &patchView{of: v, file: f, uncommitted: kind == gitUncommitted, head: v.page.Head}
			m.shell.layers = append(m.shell.layers, layer{kind: layerPatch, patch: p})
			m.askPatch(p)
			return
		}
	}
}

func (m *Model) gitPane(v *gitView, w, h int, focused bool) []string {
	title := i18n.T("Git")
	if v.task != "" {
		title += " · " + nameText(v.task)
	}
	return listPane(title, m.gitRows(v), v.sel, &v.top, w, h, focused)
}

// gitRows is the view's text; a row with a key can be selected.
func (m *Model) gitRows(v *gitView) []shellRow {
	w, _ := m.bodySize()
	var out []shellRow
	text := func(lines ...string) {
		for _, l := range lines {
			out = append(out, shellRow{text: l})
		}
	}
	note := func(t tone, s string) { text(prose(t, s, w-2)...) }
	head := func(s string) { text("", " "+s) }
	if v.err != "" {
		note(toneCritical, nameText(v.err))
	}
	if v.loading {
		note(toneIdle, i18n.T("Loading…"))
	}
	if !v.have {
		return out
	}
	p := v.page
	if v.moved {
		note(toneDecision, i18n.T("The branch or the files changed while this was open. This is how they are now."))
	}
	text(m.gitWhere(v)...)
	if len(p.FiltersOff) > 0 {
		note(toneUnknown, i18n.Sprintf("Content filters the repository sets weren't run, so files that use them can look different here: %s", nameText(strings.Join(p.FiltersOff, ", "))))
	}
	if p.Head == "" {
		note(toneUnknown, i18n.T("The repository has no commit yet, so only the names of its files show."))
	}

	files := func(kind, title string, f *mission.GitFiles) {
		if f == nil {
			return
		}
		head(i18n.Sprintf("%s: %d (+%d -%d)", title, f.Total, f.Added, f.Deleted))
		for _, c := range f.Files {
			out = append(out, shellRow{key: kind + c.Path, text: fileText(c)})
		}
		if f.Next > 0 {
			out = append(out, shellRow{key: gitMore + kind, text: i18n.Sprintf("… more files: %d. Enter shows the next ones", f.Total-len(f.Files))})
		}
	}
	files(gitUncommitted, i18n.T("Uncommitted changes"), p.Uncommitted)
	if p.TotalNames > 0 {
		title := i18n.Sprintf("New files git doesn't track, names only: %d", p.TotalNames)
		if p.Head == "" {
			title = i18n.Sprintf("Files, names only: %d", p.TotalNames)
		}
		if n := p.TotalNames - len(p.Names); n > 0 {
			title += " · " + i18n.Sprintf("not listed: %d", n)
		}
		head(title)
		for _, n := range p.Names {
			out = append(out, shellRow{key: gitName + n, text: "? " + nameText(n)})
		}
	}
	files(gitCommitted, i18n.T("Committed changes"), p.Committed)

	if len(p.Tasks) > 0 {
		head(i18n.Sprintf("Tasks with a branch here: %d", len(p.Tasks)))
		st := m.missionState()
		for _, k := range p.Tasks {
			row := nameText(k.Task) + " · " + nameText(k.Moon) + " · " + shortCommit(k.Commit)
			if a, ok := st.Agent(k.Task); ok {
				row += " · " + statusLine(a.Status)
			}
			out = append(out, shellRow{key: gitTask + k.Task, text: row})
		}
	}
	if p.Head == "" {
		return out
	}
	title := i18n.T("Newest commits")
	switch {
	case len(p.Commits) == 0:
		title = i18n.T("The task has no commit of its own.")
	case v.task != "":
		title = i18n.T("The task's commits, newest first")
	}
	if p.MoreCommits { // said above them: the last row that can be selected ends the scroll
		title += " · " + i18n.T("older ones aren't listed")
	}
	head(title)
	for _, c := range p.Commits {
		row := toned(toneIdle, shortCommit(c.Commit)+" "+c.At.Local().Format("2006-01-02 15:04")) + " " + nameText(c.Subject)
		if c.Author != "" {
			row += toned(toneIdle, " · "+nameText(c.Author))
		}
		out = append(out, shellRow{key: gitCommit + c.Commit, text: row})
	}
	return out
}

// gitWhere is the branch, its commit and how far it is from where it goes.
func (m *Model) gitWhere(v *gitView) []string {
	p := v.page
	at := func(branch, commit string) string {
		s := cmp.Or(nameText(branch), i18n.T("no branch"))
		if commit != "" {
			s += " (" + shortCommit(commit) + ")"
		}
		return s
	}
	field := func(name, value string) string { return " " + toned(toneIdle, name+": ") + value }
	var out []string
	if v.task != "" {
		out = append(out, field(i18n.T("Task of"), nameText(p.Moon)))
	}
	out = append(out, field(i18n.T("Branch"), at(p.Branch, p.Head)))
	switch {
	case p.Ahead == nil || p.Behind == nil:
		if v.task == "" && p.Head != "" {
			out = append(out, " "+toned(toneIdle, i18n.T("There is no upstream branch to compare it with.")))
		}
	case v.task != "":
		out = append(out, field(i18n.T("Would merge into"), at(p.Into.Branch, p.Into.Commit)),
			" "+i18n.Sprintf("Commits ahead: %d, behind: %d", *p.Ahead, *p.Behind))
	default:
		out = append(out, field(i18n.T("Upstream, as of the last fetch"), nameText(p.Into.Branch)),
			" "+i18n.Sprintf("Commits ahead: %d, behind: %d", *p.Ahead, *p.Behind))
	}
	if v.task == "" {
		return out
	}
	w, _ := m.bodySize()
	if !p.Worktree {
		out = append(out, prose(toneUnknown, i18n.T("moons can't read the task's folder here, so only its commits show."), w-2)...)
	}
	if p.Recorded != "" {
		out = append(out, prose(toneUnknown, i18n.Sprintf("The last commit moons recorded is %s: the branch has moved since.", shortCommit(p.Recorded)), w-2)...)
	}
	return out
}

func (m *Model) patchPane(v *patchView, w, h int, focused bool) []string {
	lines, _ := window(m.patchLines(v, w-2), v.top, h-2)
	lines = slices.Clone(lines)
	for i := range lines {
		lines[i] = diffLine(lines[i])
	}
	return pane(i18n.T("Patch"), lines, w, h, focused)
}

// patchLines is all that was read of the patch, wrapped to w cells.
func (m *Model) patchLines(v *patchView, w int) []string {
	if v.lines != nil && v.lineW == w {
		return v.lines
	}
	note := func(t tone, text string) []string { return prose(t, text, w) }
	kind := i18n.T("committed")
	if v.uncommitted {
		kind = i18n.T("uncommitted")
	}
	t := &panelText{w: w}
	t.say(fileText(v.file))
	t.say(fmt.Sprintf("%s · %s", kind, shortCommit(v.head)))
	out := t.out
	if v.changed {
		out = append(out, note(toneDecision, i18n.T("The file changed while you read it. This is its new patch, from the start."))...)
	}
	if p := v.page.Patch; p != nil {
		if p.Redacted {
			out = append(out, note(toneCritical, i18n.T("Something that looks like a secret is hidden here."))...)
		}
		if !p.Complete {
			out = append(out, note(toneDecision, i18n.T("This patch is too large to show to its end."))...)
		}
	}
	out = append(out, "")
	out = append(out, v.body(w)...)
	switch {
	case v.err != "":
		out = append(out, note(toneCritical, nameText(v.err))...)
	case v.loading:
		out = append(out, note(toneIdle, i18n.T("Loading…"))...)
	case v.next > 0:
		out = append(out, note(toneIdle, i18n.T("↓ more"))...)
	case v.text == "":
		out = append(out, note(toneIdle, i18n.T("There is no text to show."))...)
	}
	v.lines, v.lineW = out, w
	return out
}

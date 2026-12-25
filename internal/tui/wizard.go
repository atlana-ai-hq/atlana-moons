package tui

// US-10: the new-moon wizard. It asks for a name, provider, model, goals,
// channels and budget, shows the moon.yaml it will write, validates it and
// asks before overwriting. `moons new` runs it on its own; /new runs it
// inside the app.

import (
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider"
	"github.com/atlana-ai-hq/atlana-moons/internal/provider/localapi"
)

// ProviderChoice is one provider the wizard offers, with whether it's
// connected (from the driver's Check). Disconnected ones are shown too.
type ProviderChoice struct {
	Provider  string // claude, grok, opencode, openai, gemini, openrouter, local
	Auth      string // subscription or api_key
	Label     string // e.g. "claude · subscription (claude-cli)"
	Connected bool
	Hint      string // what to do when it isn't connected
}

// NewMoonConfig is what the wizard needs from the app.
type NewMoonConfig struct {
	Root      string   // the moons root the file goes in (<Root>/moons/<name>/moon.yaml)
	Channels  []string // channels declared in moons.yaml
	Providers func() []ProviderChoice
	// Models lists a local endpoint's models (US-15); nil skips the list.
	Models func(endpoint string) ([]string, error)
	// Write saves the moon; nil uses moonspec.Write(Root, ...).
	Write func(m moonspec.Moon, overwrite bool) (string, error)
}

// WithNewMoon turns on /new (US-10).
func WithNewMoon(cfg NewMoonConfig) Option { return func(m *Model) { m.newMoon = &cfg } }

type wizStep int

const (
	stepName wizStep = iota
	stepProvider
	stepEndpoint // only for provider local (US-15)
	stepModel
	stepFallback // optional backup models (US-22)
	stepPurpose
	stepRole   // US-31
	stepAccess // US-37; only when the provider can do some access
	stepTasks
	stepChannels
	stepBudget
	stepReview
)

// roleChoices are the role step's options (US-31). Worker comes first: it is
// the default, and what a moon without a role is treated as.
var roleChoices = []struct {
	role        moonspec.Role
	label, help string
}{
	{moonspec.RoleWorker, "worker", "does the work; writes only in its own worktree"},
	{moonspec.RoleOrchestrator, "orchestrator", "hands out streams and checks the results"},
	{moonspec.RoleWatcher, "watcher", "watches the other moons and pauses one that leaks a secret"},
	{"", "no role", "no limits, as before roles"},
}

// accessChoices are the access step's options (US-37), in the order shown.
// The step lists only those the provider and the role allow; ask is the
// default when allowed, else none.
var accessChoices = []struct {
	access, label, help string
}{
	{provider.AccessRead, "read", "reads files in its folder; changes nothing"},
	{provider.AccessAsk, "ask", "may edit files and run commands, asking you first each time"},
	{provider.AccessWrite, "write", "edits files in its worktree without asking; commands are still asked"},
	{"", "none", "chat and MCP tools only, as before"},
}

// defaultMaxTokens is the context window a new moon starts with.
const defaultMaxTokens = 100000

var namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)

// Wizard is the new-moon wizard. It's a plain model: Key handles a key,
// Lines draws it, Done says it has finished.
type Wizard struct {
	cfg       NewMoonConfig
	providers []ProviderChoice
	step      wizStep
	text      map[wizStep]string // answers to text steps, kept when going back
	provider  int
	role      int    // index in roleChoices; 0, worker, by default
	access    string // the access step's answer; "ask" until chosen
	channels  map[int]bool
	sel       int // picker cursor
	in        textinput.Model
	err       string
	confirm   bool   // the file exists: overwrite?
	models    string // the local endpoint's models, or why they're unknown

	// Result, once Done.
	Path      string
	Cancelled bool
	Chosen    ProviderChoice
}

// NewWizard starts the wizard. It checks the providers once, now.
func NewWizard(cfg NewMoonConfig) *Wizard {
	w := &Wizard{cfg: cfg, text: map[wizStep]string{}, channels: map[int]bool{}, in: textinput.New(), access: provider.AccessAsk}
	if cfg.Providers != nil {
		w.providers = cfg.Providers()
	}
	for i, p := range w.providers { // start on the first connected provider (a local server isn't checked yet)
		if p.Connected && p.Provider != "local" {
			w.provider = i
			break
		}
	}
	w.in.Focus()
	w.enter(stepName)
	return w
}

// Done reports whether the moon was written or the wizard cancelled.
func (w *Wizard) Done() bool { return w.Path != "" || w.Cancelled }

func (w *Wizard) isText(s wizStep) bool {
	return s == stepName || s == stepEndpoint || s == stepModel || s == stepFallback || s == stepPurpose || s == stepTasks || s == stepBudget
}

// local reports whether the chosen provider is a local server.
func (w *Wizard) local() bool {
	return w.provider < len(w.providers) && w.providers[w.provider].Provider == "local"
}

// shown reports whether step s is part of this wizard run.
func (w *Wizard) shown(s wizStep) bool {
	switch s {
	case stepEndpoint:
		return w.local()
	case stepChannels:
		return len(w.cfg.Channels) > 0
	case stepAccess:
		return len(w.accessOptions()) > 1
	}
	return true
}

// accessOptions are the accessChoices the chosen provider and role allow,
// as indexes; "none" is always last.
func (w *Wizard) accessOptions() []int {
	var can []string
	if w.provider < len(w.providers) {
		p := w.providers[w.provider]
		can = provider.AccessLevels(p.Provider, provider.Mode(p.Auth))
	}
	limited := roleChoices[w.role].role == moonspec.RoleWatcher || roleChoices[w.role].role == moonspec.RoleOrchestrator
	var out []int
	for i, c := range accessChoices {
		switch {
		case c.access == "":
		case !slices.Contains(can, c.access):
			continue
		case limited && c.access != provider.AccessRead:
			continue
		}
		out = append(out, i)
	}
	return out
}

// chosenAccess is the access answer if the provider and role still allow
// it, else none.
func (w *Wizard) chosenAccess() string {
	for _, i := range w.accessOptions() {
		if accessChoices[i].access == w.access {
			return w.access
		}
	}
	return ""
}

// enter shows step s, restoring its earlier answer.
func (w *Wizard) enter(s wizStep) {
	for !w.shown(s) {
		if s > w.step {
			s++
		} else {
			s--
		}
	}
	if s == stepEndpoint && w.text[stepEndpoint] == "" {
		w.text[stepEndpoint] = "http://localhost:11434"
	}
	w.step, w.err, w.confirm = s, "", false
	switch s {
	case stepProvider:
		w.sel = w.provider
	case stepChannels:
		w.sel = 0
	case stepRole:
		w.sel = w.role
	case stepAccess:
		opts, want := w.accessOptions(), w.chosenAccess()
		w.sel = len(opts) - 1
		for j, i := range opts {
			if accessChoices[i].access == want {
				w.sel = j
			}
		}
	}
	if w.isText(s) {
		w.in.SetValue(w.text[s])
		w.in.CursorEnd()
	}
}

// Key handles one key press: Enter goes on, Shift+Tab goes back, Esc
// cancels; pickers move with ↑/↓ and Space picks a channel.
func (w *Wizard) Key(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if w.confirm {
		switch k {
		case "y":
			w.save(true)
		case "n", "esc":
			w.confirm = false
			w.enter(stepName) // pick another name
		}
		return nil
	}
	switch k {
	case "esc":
		w.Cancelled = true
		return nil
	case "shift+tab":
		if w.isText(w.step) {
			w.text[w.step] = w.in.Value()
		}
		if w.step > stepName {
			w.enter(w.step - 1)
		}
		return nil
	case "enter":
		w.next()
		return nil
	}
	switch w.step {
	case stepProvider, stepChannels, stepRole, stepAccess:
		n := len(w.providers)
		switch w.step {
		case stepChannels:
			n = len(w.cfg.Channels)
		case stepRole:
			n = len(roleChoices)
		case stepAccess:
			n = len(w.accessOptions())
		}
		switch k {
		case "up":
			w.sel = max(w.sel-1, 0)
		case "down":
			w.sel = min(w.sel+1, max(n-1, 0))
		case "space":
			if w.step == stepChannels {
				w.channels[w.sel] = !w.channels[w.sel]
			}
		}
		return nil
	case stepReview:
		return nil
	}
	var cmd tea.Cmd
	w.in, cmd = w.in.Update(msg)
	w.err = ""
	return cmd
}

// next checks the current answer and moves on.
func (w *Wizard) next() {
	if w.isText(w.step) {
		v := strings.TrimSpace(w.in.Value())
		switch w.step {
		case stepName:
			if !namePattern.MatchString(v) {
				w.err = i18n.T("use 2-41 lowercase letters, digits and dashes, starting with a letter or digit")
				return
			}
		case stepEndpoint:
			if _, err := localapi.Base(v); err != nil {
				w.err = err.Error()
				return
			}
			w.models = ""
			if w.cfg.Models != nil {
				if list, err := w.cfg.Models(v); err != nil {
					w.models = i18n.Sprintf("%s isn't answering; the moon can still be written", v)
				} else {
					w.models = localapi.ModelsText(list)
				}
			}
		case stepFallback:
			if _, err := moonspec.ParseFallback(strings.Split(v, ";"), w.Moon()); err != nil {
				w.err = err.Error()
				return
			}
		case stepPurpose:
			if v == "" {
				w.err = i18n.T("say in one line what this moon is for")
				return
			}
		case stepTasks: // the schema wants at least one
			if strings.Trim(v, "; ") == "" {
				w.err = i18n.T("name at least one task")
				return
			}
		case stepBudget:
			if v != "" {
				if n, err := strconv.Atoi(strings.ReplaceAll(v, "_", "")); err != nil || n <= 0 {
					w.err = i18n.T("type a number of tokens, or leave it empty for no limit")
					return
				}
			}
		}
		w.text[w.step] = v
	}
	switch w.step {
	case stepProvider:
		if len(w.providers) == 0 {
			w.err = i18n.T("no provider is available")
			return
		}
		w.provider = w.sel
	case stepRole:
		w.role = w.sel
	case stepAccess:
		w.access = accessChoices[w.accessOptions()[w.sel]].access
	case stepReview:
		w.save(false)
		return
	}
	w.enter(w.step + 1)
}

// Answers is what a new moon is made from: the wizard's steps, or the
// flags of `moons new <name>` (US-20). Both go through BuildMoon.
type Answers struct {
	Name, Provider, Auth, Endpoint, Model, Purpose string
	Role                                           string // "" for no role (US-31)
	Access                                         string // "" for none (US-37)
	Tasks, Channels                                []string
	Fallback                                       []string // "provider" or "provider/model" (US-22)
	Budget, MaxTokens                              int      // 0: no budget; default context window
}

// BuildMoon is the moon the answers describe.
func BuildMoon(a Answers) moonspec.Moon {
	m := moonspec.Moon{
		APIVersion: moonspec.APIVersion, Name: a.Name, Provider: a.Provider, Auth: a.Auth, Model: a.Model,
		Context: moonspec.Context{MaxTokens: defaultMaxTokens},
		Goals:   moonspec.Goals{Purpose: a.Purpose, Tasks: []string{}},
	}
	if a.MaxTokens > 0 {
		m.Context.MaxTokens = a.MaxTokens
	}
	if a.Provider == "openrouter" { // API key only (US-23)
		m.Auth = "api_key"
	}
	if a.Provider == "local" { // a local moon has an endpoint and no auth
		m.Auth, m.Endpoint = "", a.Endpoint
	}
	for _, t := range a.Tasks {
		if t = strings.TrimSpace(t); t != "" {
			m.Goals.Tasks = append(m.Goals.Tasks, t)
		}
	}
	m.Role = moonspec.Role(a.Role)
	m.Access = a.Access
	m.Channels = append(m.Channels, a.Channels...)
	if a.Budget > 0 {
		m.Budget.MaxTokensPerSession = a.Budget
	}
	// Checked where the answers come in (the wizard step, --fallback).
	m.Fallback, _ = moonspec.ParseFallback(a.Fallback, m)
	return m
}

// Moon is the moon the wizard's answers describe.
func (w *Wizard) Moon() moonspec.Moon {
	a := Answers{Name: w.text[stepName], Model: w.text[stepModel], Purpose: w.text[stepPurpose],
		Endpoint: w.text[stepEndpoint], Tasks: strings.Split(w.text[stepTasks], ";"),
		Fallback: strings.Split(w.text[stepFallback], ";"), Role: string(roleChoices[w.role].role), Access: w.chosenAccess()}
	if w.provider < len(w.providers) {
		a.Provider, a.Auth = w.providers[w.provider].Provider, w.providers[w.provider].Auth
	}
	for i, c := range w.cfg.Channels {
		if w.channels[i] {
			a.Channels = append(a.Channels, c)
		}
	}
	if n, err := strconv.Atoi(strings.ReplaceAll(w.text[stepBudget], "_", "")); err == nil {
		a.Budget = n
	}
	return BuildMoon(a)
}

// ValidName reports whether s can be a moon's name.
func ValidName(s string) bool { return namePattern.MatchString(s) }

func (w *Wizard) save(overwrite bool) {
	write := w.cfg.Write
	if write == nil {
		write = func(m moonspec.Moon, ow bool) (string, error) {
			return moonspec.Write(w.cfg.Root, m, w.cfg.Channels, ow)
		}
	}
	path, err := write(w.Moon(), overwrite)
	switch {
	case errors.Is(err, moonspec.ErrExists):
		w.confirm = true
	case err != nil:
		w.err = err.Error()
	default:
		w.Path = path
		if w.provider < len(w.providers) {
			w.Chosen = w.providers[w.provider]
		}
	}
}

var stepTitles = map[wizStep]string{
	stepName:     "Name",
	stepProvider: "Provider",
	stepEndpoint: "Endpoint",
	stepModel:    "Model",
	stepFallback: "Backup models",
	stepPurpose:  "Purpose",
	stepRole:     "Role",
	stepAccess:   "Access",
	stepTasks:    "Tasks",
	stepChannels: "Channels",
	stepBudget:   "Budget",
	stepReview:   "Review",
}

var stepHelp = map[wizStep]string{
	stepName:     "lowercase, digits and dashes, e.g. moon-ui",
	stepEndpoint: "the URL of an OpenAI-compatible server (Ollama, LM Studio, llama.cpp, vLLM)",
	stepModel:    "leave empty to use the provider's default",
	stepFallback: "optional, tried when the model fails: provider/model separated by ;, e.g. opencode/ollama/qwen3:8b; claude",
	stepPurpose:  "one line: what this moon is for",
	stepRole:     "a role limits the moon to its job; ↑/↓ to choose",
	stepAccess:   "what may it change? ↑/↓ to choose",
	stepTasks:    "what it does, separated by ;",
	stepBudget:   "max tokens per session; empty means no limit",
	stepChannels: "Space picks; none is fine",
	stepProvider: "a disconnected provider can be picked; log in before using the moon",
}

// Lines draws the wizard in width w.
func (w *Wizard) Lines(width int) []string {
	total, pos := 0, 0
	for s := stepName; s <= stepReview; s++ {
		if w.shown(s) {
			total++
			if s <= w.step {
				pos++
			}
		}
	}
	out := []string{styleMoon.Render(fit(i18n.Sprintf("New moon · %d/%d %s", pos, total, i18n.T(stepTitles[w.step])), width))}
	if h, ok := stepHelp[w.step]; ok {
		out = append(out, styleNote.Render(fit(i18n.T(h), width)))
	}
	if w.step == stepModel && w.local() && w.models != "" {
		out = append(out, styleNote.Render(fit(w.models, width)))
	}
	switch w.step {
	case stepProvider:
		var opts []string
		for _, p := range w.providers {
			if p.Connected {
				opts = append(opts, p.Label+"  ✓ "+i18n.T("connected"))
			} else {
				opts = append(opts, p.Label+"  ✗ "+i18n.T("not connected"))
			}
		}
		out = append(out, pickerRows(opts, w.sel, false, nil, width)...)
		if w.sel < len(w.providers) && !w.providers[w.sel].Connected {
			out = append(out, styleWarn.Render(fit(w.loginHint(w.providers[w.sel]), width)))
		}
	case stepChannels:
		out = append(out, pickerRows(w.cfg.Channels, w.sel, true, w.channels, width)...)
	case stepRole:
		opts := make([]string, len(roleChoices))
		for i, c := range roleChoices {
			opts[i] = i18n.T(c.label) + "  " + i18n.T(c.help)
		}
		out = append(out, pickerRows(opts, w.sel, false, nil, width)...)
	case stepAccess:
		var opts []string
		for _, i := range w.accessOptions() {
			opts = append(opts, i18n.T(accessChoices[i].label)+"  "+i18n.T(accessChoices[i].help))
		}
		out = append(out, pickerRows(opts, w.sel, false, nil, width)...)
	case stepReview:
		b, _ := moonspec.Marshal(w.Moon())
		for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			out = append(out, fit("  "+l, width))
		}
	default:
		out = append(out, fit("> "+w.in.Value()+"▍", width))
	}
	if w.err != "" {
		out = append(out, styleError.Render(fit("✗ "+w.err, width)))
	}
	switch {
	case w.confirm:
		out = append(out, styleApprove.Render(fit(i18n.Sprintf("%s already exists. Overwrite it? [y] yes · [n] pick another name", w.text[stepName]), width)))
	case w.step == stepReview:
		out = append(out, styleNote.Render(fit(i18n.T("Enter writes the file · Shift+Tab back · Esc cancel"), width)))
	default:
		out = append(out, styleNote.Render(fit(i18n.T("Enter next · Shift+Tab back · Esc cancel"), width)))
	}
	return out
}

func (w *Wizard) loginHint(p ProviderChoice) string {
	login := i18n.Sprintf("%s isn't connected: run `moons login %s`", p.Provider, p.Provider)
	if p.Hint != "" && !strings.Contains(p.Hint, "moons login") {
		return login + " (" + p.Hint + ")"
	}
	return login
}

// DoneMessage is what to tell the user after the wizard.
func (w *Wizard) DoneMessage() string {
	if w.Cancelled {
		return i18n.T("No moon was created.")
	}
	msg := i18n.Sprintf("Wrote %s.", w.Path)
	if !w.Chosen.Connected && w.Chosen.Provider != "" {
		msg += " " + w.loginHint(w.Chosen)
	}
	return msg
}

// WizardProgram runs the wizard full screen (`moons new`).
type WizardProgram struct {
	W             *Wizard
	width, height int
}

// Init implements tea.Model.
func (p *WizardProgram) Init() tea.Cmd { return nil }

// Update implements tea.Model.
func (p *WizardProgram) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		p.width, p.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		if msg.String() == "ctrl+c" {
			p.W.Cancelled = true
			return p, tea.Quit
		}
		cmd := p.W.Key(msg)
		if p.W.Done() {
			return p, tea.Quit
		}
		return p, cmd
	}
	return p, nil
}

// View implements tea.Model.
func (p *WizardProgram) View() tea.View {
	w := p.width
	if w <= 0 {
		w = 80
	}
	return tea.NewView(styleBorder.Width(w).Render(strings.Join(p.W.Lines(w-2), "\n")) + "\n")
}

func init() {
	registerCommand("new", "/new", func(m *Model, args []string) error {
		if m.newMoon == nil {
			return i18n.New("creating moons isn't available here")
		}
		if len(args) > 0 {
			return usageErr(commands["new"])
		}
		m.wiz = NewWizard(*m.newMoon)
		return nil
	})
}

// overlayLines is what covers the bottom of the chat: the wizard, else the
// palette.
func (m *Model) overlayLines(w int) []string {
	if m.wiz != nil {
		lines := m.wiz.Lines(w)
		if h := m.vp.Height(); len(lines) > h {
			lines = lines[len(lines)-h:]
		}
		return append(lines, make([]string, max(m.vp.Height()-len(lines), 0))...)
	}
	if q := m.question(); q != nil && m.questionShown() {
		if m.us6.pending != q.id && m.asked() != nil {
			return nil // the prompt box shows all of it
		}
		return m.cardLines(w)
	}
	if lines := m.paletteLines(w); lines != nil {
		return lines
	}
	return m.cardLines(w)
}

// Prefill puts a's answers in the wizard (US-44) and shows the review, or
// the name step when at is "name" (with why, if any, as its error). The
// provider is the first choice of a.Provider, connected first.
func (w *Wizard) Prefill(a Answers, at, why string) {
	w.text[stepName], w.text[stepPurpose], w.text[stepTasks] = a.Name, a.Purpose, strings.Join(a.Tasks, "; ")
	best := -1
	for i, p := range w.providers {
		if p.Provider == a.Provider && (best < 0 || p.Connected && !w.providers[best].Connected) {
			best = i
		}
	}
	if best >= 0 {
		w.provider = best
	}
	for i, r := range roleChoices {
		if string(r.role) == a.Role {
			w.role = i
		}
	}
	w.access = a.Access
	if at == "name" {
		w.enter(stepName)
		w.err = why
		return
	}
	w.enter(stepReview)
}

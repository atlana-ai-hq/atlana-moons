package goal

// US-44: the orchestrator proposes a new worker (or watcher) moon when no
// template fits. The user approves it (the wizard opens prefilled), edits
// it in the wizard, or rejects it with a note.

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

// KindMoon is a proposed moon waiting for the user.
const KindMoon = "moon"

// Error codes of propose_moon.
const (
	CodeOrchestratorByUserOnly = "orchestrator_by_user_only"
	CodeInvalidMoon            = "invalid_moon"
)

// Created answers a proposed moon the wizard wrote, as proposed; an Edit
// answer with the moon's name means it was changed in the wizard.
const Created approve.Answer = "created"

// MoonProposal is what propose_moon asks for.
type MoonProposal struct {
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Purpose  string   `json:"purpose"`
	Tasks    []string `json:"tasks,omitempty"`
	Access   string   `json:"access,omitempty"`
	Role     string   `json:"role"`
}

var moonName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)

// checkProposal trims p and checks it.
func checkProposal(p MoonProposal) (MoonProposal, error) {
	p.Name, p.Provider, p.Purpose = strings.TrimSpace(p.Name), strings.TrimSpace(p.Provider), strings.TrimSpace(p.Purpose)
	p.Role, p.Access = strings.TrimSpace(p.Role), strings.TrimSpace(p.Access)
	if p.Role == "" {
		p.Role = "worker"
	}
	var tasks []string
	for _, t := range p.Tasks {
		if t = strings.TrimSpace(t); t != "" {
			tasks = append(tasks, t)
		}
	}
	p.Tasks = tasks
	switch {
	case p.Role == "orchestrator":
		return p, &Error{CodeOrchestratorByUserOnly, "only the user creates an orchestrator; propose a worker or a watcher"}
	case p.Role != "worker" && p.Role != "watcher":
		return p, &Error{CodeInvalidMoon, fmt.Sprintf("role is worker or watcher, not %q", p.Role)}
	case !moonName.MatchString(p.Name):
		return p, &Error{CodeInvalidMoon, "name: 2-41 lowercase letters, digits and dashes, starting with a letter or digit"}
	case p.Provider == "":
		return p, &Error{CodeInvalidMoon, "provider is missing (claude, openai, …)"}
	case p.Purpose == "":
		return p, &Error{CodeInvalidMoon, "purpose is missing"}
	}
	switch p.Access {
	case "", "none", "read", "ask", "write":
		if p.Access == "none" {
			p.Access = ""
		}
	default:
		return p, &Error{CodeInvalidMoon, fmt.Sprintf("access is read, ask, write or none, not %q", p.Access)}
	}
	return p, nil
}

// Summary is a proposal in one line, for the approval log.
func (p MoonProposal) Summary() string {
	return fmt.Sprintf("%s (%s, %s): %s", p.Name, p.Role, p.Provider, p.Purpose)
}

func (p *Planner) proposeMoon(ctx context.Context, input json.RawMessage) orchmcp.Result {
	var in MoonProposal
	if err := json.Unmarshal(input, &in); err != nil {
		return orchmcp.Errorf(CodeInvalidMoon, "can't read the proposal: %v", err)
	}
	prop, err := checkProposal(in)
	if err != nil {
		return errResult(err)
	}
	ask := Ask{Kind: KindMoon, Moon: p.Moon, Proposal: &prop}
	if p.Exists != nil {
		ask.Clash = p.Exists(prop.Name)
	}
	ask.ID = p.Queue.Add(approve.KindTemplate, "", "", prop.Summary()).ID
	if p.Queue.Auto() { // --auto-approve (US-41): written as proposed
		if p.WriteMoon == nil {
			return orchmcp.Errorf("unavailable", "moons can't write moon files here")
		}
		if _, err := p.WriteMoon(prop); err != nil {
			p.Queue.Withdraw(ask.ID)
			return orchmcp.JSON(map[string]any{"created": false, "note": "moons couldn't write it: " + err.Error()})
		}
		if _, err := p.Queue.Answer(ask.ID, approve.Yes, approve.ByAuto, ""); err != nil {
			return orchmcp.Errorf("unavailable", "%v", err)
		}
		p.note("", i18n.Sprintf("auto-approved: %s %s", approve.KindTemplate, prop.Summary()))
		return orchmcp.JSON(map[string]any{"created": true, "name": prop.Name})
	}
	return p.wait(ctx, ask)
}

// answerMoon answers a proposed moon. Yes writes it as proposed (attached
// terminals and the server); Created or Edit with the name say the wizard
// wrote it; No sends the note back.
func (p *Planner) answerMoon(w *waiter, ans approve.Answer, note string) error {
	prop := *w.ask.Proposal
	logged, name := ans, prop.Name
	switch ans {
	case approve.Yes:
		if p.WriteMoon == nil {
			return i18n.New("moons can't write moon files here")
		}
	case Created, approve.Edit:
		name = strings.TrimSpace(note)
		if name == "" {
			return i18n.New("/edit opens the wizard; the moon is created when it is written")
		}
		if p.Known != nil {
			if err := p.Known(name); err != nil {
				return err
			}
		}
		if ans == Created {
			logged = approve.Yes
		}
		note = ""
	case approve.No:
	default:
		return fmt.Errorf("unknown answer %q", ans)
	}
	if p.find(w.ask.ID) == nil {
		return gone()
	}
	if ans == approve.Yes {
		if _, err := p.WriteMoon(prop); err != nil {
			return err // still waiting: the user can /edit or /reject
		}
	}
	if p.take(w.ask.ID) == nil {
		return gone()
	}
	_, err := p.Queue.Answer(w.ask.ID, logged, approve.ByUser, note)
	if ans == approve.No {
		p.finish(w, orchmcp.JSON(map[string]any{"created": false, "note": note}))
	} else {
		p.finish(w, orchmcp.JSON(map[string]any{"created": true, "name": name}))
	}
	return err
}

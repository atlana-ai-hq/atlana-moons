package goal

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/atlana-ai-hq/atlana-moons/internal/approve"
	"github.com/atlana-ai-hq/atlana-moons/internal/orchmcp"
)

func moonRig(t *testing.T) (rig, *[]MoonProposal) {
	r := newRig(t)
	var written []MoonProposal
	known := map[string]bool{"moon-dev": true}
	r.p.Exists = func(name string) bool { return known[name] }
	r.p.WriteMoon = func(p MoonProposal) (string, error) {
		if known[p.Name] {
			return "", errors.New("a moon named " + p.Name + " exists already")
		}
		known[p.Name] = true
		written = append(written, p)
		return "/x/" + p.Name, nil
	}
	r.p.Known = func(name string) error {
		if !known[name] {
			return errors.New("there is no moon named " + name)
		}
		return nil
	}
	return r, &written
}

func (r rig) proposeMoon(ctx context.Context, in map[string]any) <-chan orchmcp.Result {
	b, _ := json.Marshal(in)
	out := make(chan orchmcp.Result, 1)
	go func() { out <- r.p.Handle(ctx, orchmcp.Request{Tool: orchmcp.ToolProposeMoon, Input: b}) }()
	return out
}

var docs = map[string]any{"name": "moon-docs", "provider": "claude", "purpose": "writes the docs", "tasks": []string{"README", " "}, "access": "write"}

// US-44: approve writes the proposal as is; the wizard's created or edit
// answers name the moon it wrote; reject sends the note back.
func TestProposeMoon(t *testing.T) {
	r, written := moonRig(t)
	ctx := context.Background()

	out := r.proposeMoon(ctx, docs)
	a := r.ask(t)
	if a.Kind != KindMoon || a.Proposal == nil || a.Proposal.Role != "worker" || len(a.Proposal.Tasks) != 1 || a.Clash {
		t.Fatalf("ask %+v", a)
	}
	if p := r.queue.Pending(); len(p) != 1 || p[0].Kind != approve.KindTemplate || p[0].Summary != "moon-docs (worker, claude): writes the docs" {
		t.Fatalf("queue %+v", p)
	}
	if err := r.p.Answer(ctx, a.ID, approve.Yes, "", nil); err != nil {
		t.Fatal(err)
	}
	if res := wait(t, out); res.Text != `{"created":true,"name":"moon-docs"}` || len(*written) != 1 {
		t.Fatalf("%+v", res)
	}

	// A clash: yes fails and the ask waits; the wizard wrote another name.
	out = r.proposeMoon(ctx, docs)
	a = r.ask(t)
	if !a.Clash {
		t.Fatal("no clash")
	}
	if err := r.p.Answer(ctx, a.ID, approve.Yes, "", nil); err == nil || len(r.p.Waiting()) != 1 {
		t.Fatalf("a clash was written: %v", err)
	}
	if err := r.p.Answer(ctx, a.ID, approve.Edit, "moon-docs2", nil); err == nil {
		t.Fatal("a moon that isn't there was taken as written")
	}
	_, _ = r.p.WriteMoon(MoonProposal{Name: "moon-docs2"}) // what the wizard does
	if err := r.p.Answer(ctx, a.ID, approve.Edit, "moon-docs2", nil); err != nil {
		t.Fatal(err)
	}
	if res := wait(t, out); res.Text != `{"created":true,"name":"moon-docs2"}` {
		t.Fatalf("%+v", res)
	}

	// Created by the wizard unchanged; then a rejection.
	out = r.proposeMoon(ctx, map[string]any{"name": "moon-eye", "provider": "claude", "purpose": "watches", "role": "watcher", "access": "read"})
	a = r.ask(t)
	_, _ = r.p.WriteMoon(*a.Proposal)
	if err := r.p.Answer(ctx, a.ID, Created, "moon-eye", nil); err != nil {
		t.Fatal(err)
	}
	wait(t, out)
	out = r.proposeMoon(ctx, map[string]any{"name": "moon-ops", "provider": "claude", "purpose": "deploys"})
	a = r.ask(t)
	if err := r.p.Answer(ctx, a.ID, approve.No, "no deploys yet", nil); err != nil {
		t.Fatal(err)
	}
	if res := wait(t, out); res.Text != `{"created":false,"note":"no deploys yet"}` {
		t.Fatalf("%+v", res)
	}
	log, _ := approve.Log(r.dir)
	var got []string
	for _, l := range log {
		got = append(got, string(l.Kind)+":"+string(l.Answer))
	}
	if strings.Join(got, ",") != "template:yes,template:edit,template:yes,template:no" {
		t.Errorf("log %v", got)
	}
}

func TestProposeMoonRefused(t *testing.T) {
	r, _ := moonRig(t)
	for name, c := range map[string]struct {
		in   map[string]any
		code string
	}{
		"orchestrator": {map[string]any{"name": "moon-boss", "provider": "claude", "purpose": "x", "role": "orchestrator"}, CodeOrchestratorByUserOnly},
		"other role":   {map[string]any{"name": "moon-x", "provider": "claude", "purpose": "x", "role": "king"}, CodeInvalidMoon},
		"bad name":     {map[string]any{"name": "Moon X", "provider": "claude", "purpose": "x"}, CodeInvalidMoon},
		"no provider":  {map[string]any{"name": "moon-x", "purpose": "x"}, CodeInvalidMoon},
		"no purpose":   {map[string]any{"name": "moon-x", "provider": "claude"}, CodeInvalidMoon},
		"bad access":   {map[string]any{"name": "moon-x", "provider": "claude", "purpose": "x", "access": "root"}, CodeInvalidMoon},
	} {
		if res := wait(t, r.proposeMoon(context.Background(), c.in)); !res.IsError || !strings.Contains(res.Text, c.code) {
			t.Errorf("%s: %+v", name, res)
		}
	}
	if len(r.queue.Pending()) != 0 {
		t.Error("a refused proposal asked the user")
	}
}

func TestProposeMoonAuto(t *testing.T) {
	r, written := moonRig(t)
	r.queue.SetAuto(true)
	if res := wait(t, r.proposeMoon(context.Background(), docs)); res.Text != `{"created":true,"name":"moon-docs"}` || len(*written) != 1 {
		t.Fatalf("%+v", res)
	}
	if n := r.notes(); !strings.Contains(n, "auto-approved: template moon-docs") {
		t.Errorf("notes %q", n)
	}
	if res := wait(t, r.proposeMoon(context.Background(), docs)); !strings.Contains(res.Text, `"created":false`) {
		t.Errorf("clash: %+v", res)
	}
}

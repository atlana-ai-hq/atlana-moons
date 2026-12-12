package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
)

func keyCode(code rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: code} }

var (
	keyUp    = keyCode(tea.KeyUp)
	keyDown  = keyCode(tea.KeyDown)
	keyTab   = keyCode(tea.KeyTab)
	keySpace = tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
)

func TestEveryCommandIsDescribed(t *testing.T) {
	for name := range commands {
		if _, ok := commandInfos[name]; !ok {
			t.Errorf("/%s has no palette entry in commandInfos", name)
		}
	}
	for name := range commandInfos {
		if _, ok := commands[name]; !ok {
			t.Errorf("commandInfos describes /%s, which isn't registered", name)
		}
	}
}

func TestMatches(t *testing.T) {
	if got := matches("")[0]; got != "alerts" { // alphabetical
		t.Errorf("no filter starts with %q", got)
	}
	if got := matches("gr"); len(got) == 0 || got[0] != "group" {
		t.Errorf("prefix first: %v", got)
	}
	got := strings.Join(matches("og"), ",")
	if !strings.Contains(got, "open-group") {
		t.Errorf("subsequence: %v", got)
	}
	if len(matches("zzz")) != 0 {
		t.Error("zzz matched")
	}
}

func TestPaletteFrame(t *testing.T) {
	m := model(newFake("moon-a"))
	typeText(m, "/")
	golden.RequireEqual(t, frame(m))

	typeText(m, "inv")
	if out := frame(m); !strings.Contains(out, "› /invite @moon #channel") || strings.Contains(out, "/budget") {
		t.Errorf("filter:\n%s", out)
	}
	m.Update(press("esc"))
	if m.pal.open || strings.Contains(frame(m), "› /invite") {
		t.Errorf("Esc didn't close the list:\n%s", frame(m))
	}
	typeText(m, "i") // a new keystroke opens it again
	if !m.pal.open {
		t.Error("list didn't reopen")
	}
}

func TestPaletteTabFillsAndArrowsMove(t *testing.T) {
	m := model(newFake("moon-a"))
	typeText(m, "/ex")
	m.Update(keyDown) // past the last match it stays put
	m.Update(keyUp)
	m.Update(keyTab)
	if got := m.ta.Value(); got != "/extend " {
		t.Errorf("tab filled %q", got)
	}
	if m.pal.open {
		t.Error("list still open after Tab")
	}
}

func TestHistoryStillWorksOnAnEmptyPrompt(t *testing.T) {
	m := model(newFake("moon-a"))
	typeText(m, "hello")
	m.Update(press("enter"))
	m.Update(keyUp)
	if got := m.ta.Value(); got != "hello" {
		t.Errorf("↑ on an empty prompt gave %q", got)
	}
}

func TestInviteAsksForMoonThenChannel(t *testing.T) {
	b := testBus(t)
	m := channelModel(t, b)
	command(m, "/invite")
	if out := frame(m); !strings.Contains(out, "/invite · moon") || !strings.Contains(out, "@moon-b-dev") {
		t.Fatalf("no moon picker:\n%s", out)
	}
	typeText(m, "zz") // pickers ignore typing
	m.Update(keyDown) // @moon-b-dev
	m.Update(press("enter"))
	if out := frame(m); !strings.Contains(out, "/invite · channel") || !strings.Contains(out, "#frontend") {
		t.Fatalf("no channel picker:\n%s", out)
	}
	m.Update(press("enter")) // #frontend
	if m.pal.asking != nil {
		t.Fatal("still asking")
	}
	if !strings.Contains(frame(m), "moon-b-dev joined #frontend") {
		t.Errorf("invite didn't run:\n%s", frame(m))
	}
}

func TestAskCancelAndInlineErrors(t *testing.T) {
	m := model(newFake("moon-a"))
	command(m, "/channel")
	m.Update(press("enter")) // no channels to pick
	if out := frame(m); !strings.Contains(out, "there is no channel to pick") || m.pal.asking == nil {
		t.Errorf("empty picker:\n%s", out)
	}
	m.Update(press("esc"))
	if m.pal.asking != nil || !strings.Contains(frame(m), "/channel cancelled") {
		t.Errorf("cancel:\n%s", frame(m))
	}

	m = model(newFake("moon-a"))
	command(m, "/budget")
	m.Update(press("enter")) // nothing typed
	if out := frame(m); !strings.Contains(out, "type the tokens, or end") {
		t.Errorf("empty text answer:\n%s", out)
	}
}

func TestOpenGroupFromThePalette(t *testing.T) {
	m, g := groupModel(t, &member{name: "moon-a", replies: []string{"A1"}}, &member{name: "moon-b", replies: []string{"B1"}})
	typeText(m, "/open")
	m.Update(press("enter")) // picks /open-group and starts asking
	if out := frame(m); !strings.Contains(out, "/open-group · members") || !strings.Contains(out, "[ ] @moon-a") {
		t.Fatalf("no members multi-select:\n%s", out)
	}
	m.Update(keySpace)
	m.Update(press("enter")) // one moon isn't enough
	if !strings.Contains(frame(m), "pick at least two moons") {
		t.Errorf("one member accepted:\n%s", frame(m))
	}
	m.Update(keyDown)
	m.Update(keySpace)
	m.Update(press("enter"))
	if out := frame(m); !strings.Contains(out, "/open-group · topic") {
		t.Fatalf("no topic prompt:\n%s", out)
	}
	typeText(m, "naming things")
	m.Update(press("enter"))
	pump(t, m, g, atLimit) // let it finish so the temp dir can be removed
	list := g.List()
	if len(list) != 1 || list[0].Topic != "naming things" || strings.Join(list[0].Members, ",") != "moon-a,moon-b" {
		t.Fatalf("group %+v", list)
	}
}

func TestGroupAsksOnlyForWhatIsMissing(t *testing.T) {
	m, g := groupModel(t, &member{name: "moon-a", replies: []string{"A1"}}, &member{name: "moon-b", replies: []string{"B1"}})
	command(m, `/group "naming" @moon-a --max-turns 2`)
	if out := frame(m); !strings.Contains(out, "/group · members") {
		t.Fatalf("not asked for members:\n%s", out)
	}
	m.Update(keyDown)
	m.Update(keySpace) // moon-b; moon-a was given
	m.Update(press("enter"))
	pump(t, m, g, atLimit)
	info := g.List()[0]
	if info.Topic != "naming" || info.Limits.MaxTurns != 2 || len(info.Members) != 2 {
		t.Errorf("group %+v", info)
	}
}

// Descriptions and argument names go through i18n.T as variables, which the
// i18n catalog check can't see; this checks them.
func TestPaletteTextIsTranslated(t *testing.T) {
	i18n.Set(i18n.Portuguese)
	defer i18n.Set(i18n.English)
	for name, info := range commandInfos {
		if i18n.T(info.desc) == info.desc {
			t.Errorf("/%s description %q has no pt-BR entry", name, info.desc)
		}
		for _, a := range info.args {
			if tr := i18n.T(a.Name); tr == a.Name && a.Name != "moon" {
				t.Errorf("/%s argument %q has no pt-BR entry", name, a.Name)
			}
		}
	}
}

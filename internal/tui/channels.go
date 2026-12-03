package tui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/atlana-ai-hq/atlana-moons/internal/bus"
	"github.com/atlana-ai-hq/atlana-moons/internal/i18n"
	"github.com/atlana-ai-hq/atlana-moons/internal/moonspec"
)

// Channels is what the TUI needs from the bus (*bus.Bus implements it).
type Channels interface {
	Channels() []moonspec.Channel
	Members(ch string) []string
	History(ch string) ([]bus.ChannelMsg, error)
	Invite(moon, ch string) error
	Post(ch string, m bus.ChannelMsg) error
	Subscribe(ch string) (<-chan bus.ChannelMsg, func())
}

// ChannelPostMsg carries a live channel post into Update.
type ChannelPostMsg struct {
	Channel string
	Msg     bus.ChannelMsg
}

// WithChannels shows the bus's channels in the sidebar, under the moons.
func WithChannels(c Channels) Option { return func(m *Model) { m.bus = c } }

func init() {
	registerCommand("channel", "/channel <#name>", func(m *Model, args []string) error {
		if len(args) != 1 || !strings.HasPrefix(args[0], "#") {
			return usageErr(commands["channel"])
		}
		if !m.selectChannel(args[0]) {
			return i18n.Errorf("channel %s isn't declared in moons.yaml", args[0])
		}
		return nil
	})
	registerCommand("invite", "/invite @moon #channel", func(m *Model, args []string) error {
		if len(args) != 2 || !strings.HasPrefix(args[0], "@") || !strings.HasPrefix(args[1], "#") {
			return usageErr(commands["invite"])
		}
		if m.bus == nil {
			return i18n.Errorf("channel %s isn't declared in moons.yaml", args[1])
		}
		name, ch := strings.TrimPrefix(args[0], "@"), args[1]
		if err := m.bus.Invite(name, ch); err != nil {
			return err
		}
		msg := i18n.Sprintf("%s joined %s", name, ch)
		m.note(ch, roleNote, msg)
		if cur := m.currentName(); cur != ch {
			m.note(cur, roleNote, msg)
		}
		return nil
	})
}

// feed is a channel's view: posts and local notes, in order.
type feed struct {
	items  []feedItem
	lastTS time.Time // the newest post shown
}

type feedItem struct {
	role role   // roleMoon for a post, roleNote or roleError
	from string // "<author> · <kind>" for a post
	text string
}

func postItem(p bus.ChannelMsg) feedItem {
	return feedItem{role: roleMoon, from: p.From + " · " + string(p.Kind), text: p.Text}
}

// channelNote adds a note to a channel's feed; false if name isn't a channel.
func (m *Model) channelNote(name string, r role, text string) bool {
	f := m.feeds[name]
	if f == nil {
		return false
	}
	f.items = append(f.items, feedItem{role: r, text: text})
	if name == m.currentName() {
		m.refresh()
	}
	return true
}

// loadChannels subscribes to every channel and loads its history.
func (m *Model) loadChannels() {
	if m.bus == nil {
		return
	}
	m.channels = m.bus.Channels()
	m.subs = map[string]<-chan bus.ChannelMsg{}
	m.feeds = map[string]*feed{}
	for _, c := range m.channels {
		sub, _ := m.bus.Subscribe(c.Name) // ends with the process
		m.subs[c.Name] = sub
		f := &feed{}
		hist, err := m.bus.History(c.Name)
		if err != nil {
			f.items = append(f.items, feedItem{role: roleError, text: err.Error()})
		}
		for _, p := range hist {
			f.items = append(f.items, postItem(p))
			f.lastTS = p.TS
			m.onProposal(c.Name, p, false)
		}
		m.feeds[c.Name] = f
	}
}

func listenChannel(name string, sub <-chan bus.ChannelMsg) tea.Cmd {
	return func() tea.Msg {
		p, ok := <-sub
		if !ok {
			return nil
		}
		return ChannelPostMsg{Channel: name, Msg: p}
	}
}

func (m *Model) channelCmds() []tea.Cmd {
	var cmds []tea.Cmd
	for _, c := range m.channels {
		cmds = append(cmds, listenChannel(c.Name, m.subs[c.Name]))
	}
	return cmds
}

func (m *Model) onChannelPost(msg ChannelPostMsg) tea.Cmd {
	if f := m.feeds[msg.Channel]; f != nil && msg.Msg.TS.After(f.lastTS) {
		f.items = append(f.items, postItem(msg.Msg))
		f.lastTS = msg.Msg.TS
		m.onProposal(msg.Channel, msg.Msg, true)
		if msg.Channel == m.currentName() {
			m.refresh()
		}
	}
	if sub := m.subs[msg.Channel]; sub != nil {
		return listenChannel(msg.Channel, sub)
	}
	return nil
}

// currentChannel returns the selected channel, if a channel is selected.
func (m *Model) currentChannel() (moonspec.Channel, bool) {
	i := m.sel - len(m.moons)
	if i < 0 || i >= len(m.channels) {
		return moonspec.Channel{}, false
	}
	return m.channels[i], true
}

func (m *Model) selectChannel(name string) bool {
	for i, c := range m.channels {
		if c.Name == name {
			m.selectMoon(len(m.moons) + i)
			return true
		}
	}
	return false
}

// SelectChannel selects a channel by name (used by tests and the app).
func (m *Model) SelectChannel(name string) { m.selectChannel(name) }

// postToChannel sends the prompt to the selected channel as the user.
func (m *Model) postToChannel(ch, text string) {
	if err := m.bus.Post(ch, bus.ChannelMsg{From: bus.User, Kind: bus.KindMessage, Text: text}); err != nil {
		m.note(ch, roleError, err.Error())
		return
	}
	m.ta.Reset()
}

// channelContent renders the selected channel: purpose, members, messages.
func (m *Model) channelContent(c moonspec.Channel) string {
	wrap := lipgloss.NewStyle().Width(m.vp.Width())
	var b strings.Builder
	head := c.Name
	if c.Purpose != "" {
		head += " · " + c.Purpose
	}
	head = cleanText(head)
	b.WriteString(lipgloss.NewStyle().Bold(true).Render(head) + "\n")
	members := m.bus.Members(c.Name)
	list := cleanText(strings.Join(members, ", "))
	if list == "" {
		list = i18n.T("none")
	}
	b.WriteString(styleFaint.Render(wrap.Render(i18n.Sprintf("members: %s", list))) + "\n\n")
	f := m.feeds[c.Name]
	if len(f.items) == 0 {
		b.WriteString(styleNote.Render("· "+i18n.T("no messages yet")) + "\n")
	}
	for _, e := range f.items {
		e.from, e.text = cleanText(e.from), cleanText(e.text)
		switch e.role {
		case roleMoon:
			b.WriteString(styleMoon.Render(e.from) + "\n" + wrap.Render(e.text) + "\n\n")
		case roleNote:
			b.WriteString(styleNote.Render(wrap.Render("· "+e.text)) + "\n\n")
		case roleError:
			b.WriteString(styleError.Render(wrap.Render("✗ "+e.text)) + "\n\n")
		}
	}
	return b.String()
}

func (m *Model) channelSidebar() string {
	if len(m.channels) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\n" + styleHeading.Render(i18n.T("Channels")) + "\n")
	for i, c := range m.channels {
		line := cleanText(c.Name)
		if lipgloss.Width(line) > sidebarWidth-4 {
			line = line[:sidebarWidth-5] + "…"
		}
		if len(m.moons)+i == m.sel {
			line = styleSel.Render(line)
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func (m *Model) channelStatus(c moonspec.Channel) string {
	return styleStatus.Width(m.width).Render(fmt.Sprintf(" %s · %s", c.Name,
		i18n.Sprintf("members: %d", len(m.bus.Members(c.Name)))))
}

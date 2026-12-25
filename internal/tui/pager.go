package tui

import tea "charm.land/bubbletea/v2"

// pager is a long text read in pages, as the person scrolls past what there
// is. The view around it draws the lines and asks for the pages.
type pager struct {
	gen     int // of the last request; an answer to an older one is dropped
	loading bool
	have    bool
	toEnd   bool // End was pressed: read on until the last page
	next    int  // where the next page starts; 0 for none
	text    string
	err     string
	top     int
	lines   []string // drawn for lineW
	lineW   int
}

// ask sends the request for a page; read returns its message.
func (m *Model) ask(p *pager, read func(gen int) tea.Msg) {
	m.shell.gen++
	p.gen, p.loading, p.err, p.lines = m.shell.gen, true, "", nil
	gen := p.gen
	m.after = append(m.after, func() tea.Msg { return read(gen) })
}

// answered takes the end of a request; false for one that failed.
func (p *pager) answered(err error) bool {
	p.loading, p.lines = false, nil
	if err != nil {
		p.err, p.toEnd = err.Error(), false
	}
	return err == nil
}

// add takes a page. A restart is the first one of another text.
func (p *pager) add(text string, next int, restart bool) {
	if restart {
		p.text, p.top, p.toEnd = "", 0, false
	}
	p.have, p.next = true, next
	p.text += text
}

// body is the text read so far. While End reads a very long one, each page
// would draw all of it again, so it waits for the last.
func (p *pager) body(w int) []string {
	if p.text == "" || p.toEnd && p.next > 0 && len(p.text) > 256<<10 {
		return nil
	}
	return quoted(p.text, w)
}

// pagerEnd is the last scroll position.
func (m *Model) pagerEnd(draw func(w int) []string) int {
	w, h := m.bodySize()
	return max(len(draw(w-2))-(h-2), 0)
}

// settle goes on to the end after a page, if End was pressed.
func (m *Model) settle(p *pager, draw func(w int) []string, more func()) {
	switch {
	case p.toEnd && p.next > 0:
		more()
	case p.toEnd:
		p.toEnd, p.top = false, m.pagerEnd(draw)
	}
}

// pagerKey scrolls, and reads on with more when there is no text left below.
func (m *Model) pagerKey(p *pager, k string, draw func(w int) []string, more func()) {
	_, h := m.bodySize()
	step := map[string]int{"up": -1, "down": 1, "pgup": -max(h-3, 1), "pgdown": max(h-3, 1)}[k]
	end := m.pagerEnd(draw)
	left := p.have && p.next > 0 || p.err != ""
	switch k {
	case "esc":
		m.closeTop()
		return
	case "home":
		p.top, p.toEnd = 0, false
		return
	case "end":
		p.top = end
		if left || p.loading {
			p.toEnd = true
		}
	case "up", "pgup":
		p.toEnd = false
	case "down", "pgdown":
	default:
		return
	}
	if left && !p.loading && (k == "end" || step > 0 && p.top+step > end) {
		more()
	}
	p.top = max(min(p.top+step, end), 0)
}

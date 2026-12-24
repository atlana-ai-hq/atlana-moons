// Package usage builds the token usage report (US-13) from the records the
// app already writes: each moon's and each task's log.jsonl, each channel's
// usage.jsonl and each group's group.json and transcript.jsonl. Nothing new is stored.
package usage

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/atlana-ai-hq/atlana-moons/internal/store"
)

// By is how a report is grouped.
type By string

const (
	ByMoon    By = "moon"
	ByChannel By = "channel"
	ByGroup   By = "group"
	// ByModel splits each moon's tokens by the model that used them, for
	// moons with backup models (US-22). Usage recorded without a model is
	// the moon's own model.
	ByModel By = "model"
)

// OwnModel is the model name of usage recorded without one.
const OwnModel = "own model"

// Row is one line of a report. Cost is only known when every record in
// the row reported it.
type Row struct {
	Name      string  `json:"name"`
	Label     string  `json:"label,omitempty"` // a group's topic
	In        int     `json:"in"`
	Cached    int     `json:"cached"` // the part of In read from the provider's cache
	Out       int     `json:"out"`
	CostUSD   float64 `json:"cost_usd"`
	CostKnown bool    `json:"cost_known"`
	Records   int     `json:"records"`
}

// Tokens is In + Out.
func (r Row) Tokens() int { return r.In + r.Out }

type entry struct {
	ts    time.Time
	moon  string
	ch    string
	group string
	u     store.Usage
}

// Report aggregates the records under dirs (state folders), grouped by by,
// keeping those at or after since (zero: everything). Rows are sorted by
// tokens, largest first. Missing folders or files are no usage.
func Report(dirs []string, by By, since time.Time) ([]Row, error) {
	var es []entry
	topics := map[string]string{}
	seen := map[string]bool{}
	for _, d := range dirs {
		d = filepath.Clean(d)
		if seen[d] {
			continue
		}
		seen[d] = true
		e, err := read(d, topics)
		if err != nil {
			return nil, err
		}
		es = append(es, e...)
	}
	if by == ByModel {
		es = splitByModel(es)
	}
	rows := map[string]*Row{}
	for _, e := range es {
		if !since.IsZero() && e.ts.Before(since) {
			continue
		}
		key := ""
		switch by {
		case ByChannel:
			key = e.ch
		case ByGroup:
			key = e.group
		case ByModel:
			key = e.moon
			if e.moon != "" {
				m := e.u.Model
				if m == "" {
					m = OwnModel
				}
				key = e.moon + " · " + m
			}
		default:
			key = e.moon
		}
		if key == "" {
			continue
		}
		r := rows[key]
		if r == nil {
			r = &Row{Name: key, Label: topics[key], CostKnown: true}
			if by != ByGroup {
				r.Label = ""
			}
			rows[key] = r
		}
		r.In += e.u.In
		r.Cached += e.u.Cached
		r.Out += e.u.Out
		r.CostUSD += e.u.CostUSD
		r.CostKnown = r.CostKnown && e.u.CostUSD > 0
		r.Records++
	}
	out := make([]Row, 0, len(rows))
	for _, r := range rows {
		if !r.CostKnown {
			r.CostUSD = 0
		}
		out = append(out, *r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Tokens() != out[j].Tokens() {
			return out[i].Tokens() > out[j].Tokens()
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// splitByModel turns each record that tried backup models into one entry
// per model: the models tried first and the one that answered.
func splitByModel(es []entry) []entry {
	out := make([]entry, 0, len(es))
	for _, e := range es {
		own := e.u
		own.Tried = nil
		for _, t := range e.u.Tried {
			own.In, own.Out, own.Cached, own.CostUSD = own.In-t.In, own.Out-t.Out, own.Cached-t.Cached, own.CostUSD-t.CostUSD
			te := e
			te.u = t
			out = append(out, te)
		}
		e.u = own
		out = append(out, e)
	}
	return out
}

func read(dir string, topics map[string]string) ([]entry, error) {
	var es []entry
	logs, _ := filepath.Glob(filepath.Join(dir, "moons", "*", "log.jsonl"))
	for _, p := range logs {
		name := filepath.Base(filepath.Dir(p))
		err := lines(p, func(b []byte) {
			var r store.Record
			if json.Unmarshal(b, &r) == nil && r.Usage != nil {
				es = append(es, entry{ts: r.TS, moon: name, u: *r.Usage})
			}
		})
		if err != nil {
			return nil, err
		}
	}
	// A task's turns count for the moon that did it. A task on a remote worker
	// has no log here, and removing a task's folder removes its usage.
	tasks, _ := filepath.Glob(filepath.Join(dir, "tasks", "*", "log.jsonl"))
	for _, p := range tasks {
		name := taskMoon(filepath.Dir(p))
		err := lines(p, func(b []byte) {
			var r store.Record
			if json.Unmarshal(b, &r) == nil && r.Usage != nil {
				es = append(es, entry{ts: r.TS, moon: name, u: *r.Usage})
			}
		})
		if err != nil {
			return nil, err
		}
	}
	chans, _ := filepath.Glob(filepath.Join(dir, "channels", "*.usage.jsonl"))
	for _, p := range chans {
		ch := "#" + strings.TrimSuffix(filepath.Base(p), ".usage.jsonl")
		err := lines(p, func(b []byte) {
			var r store.ChannelUsage
			if json.Unmarshal(b, &r) == nil {
				es = append(es, entry{ts: r.TS, moon: r.Moon, ch: ch, u: r.Usage})
			}
		})
		if err != nil {
			return nil, err
		}
	}
	groups, _ := filepath.Glob(filepath.Join(dir, "groups", "*", "group.json"))
	for _, p := range groups {
		ge, err := readGroup(filepath.Dir(p), topics)
		if err != nil {
			return nil, err
		}
		es = append(es, ge...)
	}
	return es, nil
}

// taskMoon is the moon a task's folder names, else the task's ID: its tokens
// were used all the same.
func taskMoon(dir string) string {
	var t struct {
		Moon string `json:"moon"`
	}
	b, err := os.ReadFile(filepath.Join(dir, "task.json"))
	if err != nil || json.Unmarshal(b, &t) != nil || t.Moon == "" {
		return filepath.Base(dir)
	}
	return t.Moon
}

// group.json and transcript.jsonl, read here without importing package group.
type groupFile struct {
	ID       string     `json:"id"`
	Topic    string     `json:"topic"`
	Members  []string   `json:"members"`
	OpenedAt time.Time  `json:"opened_at"`
	ClosedAt *time.Time `json:"closed_at"`
	Usage    groupUsage `json:"usage"`
}

type turnLine struct {
	TS    time.Time  `json:"ts"`
	From  string     `json:"from"`
	Usage groupUsage `json:"usage"`
}

// groupUsage is a usage record as package group writes it: provider.Usage
// with no JSON tags ("In", "CostUSD"). The field names match those keys
// case-insensitively; cost_usd is also read, as store.Usage writes it.
type groupUsage struct {
	In, Out, Cached int
	CostUSD         float64
	CostSnake       float64 `json:"cost_usd"`
}

func (g groupUsage) store() store.Usage {
	cost := g.CostUSD
	if cost == 0 {
		cost = g.CostSnake
	}
	return store.Usage{In: g.In, Out: g.Out, Cached: g.Cached, CostUSD: cost}
}

// readGroup charges each turn to its moon and to the group. What the group
// used beyond its turns (the decision summary) is charged to the group
// and to its first member (whose provider writes it), at the time it closed.
func readGroup(dir string, topics map[string]string) ([]entry, error) {
	b, err := os.ReadFile(filepath.Join(dir, "group.json"))
	if err != nil {
		return nil, err
	}
	var g groupFile
	if json.Unmarshal(b, &g) != nil || g.ID == "" {
		return nil, nil
	}
	topics[g.ID] = g.Topic
	var es []entry
	var turns store.Usage
	err = lines(filepath.Join(dir, "transcript.jsonl"), func(b []byte) {
		var t turnLine
		if json.Unmarshal(b, &t) == nil {
			u := t.Usage.store()
			es = append(es, entry{ts: t.TS, moon: t.From, group: g.ID, u: u})
			turns.In += u.In
			turns.Cached += u.Cached
			turns.Out += u.Out
			turns.CostUSD += u.CostUSD
		}
	})
	if err != nil {
		return nil, err
	}
	total := g.Usage.store()
	rest := store.Usage{In: total.In - turns.In, Cached: max(total.Cached-turns.Cached, 0), Out: total.Out - turns.Out, CostUSD: max(total.CostUSD-turns.CostUSD, 0)}
	if rest.In > 0 || rest.Out > 0 || rest.Cached > 0 {
		ts := g.OpenedAt
		if g.ClosedAt != nil {
			ts = *g.ClosedAt
		}
		first := ""
		if len(g.Members) > 0 {
			first = g.Members[0]
		}
		es = append(es, entry{ts: ts, moon: first, group: g.ID, u: rest})
	}
	return es, nil
}

// lines calls fn for each line of a JSONL file; a missing file has none.
func lines(path string, fn func([]byte)) error {
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for sc.Scan() {
		fn(sc.Bytes())
	}
	return sc.Err()
}

// ParseSince reads "7d", "12h", "30m" or a date (2006-01-02) relative to now.
func ParseSince(s string, now time.Time) (time.Time, bool) {
	if s == "" {
		return time.Time{}, true
	}
	if t, err := time.ParseInLocation("2006-01-02", s, now.Location()); err == nil {
		return t, true
	}
	if n, ok := strings.CutSuffix(s, "d"); ok {
		if d, err := time.ParseDuration(n + "h"); err == nil && d > 0 {
			return now.Add(-24 * d), true
		}
		return time.Time{}, false
	}
	if d, err := time.ParseDuration(s); err == nil && d > 0 {
		return now.Add(-d), true
	}
	return time.Time{}, false
}

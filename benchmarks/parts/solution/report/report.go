// Package report writes stock lists for people.
package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"example.com/stock"
)

// Lines has one line for each item, in the order given.
func Lines(items []stock.Item) string {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "%s (%s): %d\n", it.Name, it.Place, it.Qty)
	}
	return b.String()
}

// ErrBy: Options.By is neither place nor name.
var ErrBy = errors.New("group by place or name")

// Options says how Summary groups and writes.
type Options struct {
	By   string // "place" or "name"
	JSON bool
}

type group struct {
	Name string `json:"name"`
	Qty  int    `json:"qty"`
}

// Summary writes the total of each group, the largest first, and of them all.
func Summary(w io.Writer, items []stock.Item, o Options) error {
	if o.By != "place" && o.By != "name" {
		return ErrBy
	}
	sums, total := map[string]int{}, 0
	for _, it := range items {
		name := it.Name
		if o.By == "place" {
			name = it.Place
		}
		if name == "" {
			name = "(none)"
		}
		sums[name] += it.Qty
		total += it.Qty
	}
	groups := []group{}
	for name, qty := range sums {
		groups = append(groups, group{name, qty})
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Qty != groups[j].Qty {
			return groups[i].Qty > groups[j].Qty
		}
		return groups[i].Name < groups[j].Name
	})
	if o.JSON {
		return json.NewEncoder(w).Encode(struct {
			Groups []group `json:"groups"`
			Total  int     `json:"total"`
		}{groups, total})
	}
	rows := append(groups, group{"total", total})
	names, qtys := 0, 0
	for _, g := range rows {
		names = max(names, utf8.RuneCountInString(g.Name))
		qtys = max(qtys, len(strconv.Itoa(g.Qty)))
	}
	var b strings.Builder
	for _, g := range rows {
		fmt.Fprintf(&b, "%s%s  %*d\n", g.Name, strings.Repeat(" ", names-utf8.RuneCountInString(g.Name)), qtys, g.Qty)
	}
	_, err := io.WriteString(w, b.String())
	return err
}

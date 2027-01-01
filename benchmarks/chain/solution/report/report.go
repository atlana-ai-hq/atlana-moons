// Package report writes stock lists for people.
package report

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"example.com/stock"
	"example.com/stock/csvin"
)

// Lines has one line for each item, in the order given.
func Lines(items []stock.Item) string {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "%s (%s): %d\n", it.Name, it.Place, it.Qty)
	}
	return b.String()
}

// Imported writes how an import went: the totals, then each problem in the
// order of the file's lines.
func Imported(w io.Writer, r csvin.Result) error {
	total := 0
	for _, it := range r.Items {
		total += it.Qty
	}
	var b strings.Builder
	fmt.Fprintf(&b, "items: %d\nquantity: %d\nproblems: %d\n", len(r.Items), total, len(r.Problems))
	problems := append([]csvin.Problem(nil), r.Problems...)
	sort.SliceStable(problems, func(i, j int) bool { return problems[i].Line < problems[j].Line })
	for _, p := range problems {
		fmt.Fprintf(&b, "  line %d: %s\n", p.Line, strings.NewReplacer("\r\n", " ", "\n", " ", "\r", " ").Replace(p.Reason))
	}
	_, err := io.WriteString(w, b.String())
	return err
}

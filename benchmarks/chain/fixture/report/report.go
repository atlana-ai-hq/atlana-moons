// Package report writes stock lists for people.
package report

import (
	"fmt"
	"strings"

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

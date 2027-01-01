// Package csvin reads stock lists from CSV files.
package csvin

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"

	"example.com/stock"
)

// Read reads rows of name, place and quantity, in that order and without a
// header. It stops at the first row it can't use.
func Read(r io.Reader) ([]stock.Item, error) {
	rows, err := csv.NewReader(r).ReadAll()
	if err != nil {
		return nil, err
	}
	var out []stock.Item
	for i, row := range rows {
		if len(row) != 3 {
			return nil, fmt.Errorf("row %d has %d fields, want 3", i+1, len(row))
		}
		qty, err := strconv.Atoi(row[2])
		if err != nil {
			return nil, fmt.Errorf("row %d: %w", i+1, err)
		}
		out = append(out, stock.Item{Name: row[0], Place: row[1], Qty: qty})
	}
	return out, nil
}

// Package csvin reads stock lists from CSV files.
package csvin

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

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

// ErrHeader: the first row doesn't name the columns name, place and qty.
var ErrHeader = errors.New("the first row must name the columns name, place and qty")

// Result is what Import read, and the rows it left out.
type Result struct {
	Items    []stock.Item
	Problems []Problem
}

// Problem is a row that was left out.
type Problem struct {
	Line   int // where the row starts in the file
	Reason string
}

// Import reads a list exported from a spreadsheet, with a header row.
func Import(r io.Reader) (Result, error) {
	in := bufio.NewReader(r)
	if b, _ := in.Peek(3); string(b) == "\ufeff" {
		_, _ = in.Discard(3)
	}
	all, err := io.ReadAll(in)
	if err != nil {
		return Result{}, err
	}
	text := string(all)
	header, _, _ := strings.Cut(text, "\n")
	cr := csv.NewReader(strings.NewReader(text))
	cr.FieldsPerRecord = -1
	if strings.Contains(header, ";") {
		cr.Comma = ';'
	}
	head, err := cr.Read()
	if err == io.EOF {
		return Result{}, ErrHeader
	}
	if err != nil {
		return Result{}, err
	}
	col := map[string]int{}
	for i, h := range head {
		col[strings.ToLower(strings.TrimSpace(h))] = i
	}
	for _, want := range []string{"name", "place", "qty"} {
		if _, ok := col[want]; !ok {
			return Result{}, ErrHeader
		}
	}
	var res Result
	type key struct{ name, place string }
	at := map[key]int{}
	for {
		row, err := cr.Read()
		if err == io.EOF {
			return res, nil
		}
		if err != nil {
			return Result{}, err
		}
		line, _ := cr.FieldPos(0)
		skip := func(format string, args ...any) {
			res.Problems = append(res.Problems, Problem{Line: line, Reason: fmt.Sprintf(format, args...)})
		}
		if len(row) != len(head) {
			skip("%d fields, want %d", len(row), len(head))
			continue
		}
		get := func(name string) string { return strings.TrimSpace(row[col[name]]) }
		k := key{get("name"), get("place")}
		qty, err := strconv.Atoi(get("qty"))
		switch {
		case k.name == "":
			skip("no name")
		case err != nil || qty < 0:
			skip("the quantity %q isn't a whole number of 0 or more", get("qty"))
		default:
			if i, ok := at[k]; ok {
				res.Items[i].Qty += qty
				continue
			}
			at[k] = len(res.Items)
			res.Items = append(res.Items, stock.Item{Name: k.name, Place: k.place, Qty: qty})
		}
	}
}

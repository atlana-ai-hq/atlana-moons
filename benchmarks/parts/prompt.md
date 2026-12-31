Two additions to this stock module. They share only `stock.Item`, which stays as it is, and so do the functions that exist today.

**1. In package `csvin`, read files that people export from a spreadsheet:** `Import(r io.Reader) (Result, error)`, with `type Result struct { Items []stock.Item; Problems []Problem }` and `type Problem struct { Line int; Reason string }`.

- The first row is a header. The separator is a comma or a semicolon, whichever the header row uses.
- Columns are found by name: `name`, `place` and `qty`, in any order and in upper or lower case, with spaces around them ignored. Other columns are ignored. When one of the three is missing, return the new error `ErrHeader`; an empty file is the same.
- Spaces around a value are ignored.
- A row with a different number of fields than the header, an empty name, or a quantity that isn't a whole number of 0 or more is left out and listed in `Problems`, with the line of the file where the row starts. The other rows are still read. An empty place is fine.
- When a name and place come up again, add the quantities together in the first one's position.
- A UTF-8 byte order mark at the start is ignored. Broken quotes make the whole file an error.

**2. In package `report`, write totals:** `Summary(w io.Writer, items []stock.Item, o Options) error`, with `type Options struct { By string; JSON bool }`.

- `By` is `"place"` or `"name"`: what to group by. Anything else returns the new error `ErrBy`, and nothing is written.
- Groups are sorted by quantity, largest first, then by name from A to Z. A group with an empty name is shown as `(none)`.
- As text, names are aligned to the left and quantities to the right, with two spaces between the columns, and a last line has the total. Widths count characters, not bytes:

```
attic   12
café     3
total   15
```

- As JSON, one line: `{"groups":[{"name":"attic","qty":12},{"name":"café","qty":3}],"total":15}`. With no items, `groups` is `[]`.
- An error from `w` is returned.

Write tests for it, don't weaken the existing ones, and run `gofmt -l .`, `go vet ./...` and `go test ./...`. Don't commit. Then review your diff and end with a short PR description: what changed, the decisions you made and the test results.

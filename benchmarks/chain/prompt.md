Two additions to this stock module. The functions that exist today stay as they are, and so does `stock.Item`.

**1. In package `csvin`, read files that people export from a spreadsheet:** `Import(r io.Reader) (Result, error)`, with `type Result struct { Items []stock.Item; Problems []Problem }` and `type Problem struct { Line int; Reason string }`.

- The first row is a header. The separator is a comma or a semicolon, whichever the header row uses.
- Columns are found by name: `name`, `place` and `qty`, in any order and in upper or lower case, with spaces around them ignored. Other columns are ignored. When one of the three is missing, return the new error `ErrHeader`; an empty file is the same.
- Spaces around a value are ignored.
- A row with a different number of fields than the header, an empty name, or a quantity that isn't a whole number of 0 or more is left out and listed in `Problems`, with the line of the file where the row starts. The other rows are still read. An empty place is fine.
- When a name and place come up again, add the quantities together in the first one's position.
- A UTF-8 byte order mark at the start is ignored. Broken quotes make the whole file an error.

**2. In package `report`, tell a person how an import went:** `Imported(w io.Writer, r csvin.Result) error`, with the `Result` of part 1.

- Three lines with the number of items, their quantities added together, and the number of problems. Then one line for each problem, with two spaces before it, in the order of their lines in the file:

```
items: 2
quantity: 15
problems: 1
  line 4: the quantity isn't a whole number
```

- The reason is written as `csvin` gives it. If it has line breaks, each becomes a space.
- `r` isn't changed, and an error from `w` is returned.
- One of its tests runs `csvin.Import` on a small file and checks what `Imported` writes for it.

Write tests for it, don't weaken the existing ones, and run `gofmt -l .`, `go vet ./...` and `go test ./...`. Don't commit. Then review your diff and end with a short PR description: what changed, the decisions you made and the test results.

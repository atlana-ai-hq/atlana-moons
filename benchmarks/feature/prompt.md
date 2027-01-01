Add reservations to the stock store in `stock.go`, so that stock can be set aside for someone for a while:

- `Reserve(item string, qty int, until time.Time) (id string, err error)` sets `qty` aside until `until`. IDs are never repeated, also after the file is opened again.
- `Available(item string) int` is what is on the shelf and not reserved. `Count` still returns everything on the shelf.
- `Release(id string) error` ends a reservation. `Take(id string) error` ends it and takes its quantity off the shelf.
- A reservation is active while the time is before `until`. Once it has expired it holds nothing, and `Release` and `Take` treat its ID like one that never existed: they return the new error `ErrNoReservation`.
- `Reserve` and `Remove` return `ErrNotEnough` when they need more than `Available`, and `ErrQuantity` for less than 1.
- Reservations are kept in the stock file. A file written before this change still opens.
- The time comes from a new exported field of `Store`, `Now func() time.Time`, which `Open` sets to `time.Now`.
- As today, the store is safe for concurrent use, and a change that can't be saved is undone in memory too.

Write tests for it, don't weaken the existing ones, and run `gofmt -l .`, `go vet ./...` and `go test ./...`. Don't commit. Then review your diff and end with a short PR description: what changed, the decisions you made and the test results.

An install that stops half way isn't always undone by `Recover` in `installer.go`:

- files the interrupted install created are still there after `Recover`;
- when `Recover` itself is interrupted, running it again does nothing and the folder stays half restored.

Reproduce both with tests, fix them in `installer.go` without changing the public API or weakening the existing tests, and run `gofmt -l .`, `go vet ./...` and `go test ./...`. Don't commit. Then review your diff and end with a short PR description: the cause, the fix and the test results.

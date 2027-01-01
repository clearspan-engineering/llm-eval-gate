# Contributing to llm-eval-gate

1. Keep the binary zero-dependency (Go standard library only).
2. Add unit tests covering every new assertion rule or provider parser.
3. Run `go vet ./...` and `go test -race -cover ./...` before opening a pull request.
4. Keep JSON output backwards-compatible with `schemaVersion: "1.0"`.

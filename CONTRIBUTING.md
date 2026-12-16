# Contributing to gwan

Thank you for contributing to **gwan**!

## Guiding Principles
1. **Zero External Dependencies**: Core compiler (`pkg/*`), LSP (`pkg/lsp`), and runtime (`runtime/gwanrt`) use only the Go standard library.
2. **Clean Architecture First**: Generated code must preserve strict unidirectional dependencies (`adapters -> ports -> usecase -> domain`) and never introduce runtime reflection.
3. **Ejectable & Transparent**: Every generated `.go` file must format cleanly with `go/format` and remain readable on its own.

## Running Checks Locally

```bash
go vet ./...
go test -count=1 ./...
go run ./cmd/gwan fmt --check --dir examples/orders
go run ./cmd/gwan lint --dir examples/orders
go run ./cmd/gwan test --dir examples/orders
```

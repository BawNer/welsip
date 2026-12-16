# welsip

**welsip** is a zero-dependency **AOT backend compiler and Single-File Component (`.wsp`) specification** for Go. Each endpoint lives in one readable `.wsp` file (`<route>`, `<contract>`, `<usecase>`) and compiles ahead of time into strict **Clean Architecture** Go code (`adapters -> ports -> usecase -> domain`) with zero runtime reflection, static routing, zero-alloc validation/JSON codecs, and safe `welsip eject` back to plain Go at any time.

Standard Go (`"edition": "pure-go"`) is the default inside `<domain>`, `<usecase>`, and `<test>` blocks — no custom language on top of Go is required.

```html
<!-- features/orders/get.wsp -->
<route method="GET" path="/api/v1/orders/{id}" status="200" cache="30s" />

<contract>
  input {
    ID string @from("path.id") @validate("required")
  }
  output {
    Order *domain.Order
  }
</contract>

<usecase>
  orders := inject[ports.OrdersRepo]()

  @trace("orders.get")
  func Execute(ctx context.Context, in Input) (Output, error) {
    order, err := orders.GetByID(ctx, in.ID)
    if err != nil {
      return Output{}, err
    }
    if order == nil {
      return Output{}, domain.ErrOrderNotFound
    }
    return Output{Order: order}, nil
  }
</usecase>
```

## Core Architecture & Guarantees

1. **AOT Codegen Over Reflection**:
   - **Static HTTP Router (`httpstd`)**: compiles routes into a specialized `switch`/prefix matcher with path params, `HEAD` support, `405 Allow`, JSON fallbacks, and optional edge response caching (`ETag` + `304`).
   - **Zero-Reflection JSON & Validation**: generates `AppendJSON` + pooled writers, `UnmarshalJSONBytes` (`JSONScanner` + pooled body reader), and branch-based `Input.Validate()` (`~53 ns / 0 allocs`, no `reflect` anywhere in `welsiprt`).
   - **Direct Go DTOs (`import`)**: reference existing domain structs (`output pkg.Type` or `output []pkg.Type`) and external dependencies (`pgxpool`, `sqlc`, `redis`) directly with `"external": true` providers in `welsip.json`.
2. **Clean Architecture Enforced at Compile Time**:
   - Features (`features/`) and reusable steps (`components/`) cannot cross-couple (`feature -> feature` and cycles `comp A -> comp B -> comp A` fail compilation; `<domain>` cannot import transport/DB).
3. **Standard Go by Default + Safe Escape Hatches**:
   - Standard Go (`"edition": "pure-go"`) is the default; existing tools (`gopls`, Delve, `golangci-lint`, `go test`) work against plain generated Go.
   - `welsip eject` produces standalone compilable Go with zero lock-in.

## Optional Plugins & Opt-In Extensions

- **Plugins (`welsip.json`)**: `httpstd`, `openapi`, `metrics`, `rpc` (Protobuf v3 + `/rpc`), `memstore`, `sqlstore` (lightweight `database/sql` adapter with `SQLTxManager` nested `SAVEPOINT` propagation and `AfterCommit` hooks — or use `pgx`/`sqlc` via `"external": true`).
- **Opt-In Go+ Sugar (`"edition": "2026"`)**: optional syntax toggles (`tryOp`, `async`, `arrow`, `nullish`, `implicitCtx`, `mapper`) if desired per project.

## Performance Snapshot (`benchmarks/README.md`, Apple M1 Pro)

- `GET /orders/{id}`: **`242 ns/op` | `160 B/op` | `3 allocs/op`** (faster than raw `net/http` `610 ns` thanks to AOT `AppendJSON` + static router)
- `POST /orders` (valid JSON + 5-field validation): **`~714 ns/op` | `368 B/op` | `11 allocs/op`** (vs `net/http` `3.2 µs / 1537 B / 29 allocs`)
- In-process `@memo` hit: **`10.1 ns/op` | `0 allocs/op`** (singleton) / **`60.3 ns/op` | `0 allocs/op`** (keyed shards)

## Installation

```bash
# Prebuilt binaries (macOS / Linux)
curl -fsSL https://raw.githubusercontent.com/BawNer/welsip/main/scripts/install.sh | sh

# Or via Go toolchain
go install github.com/BawNer/welsip/cmd/welsip@latest
go install github.com/BawNer/welsip/cmd/welsip-ls@latest   # optional .wsp LSP server (see editors/vscode)
```

## CLI Commands

```bash
welsip init my-api                       # Interactive or scripted (--yes) pure-go project scaffold
welsip new feature users/register        # Scaffold feature (+ component, domain, worker, sql)
welsip fmt --dir examples/orders         # Format .wsp SFC files (--check for CI)
welsip lint --dir examples/orders        # Check Clean Architecture, routes, tx safety, and OpenAPI drift (--openapi)
welsip doctor --dir examples/orders      # Inspect Go toolchain, LSP, config, and project health
welsip build --dir examples/orders       # Compile .wsp files into Clean Architecture Go code
welsip test --dir examples/orders        # Compile <test> blocks & port mocks and run go test
welsip graph --dir examples/orders       # Inspect Clean Architecture dependency graph
welsip migrate status --dir .            # Inspect SQL migration files
welsip dev --dir examples/orders         # Start incremental compiler, HMR proxy, and DevTools (/_welsip/devtools)
welsip eject --dir examples/orders       # Verify standalone generated Go build & print eject guide
welsip completion zsh                    # Generate shell completion (zsh, bash, fish)
welsip version                           # Print version
```

## Go Version Compatibility

- **Zero external dependencies**: compiler, LSP (`welsip-ls`), and runtime (`welsiprt`) use exclusively the Go standard library (`go/ast`, `go/parser`, `go/format`, `net/http`, `database/sql`).
- **Compiles to standard Go**: future Go compiler, GC, and stdlib improvements apply automatically, and `"edition": "pure-go"` guarantees no syntax conflicts.
- **Multi-version CI**: verified across Go 1.24 and latest stable Go in GitHub Actions.

## Documentation

- [Architecture & Compiler Pipeline](docs/ARCHITECTURE.md)
- [Application Components Guide (`components/**/*.wsp`)](docs/COMPONENTS.md)
- [Recommended Project Structure & Anti-Spaghetti Guide](docs/PROJECT_STRUCTURE.md)
- [`.wsp` SFC Syntax Reference](docs/SYNTAX.md)
- [Production Guide (Escape Hatches, Probes, Metrics, Migrations)](docs/PRODUCTION.md)
- [Incremental Embedding & External Adapter Guide (Gin/chi, pgx/sqlc, Redis, CSRF)](docs/EMBEDDING.md)
- [Benchmarks (vs net/http, chi, gin, go-kratos)](benchmarks/README.md)
- [Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md)

## Quickstart (`examples/orders`)

```bash
go run ./cmd/welsip build --dir examples/orders
cd examples/orders && go run ./internal/gen/cmd/server
```

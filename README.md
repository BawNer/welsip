# welsip

**welsip** is a Vue-inspired backend Go framework built around Single-File Components (`.wsp`), a compile-time AST/sugar compiler (`welsipc`) targeting strict Clean Architecture, a Vite/Nuxt-style compile-time plugin pipeline, and a zero-downtime `welsip dev` hot-reload proxy.

Zero external dependencies in the compiler and runtime — pure Go 1.24 standard library.

## Philosophy

1. **Vertical Slices in Source → Clean Architecture on Output**: Each feature lives in a single `.wsp` file (`<route>`, `<contract>`, `<usecase>`, `<store>`). `welsipc` splits and compiles it into strict unidirectional layers (`adapters -> ports -> usecase -> domain`) under `internal/gen/`.
2. **Vue Hybrid Syntax**:
   - Declarative blocks (`<entity>`, `<errors>`, `<route>`, `<contract>`, `<store>`) use a lightweight static DSL for codegen and architecture validation.
   - Code blocks (`<domain>`, `<usecase>`) are a transparent superset of Go with compile-time DI macros (`inject[T]()`) and zero-overhead sugar (`async`/`await`/`await.all`, `?`, `=>`, `.filter`/`.reduce`/`.map`, `??`, `@tx`/`@trace`/`@retry`).
3. **No Reflection Magic**: All DI wiring, validation, routing, and decorators are resolved and generated at compile time.
4. **Source Maps (`//line`) & Safe Eject**: Generated `.go` files include `//line` directives so compiler diagnostics and stack traces point to `.wsp` sources, and `welsip eject` turns a project into standalone Go.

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
welsip init my-api                       # Interactive or scripted (--yes) project scaffold
welsip new feature users/register        # Scaffold feature (+ component, domain, worker, sql)
welsip fmt --dir examples/orders         # Format .wsp SFC files (--check for CI)
welsip lint --dir examples/orders        # Check Clean Architecture, routes, style, and OpenAPI drift (--openapi)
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

- **Zero external dependencies**: compiler, LSP (`welsip-ls`), and runtime (`welsiprt`) rely exclusively on the Go standard library (`go/ast`, `go/parser`, `go/format`, `net/http`, `database/sql`).
- **Compiles to standard Go**: future Go compiler, GC, and stdlib improvements apply automatically.
- **Editions & Sugar Toggles (`welsip.json`)**: `"edition": "2026"` (default) or `"pure-go"`, plus granular `"sugar"` toggles (`tryOp`, `async`, `arrow`, `nullish`, `implicitCtx`, `mapper`) protect existing codebases if future Go releases introduce overlapping syntax.
- **Multi-version CI**: tested across Go 1.24 and latest stable Go in GitHub Actions.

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

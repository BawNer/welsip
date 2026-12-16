# gwan

**gwan** is a Vue-inspired backend Go framework built around Single-File Components (`.gwan`), a compile-time AST/sugar compiler (`gwanc`) targeting strict Clean Architecture, a Vite/Nuxt-style compile-time plugin pipeline, and a zero-downtime `gwan dev` hot-reload proxy.

Zero external dependencies in the compiler and runtime — pure Go 1.24 standard library.

## Philosophy

1. **Vertical Slices in Source → Clean Architecture on Output**: Each feature lives in a single `.gwan` file (`<route>`, `<contract>`, `<usecase>`, `<store>`). `gwanc` splits and compiles it into strict unidirectional layers (`adapters -> ports -> usecase -> domain`) under `internal/gen/`.
2. **Vue Hybrid Syntax**:
   - Declarative blocks (`<entity>`, `<errors>`, `<route>`, `<contract>`, `<store>`) use a lightweight static DSL for codegen and architecture validation.
   - Code blocks (`<domain>`, `<usecase>`) are a transparent superset of Go with compile-time DI macros (`inject[T]()`) and zero-overhead sugar (`async`/`await`/`await.all`, `?`, `=>`, `.filter`/`.reduce`/`.map`, `??`, `@tx`/`@trace`/`@retry`).
3. **No Reflection Magic**: All DI wiring, validation, routing, and decorators are resolved and generated at compile time.
4. **Source Maps (`//line`) & Safe Eject**: Generated `.go` files include `//line` directives so compiler diagnostics and stack traces point to `.gwan` sources, and `gwan eject` turns a project into standalone Go.

## Installation

```bash
# Prebuilt binaries (macOS / Linux)
curl -fsSL https://raw.githubusercontent.com/BawNer/gwan/main/scripts/install.sh | sh

# Or via Go toolchain
go install github.com/BawNer/gwan/cmd/gwan@latest
go install github.com/BawNer/gwan/cmd/gwan-ls@latest   # optional .gwan LSP server (see editors/vscode)
```

## CLI Commands

```bash
gwan init my-api                       # Interactive or scripted (--yes) project scaffold
gwan new feature users/register        # Scaffold feature (+ domain, worker, sql)
gwan fmt --dir examples/orders         # Format .gwan SFC files (--check for CI)
gwan lint --dir examples/orders        # Check Clean Architecture, routes, and style
gwan doctor --dir examples/orders      # Inspect Go toolchain, LSP, config, and project health
gwan build --dir examples/orders       # Compile .gwan files into Clean Architecture Go code
gwan test --dir examples/orders        # Compile <test> blocks & port mocks and run go test
gwan graph --dir examples/orders       # Inspect Clean Architecture dependency graph
gwan migrate status --dir .            # Inspect SQL migration files
gwan dev --dir examples/orders         # Start incremental compiler, HMR proxy, and DevTools (/_gwan/devtools)
gwan eject --dir examples/orders       # Verify standalone generated Go build & print eject guide
gwan completion zsh                    # Generate shell completion (zsh, bash, fish)
gwan version                           # Print version
```

## Go Version Compatibility

- **Zero external dependencies**: compiler, LSP (`gwan-ls`), and runtime (`gwanrt`) rely exclusively on the Go standard library (`go/ast`, `go/parser`, `go/format`, `net/http`, `database/sql`).
- **Compiles to standard Go**: future Go compiler, GC, and stdlib improvements apply automatically.
- **Editions & Sugar Toggles (`gwan.json`)**: `"edition": "2026"` (default) or `"pure-go"`, plus granular `"sugar"` toggles (`tryOp`, `async`, `arrow`, `nullish`, `implicitCtx`, `mapper`) protect existing codebases if future Go releases introduce overlapping syntax.
- **Multi-version CI**: tested across Go 1.24 and latest stable Go in GitHub Actions.

## Documentation

- [Architecture & Compiler Pipeline](docs/ARCHITECTURE.md)
- [Recommended Project Structure & Anti-Spaghetti Guide](docs/PROJECT_STRUCTURE.md)
- [`.gwan` SFC Syntax Reference](docs/SYNTAX.md)
- [Production Guide (Escape Hatches, Probes, Metrics, Migrations)](docs/PRODUCTION.md)
- [Incremental Embedding & External Adapter Guide (Gin/chi, pgx/sqlc, Redis, CSRF)](docs/EMBEDDING.md)
- [Changelog](CHANGELOG.md) · [Contributing](CONTRIBUTING.md)

## Quickstart (`examples/orders`)

```bash
go run ./cmd/gwan build --dir examples/orders
cd examples/orders && go run ./internal/gen/cmd/server
```

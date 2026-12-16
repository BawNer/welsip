# welsip Architecture

## Compiler Pipeline (`welsipc`)

```text
[.wsp files: domain/*.wsp, components/**/*.wsp, features/**/*.wsp]
        │
        ▼
1. SFC Parser (pkg/sfc)
   Splits each .wsp file into tagged blocks with exact 1-based line numbers.
        │
        ▼
2. IR & DSL Parsers (pkg/ir)
   Parses <entity>, <errors>, <route>, <contract>, <store> into typed Project IR.
        │
        ▼
3. Architecture Checker (pkg/compiler/archcheck.go)
   Enforces Clean Architecture boundaries before emitting code:
   - <domain> cannot import net/http, database/sql, adapters/*, ports/*, usecase/*
   - <usecase> cannot import net/http, database/sql, adapters/*
   - components/ cannot declare <route>/<rpc>/<cron>/<subscribe>, @from(...), or inject features/
   - features/ cannot inject other features directly (use components/)
   - component dependency graph must be a DAG (cycles rejected with exact path)
        │
        ▼
4. Sugar Transpiler (pkg/sugar + pkg/compiler/typeenv.go)
   Desugars Go+ constructs into idiomatic Go:
   - inject[T]() -> UseCase struct fields + constructor injection
   - @tx / @cache / @trace / @retry -> compile-time wrappers around execute()
   - Implicit ctx auto-threading into context-aware calls (including inside await.all)
   - async / await / await.all -> welsiprt.AsyncN / welsiprt.GroupN (errgroup-like)
   - ?, =>, .filter/.reduce/.map, fused .filter().map(), welsip.Map[T](src), ?? -> zero-overhead Go loops & mappers
   - <test> + ports -> auto-generated Mock<Port> structs & usecase_test.go
        │
        ▼
5. Plugin Pipeline (pkg/plugin)
   Built-in plugins consume IR & custom SFC blocks:
   - memstore: generates port interfaces + thread-safe in-memory repositories (<store>)
   - sqlstore: generates port interfaces + database/sql repositories & SQLTxManager (<sql>)
   - httpstd: generates net/http (Go 1.22+ ServeMux) handlers, validation, error mapping, /_welsip/live, /_welsip/ready
   - rpc: generates Protobuf v3 schema (api/proto/*.proto) and /rpc/ adapter sharing the same UseCases (<rpc>)
   - metrics: enables Prometheus /metrics exposition and per-route latency/status instrumentation
   - openapi: generates docs/openapi.yaml (OpenAPI 3.1.0)
        │
        ▼
6. Incremental Writer (pkg/compiler/writer.go)
   Formats with go/format, emits //line directives, hashes content with SHA-256,
   and skips rewriting unchanged files to keep GOCACHE warm.
```

## Generated Clean Architecture Layout

All Go code is generated under `internal/gen/` (avoiding leading-dot package paths forbidden by Go). For production folder conventions, `internal/adapters` vs `features/`, and anti-spaghetti boundaries, see [Recommended Project Structure](PROJECT_STRUCTURE.md).

```text
<project>/
├── welsip.json
├── domain/*.wsp
├── components/**/*.wsp
├── features/**/*.wsp
├── docs/openapi.yaml
└── internal/gen/
    ├── domain/         # Pure entities, DomainErrors, <domain> logic
    ├── ports/          # Repository interfaces, UseCase & Component interfaces, validated DTOs
    ├── mocks/          # Auto-generated Mock<Port> implementations for <test> blocks
    ├── components/     # Reusable Component implementations (topologically wired) + tests
    ├── usecase/        # UseCase implementations + generated usecase_test.go
    ├── adapters/       # Plugin-generated HTTP handlers (auth/rateLimit) and storage adapters
    ├── di/             # Static DI wiring + Cron/EventBus worker lifecycle (wire_gen.go)
    └── cmd/server/     # Executable HTTP server & worker entrypoint
```

## Zero-Downtime `welsip dev` Hot Reload

`welsip dev` runs an HTTP reverse proxy on the configured `addr` (e.g. `:8080`) and manages child server processes on ephemeral loopback ports:

1. Debounced watcher monitors `domain/`, `components/`, `features/`, and `welsip.json` (150ms).
2. On change, `DevProxy.SetReloading()` buffers incoming HTTP requests (up to 5s).
3. `welsipc` incrementally writes changed `.go` files and builds `.welsip/bin/server`.
4. New binary starts on a free port and is polled at `/_welsip/health`.
5. `DevProxy.SwapTarget()` atomically switches routing and releases buffered requests to the new process, then sends `SIGTERM` to the old process.
6. A built-in backend DevTools inspector is served at `/_welsip/devtools` (even during builds or compile errors), exposing the Clean Architecture graph, an HTTP API playground, and a live SSE build/error stream (`/_welsip/devtools/api/events`).

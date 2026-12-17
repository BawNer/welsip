# Changelog

All notable changes to **welsip** follow Semantic Versioning starting at `v1.0.0`.

## v1.11.1 — 2026-12-17
- **`welsip init` `go.mod` Version Fix**: Generated `go.mod` now pins the active `require github.com/BawNer/welsip v<version>` (matching the CLI release version) instead of `v0.0.0`.
- **Release Workflow Race-Condition Fix**: `.github/workflows/release.yml` ensures the GitHub release exists (`gh release view || gh release create`) before running `gh release upload`.
- **Benchmarks Suite Update**: Updated `benchmarks/` (`v1_11_1`, explicit `"edition": "2026"` for synthetic Go+ sugar compiler benchmarks, refreshed `benchmarks/README.md` with HTTP, validation, compiler, engineering footprint, and v1.10+ caching numbers).

## v1.11.0 — 2026-12-17
- **Transaction Safety, Nested `@tx` & SQLite Fixes (`sqlstore` + `welsiprt`)**:
  - Fixed typed-nil `DBTX((*sql.DB)(nil)) != nil` panic in `ConnFromCtx` and generated `sqlstore` adapters; eliminated double `ConnFromCtx` calls and guaranteed `"errors"` import.
  - Added nested transaction propagation via SQL-99 `SAVEPOINT` / `ROLLBACK TO SAVEPOINT` / `RELEASE SAVEPOINT` in `SQLTxManager.WithinTxOptions` so nested `@tx` components reuse the active `*sql.Tx` without extra pool connections (preventing deadlocks and SQLite `SQLITE_BUSY` under `SetMaxOpenConns(1)`).
  - Added `defer` panic rollback guard, `errors.Join` rollback error propagation, `welsiprt.TxOptionsManager` (`IsolationLevel` + `ReadOnly`), and `welsiprt.AfterCommit(ctx, fn)` post-commit hooks (automatically truncated if a nested savepoint rolls back).
  - Registered `welsiprt.TxManager` in `sqlstore` DI providers and made `welsiprt.Retry` skip non-retryable errors (`ValidationError`, non-408/409/429 4xx `DomainError`, `context.Canceled`/`DeadlineExceeded`, custom `RetryableError`).
  - Added `tx-concurrent-await` (error) and `tx-noop-manager` (warning) lint rules in `welsip lint`.
- **`pure-go` Default Edition**: Switched `welsip` default syntax edition from `"2026"` to `"pure-go"` (`welsip.json`, `welsip init` / `welsip new`, `examples/orders/`, LSP snippets, README, and docs). `.wsp` features write standard Go inside `<usecase>`/`<domain>`/`<test>` by default while Go+ sugar remains available opt-in via `"edition": "2026"`.

## v1.10.0 — 2026-12-16
- **Tier 1 — Edge HTTP Response Cache on `<route>`**: Added `cache="30s" | "static"`, optional `swr="5m"`, `vary="query,auth,header:<Name>"`, and `invalidateOn="topic1,topic2"` on `<route>` (`GET`/`HEAD` only). Serves pre-serialized immutable HTTP snapshots via `welsiprt.RouteResponseCache` & `WriteCachedHTTP` with `ETag` + `304 Not Modified`, `X-Welsip-Cache: HIT|MISS|STALE`, SWR background refresh via `BackgroundPool`, `atomic.Pointer` lock-free singleton slot when unkeyed, 32 cache-line-padded shards when keyed, and automatic `EventBus` invalidation subscriptions in `httpstd`. Compile-time guardrails reject non-GET/HEAD routes, `response="stream"`, `swr` without TTL (`cache="static"`), and `auth != ""` + `cache != ""` without `vary="auth"`.
- **Tier 2 — Zero-Serde L1 `@memo` Decorator**: Added `@memo(ttl="1m", key="...", swr="...", invalidateOn="...")` and `@memo("static")` for `<usecase>` in both `features/` and `components/`. Caches typed `Output` values directly in `welsiprt.MemoCache[Output]` without JSON serialization (`Lookup`/`Store`/`TriggerSWR` avoid closure heap allocations on hits), provides `InvalidateMemo()`, and wires `invalidateOn` topics automatically via `EventBus` in `di/wire_gen.go`.
- **Tier 3 — Zero-Reflection `Cached[T]` & `CachedSWR[T]`**: Upgraded `welsiprt.Cached[T]` and `CachedSWR[T]` to use `JSONAppender` + `jsonBufPool` and `JSONBytesUnmarshaler` when implemented (zero reflection), and replaced `swrEnvelope` JSON wrapping with a 9-byte binary header `[0x01][8B FreshUntil]` (preserving legacy JSON envelope fallback).

## v1.9.0 — 2026-12-16
- **Compile-Time Zero-Reflection JSON Decoder (`JSONScanner` + Pooled Body Reader)**: `welsipc` generates `DecodeJSON` / `UnmarshalJSONBytes` for `<entity>` and `<contract> input` structs paired with a `sync.Pool` body reader in `welsiprt.DecodeJSONWithLimit` / `DecodeJSONOptionalWithLimit`, eliminating `encoding/json.NewDecoder` reflection overhead on hot `POST`/`PUT`/`PATCH` routes.
- **Compile-Time Static HTTP Router (`httpstd`)**: Generates a zero-allocation `switch`-based static HTTP router (exact routes, trailing `strings.CutPrefix` `{param}` fast path, stack `SplitPathSegments` multi-param matching, `HEAD` support, `405` + `Allow`, built-in `JSONFallback`, and compatible `cfg.Authorizer` `r.SetPathValue`) replacing per-request `http.ServeMux` routing overhead.
- **Stateless `auth` Routes & Zero-Alloc Error Path**: Skips `RequestState` + `r.WithContext` on authenticated routes that do not access `ResponseMeta`, `After`, or `ClaimsFromCtx`; pre-encodes static `<errors>` JSON bytes in `NewDomainError` (`0 allocs/op` in `DefaultErrorWriter`); implements `errorEnvelope.AppendJSON` using pooled buffers; stack-allocates `Validate()` issue buffers (`_issBuf`); eliminates allocation in `NewValidationIssues`.
- **Zero `reflect`, Conditional `BackgroundPool`, Pooled Writers & Syscall-Free `RequestID`**: Replaced `reflect` in `welsiprt.IsEmpty` with zero-reflection type/comparable checks (zero `reflect` imports across the entire runtime); instantiates `BackgroundPool` in `di.BuildApp` only when async features are used; pooled `accessLogRecorder`, `jsonFallbackWriter`, and metrics `statusRecorder`; switched `RequestIDMiddleware` to an atomic counter + startup random prefix (`0` syscalls per request).

## v1.8.0 — 2026-12-16
- **Reusable Application Components (`components/**/*.wsp`)**: Added composable, transport-agnostic SFC components compiled to `ports.<Name>Component` interfaces (`ports/components.go`), auto-mocked (`mocks.Mock<Name>Component`), and wired in topological order in `di/wire_gen.go` with per-component `di.With<Name>Component(...)` test/runtime overrides.
- **Strict Clean Architecture & DAG Verification**: `welsipc` forbids `<route>`/`<rpc>`/`<cron>`/`<subscribe>`, `@from(...)`, `<entity>`/`<errors>`/`<domain>`, and feature-injection inside `components/`, blocks direct `feature -> feature` injection, detects name collisions, and rejects circular component dependencies (`A -> B -> A`) at compile time.
- **Automatic Contract Enforcement on `Execute`**: Components with `@normalize(...)` or validation rules automatically run `in.Normalize()` and `in.Validate()` at the start of `Execute(ctx, in)`.
- **Full Tooling & Documentation**: Added `welsip new component`, `memstore`/`sqlstore` component support, `component-layout`/`unused-component` lint rules, DevTools & hot-reload watcher support, `welsip-ls` jump-to-definition & component boundary diagnostics, working example in `examples/orders/components/orders/quote_shipping.wsp`, and comprehensive applicability guide in [docs/COMPONENTS.md](docs/COMPONENTS.md).

## v1.7.1 — 2026-12-16
- **`jsonFallbackWriter` `ResponseController` Delegation**: `(*jsonFallbackWriter).Hijack()` and `Flush()` now delegate via `http.NewResponseController(f.w)` instead of single-level type assertions, fixing WebSocket (`/ws`) upgrades and SSE flushing through outer `Unwrap()`-only middlewares (such as access loggers). Added `Unwrap()` to `accessLogRecorder` (`AccessLogMiddleware`) and generated metrics `statusRecorder`.
- **Consistent Path Parameter Name in `MapPathParamError`**: `httpstd` now passes the actual `@from("path.<param>")` key (rather than the Go field's `JSONName`, e.g. `"user_id"` even when the field is `TargetUserID @from("path.user_id")`) to `cfg.PathParamError`.

## v1.7.0 — 2026-12-16
- **Lock-Free & Sharded `welsiprt` Primitives**: Replaced mutex locks with `atomic.Pointer[Claims]` in `RequestState`, lock-free Copy-on-Write snapshots in `MemoryEventBus` (wait-free `Publish`), lock-free `sync.Map` + `atomic.Uint64` counters in `MetricsRegistry`, and 32 cache-line-padded shards in `MemoryCache` and `MemoryRateLimitStore`.
- **Compile-Time `AppendJSON` & Pooled Buffers**: `welsipc` generates reflection-free `AppendJSON(dst []byte) []byte` methods for `<entity>` and `<contract> output` structs paired with a `sync.Pool` buffer path in `welsiprt.WriteJSON` (surpassing raw `net/http + encoding/json` on `GET` at `394.2 ns / 176 B / 4 allocs`, `GET Auth` at `689.4 ns`, and `POST` at `3007 ns / 24 allocs`).
- **Dead-`RequestState` Elimination & Direct `_claims` Binding**: `httpstd` skips `RequestState` / `r.WithContext` on stateless routes (`meta="auto|none|always"` override on `<route>`) and binds `@from("auth.*")` directly from `_claims` on auth routes without re-entering `context`.
- **Zero-Alloc Validation (`52.7 ns / 0 allocs`) & Sugar Fusion**: Replaced `net/mail.ParseAddress` in `welsiprt.IsValidEmail` with a 0-alloc RFC byte scanner, hoisted single-pass `TrimSpace`/`RuneCountInString` CSE in generated `Validate()`, and fused `.filter().reduce()` into a single allocation-free loop.
- **Safe Async Background Execution**: Added bounded `welsiprt.BackgroundPool` (panic recovery, `context.WithoutCancel`, task timeouts, graceful drain in `App.Close`), `welsiprt.After(ctx, fn)` post-response hooks (dispatched only on success), `<subscribe async="true" />`, `@cache(..., swr="...")` Stale-While-Revalidate with singleflight refresh, and automatic background TTL cleanup in `App.StartWorkers`.

## v1.6.0 — 2026-12-16
- **Hot-Path Runtime Allocations (−2 allocs/req)**: Embedded `ResponseMeta` by value inside `RequestState` and removed unconditional `make(http.Header)` allocation in `NewResponseMeta()`, cutting 2 heap allocations on every HTTP request and keeping authenticated routes at zero extra allocations.
- **Zero-Map `Validate()` & Decorator-Free `Execute`**: Replaced `_seen` map + `_addErr` closure in generated `Input.Validate()` with static per-field `if / else if` chains (−11% invalid validation latency), and emitted direct `return uc.execute(ctx, in)` when a usecase uses no decorators (`@tx`/`@cache`/`@trace`/`@retry`).
- **Faster `welsipc` Compiler**: Single-pass `gofmt` when no `//line` directive is present, parallel formatting across >4 pending files, and SHA-256 format-hash caching for no-op builds (−20% full build, −40% time / −64% B/op on incremental no-op).
- **Typed `@from(...)` Parameters (`TextUnmarshaler`) & `di.WithPathParamError`**: Added support for `uuid.UUID`, `time.Time`, `*time.Time`, and any `encoding.TextUnmarshaler` value or pointer in `@from("path.*|query.*|header.*|auth.*")`, `welsiprt.IsEmpty` for `@validate("required")` on custom types, and `di.WithPathParamError` (e.g. mapping malformed path IDs to `404`).
- **Built-In Request Metadata Helpers & `Claims.Data`**: Added `welsiprt.RequestClientIP(ctx)` (honoring `TrustedProxies`), `RequestUserAgent(ctx)`, `RequestHost(ctx)`, `RequestScheme(ctx)`, `RequestHeader(ctx, key)`, plus `Claims.Data` and generic `welsiprt.ClaimsData[T](ctx)`.
- **JSON `404`/`405` Fallback (`di.WithJSONFallback`)**: Added `welsiprt.JSONFallbackMiddleware` (`ErrNotFound` / `ErrMethodNotAllowed`) preserving `Allow` headers on `405` and formatting `http.ServeMux` fallbacks through the configured `ErrorWriter`.
- **Large-Project Scaling (`MuxDeps` + `usecaseLayout: "grouped"`)**: Added `httpstd.MuxDeps` and `httpstd.NewMuxWithDeps` (used by `di.BuildApp`; `NewMux`/`NewMuxWithConfig` preserved for compatibility) and `"codegen": {"usecaseLayout": "grouped"}` in `welsip.json` to group feature usecases by bounded-context package.
- **DX Polish & OpenAPI Drift Check**: Added `(Nullable[T]).Ptr()`, `welsip lint --openapi <path>` / `lint.openapi` + `lint.openapiIgnore` YAML/JSON route verification, `GET` auth benchmark, and CI generated-file sync checks.

## v1.5.0 — 2026-12-16
- **Separate JSON & Multipart Body Limits + Per-Route `maxBody`**: Added `HTTPMuxConfig.MaxMultipartBytes` (`di.WithMaxMultipartBytes`), exempted `content="multipart"` routes from the JSON `MaxBodyBytes` cap, and added `<route maxBody="5MB" />` for per-endpoint overrides.
- **Direct Go DTO & Top-Level JSON Array `output`**: Added `output []pkg.Type` / `output pkg.Type` in `<contract>` (emitting Go type aliases in `ports/usecases.go`, generic `var _zero Output` returns in `usecase`, OpenAPI `type: array` schemas, and automatic `[]` serialization for `nil` slices instead of `null`).
- **Hot-Path Codegen Optimizations**: Added `welsiprt.RequestState` bundling `ResponseMeta` + `Claims` into a single `r.WithContext(...)` per HTTP request, and replaced universal runtime `interface{ Normalize() }` type assertions with compile-time static `in.Normalize()` calls emitted only for routes that declare `@normalize(...)`.

## v1.4.0 — 2026-12-16
- **Configurable `MaxBodyBytes` (`413 ErrBodyTooLarge`)**: Added `HTTPMuxConfig.MaxBodyBytes` and `di.WithMaxBodyBytes(limit)` backed by `http.MaxBytesReader` inside `DecodeJSONWithLimit`, `DecodeJSONOptionalWithLimit`, and `ParseMultipartFormWithLimit` (replacing silent `io.LimitReader` truncation so oversized JSON/multipart bodies return `413` after `CSRFMiddleware`).
- **Localized & Custom Validation in `<contract>`**: Added `welsiprt.ValidationIssue` (`Field`, `Rule`, `Param`, `Message`) and `NewValidationIssues` for global rule translation in `ErrorWriter`, plus shorthand annotations `@required("...")`, `@min(n, "...")`, `@max(n, "...")`, `@email("...")` (`welsiprt.IsValidEmail`), field-level `@msg("...")`, pointer/`welsiprt.Nullable[string]` validation, and rune-accurate (`utf8.RuneCountInString`) length checks.
- **Fixed `<domain>` `import (...)` + Doc Comment `gofmt -l` Edge Case**: Trims stripped import blank lines cleanly and orders doc comments above `//\n//line` in `emitDomainFile`, verified by regression tests calling `gofmt -l` directly.

## v1.3.0 — 2026-12-16
- **Rebrand (`gwan` / `.gwan` → `welsip` / `.wsp`)**:
  - Renamed module and GitHub repository from `github.com/BawNer/gwan` to `github.com/BawNer/welsip` to avoid name collisions with G-WAN / `.gn` / `.sip`.
  - Renamed SFC file extension `.gwan` → `.wsp`, config file `gwan.json` → `welsip.json`, compiler label `gwanc` → `welsipc`, CLI `gwan` → `welsip`, LSP `gwan-ls` → `welsip-ls`, runtime `runtime/gwanrt` → `runtime/welsiprt`, formatter `pkg/fmtgwan` → `pkg/fmtwsp`, internal endpoints `/_gwan/*` → `/_welsip/*`, metric prefix `gwan_*` → `welsip_*`, env vars `GWAN_*` → `WELSIP_*`, and mapper `gwan.Map[T]` → `welsip.Map[T]`.
  - Updated VS Code extension (`welsip-vscode`) for `.wsp` files and `welsip-ls`.

## v1.2.0 — 2026-12-16
- **`json:"-"` Default for `@from(...)` Fields**: Input fields with `@from(...)` default to ``json:"-"`` unless explicitly annotated with `@json(...)`, preventing `encoding/json` tag collisions with body fields sharing the same name (while preserving logical field names for `Validate()` and OpenAPI). Updated `rpc` adapter with shadowed struct decoding for `@from(...)` inputs.
- **Typed Request Decode Errors**: Added `gwanrt.ErrInvalidJSON`, `gwanrt.ErrBodyTooLarge` (maps `http.MaxBytesError` to HTTP `413`), and `gwanrt.ErrInvalidMultipart` + `DomainError.Is` for clean `errors.Is` matching across cloned errors instead of ambiguous `ValidationError{Field: "body"}`.
- **Middleware Ordering & `r.Pattern` Preservation**: Moved `di.WithCSRF` inside `WithMiddleware(...)` layers so custom RequestID/AccessLog/Recovery/Metrics middlewares observe `403 CSRF` responses even with `WithoutDefaultMiddleware()`. Added `r.Pattern` propagation in `gwanrt.RequestIDMiddleware` and `gwanrt.StripPrefixPreservePattern` (`di.WithBasePath`), plus `"pattern"` in `AccessLogMiddleware`.
- **Idempotent `gofmt` Output**: `WriteFiles` now runs `format.Source` to a fixed point so generated files with `//line` directives pass `gofmt -l` cleanly with zero diffs.
- **PATCH, Normalization & External DTOs**: Added `gwanrt.Nullable[T]` tri-state type, `gwanrt.DecodeJSONOptional` (empty body `== {}` on `PATCH` or `allowEmptyBody="true"`), `@normalize("trim,lower,upper")` running before `Validate()`, and `import` support inside `<contract>`.
- **DX Improvements**: Added `"lint": {"disable": [...]}` in `gwan.json` and variadic `di.WithMiddleware(mws ...func(http.Handler) http.Handler)`.

## v1.1.0 — 2026-12-16
- **Custom Error Format & Multi-Field Errors (`gwanrt`, `httpstd`, `rpc`)**: Added `ErrorWriter`, `di.WithErrorWriter`, `RecoveryMiddlewareWithErrorWriter`, `Fields map[string]string` on `DomainError`/`ValidationError`, immutable `DomainError.WithField`/`WithFields`/`WithMessage`, and multi-field aggregation in generated `Input.Validate()`.
- **Dynamic Status, Headers, Cookies, Multipart & Streaming**: Added `ResponseMeta` context helpers (`gwanrt.SetStatus`, `SetHeader`, `AddHeader`, `SetCookie`, `ClearCookie`, `SetStream`), `<route content="multipart" maxMemory="32MB" />` with `*gwanrt.UploadedFile` (`@from("file.*")`, `@from("form.*")`), and `<route response="stream" />` with matching OpenAPI schemas.
- **Production Rate Limiting**: Added `gwanrt.RateLimitStore` interface (`di.WithRateLimitStore`), TTL eviction `Sweep`/`StartCleanup` on `MemoryRateLimitStore`, `X-RateLimit-*` / `Retry-After` headers, `rateLimitBy="ip|user|user_or_ip"`, and CIDR-checked `di.WithTrustedProxies` (`ClientIPWithTrustedProxies`).
- **Typed Runtime DI (`di.BuildApp`)**: Generated `di.With<Port>(impl)` options for all plugin/custom/built-in providers plus `"external": true` provider declarations in `gwan.json` for `pgxpool` + `sqlc` / Redis runtime injection without globals.
- **Resource-Scoped Auth, Cookie Clearing & CSRF**: Added `gwanrt.Authorizer` (`di.WithAuthorizer`), `di.WithAuthErrorHandler` (e.g. clearing stale cookies on `401`), and `gwanrt.CSRFMiddleware` (`di.WithCSRF`) backed by `http.CrossOriginProtection` on Go 1.25+ and stdlib Fetch Metadata on Go 1.24.
- **Incremental Router Embedding**: Added `di.WithoutDefaultMiddleware()`, `di.WithoutInternalRoutes()`, `di.WithBasePath(prefix)`, variadic `di.BuildHandler(opts ...AppOption)`, and [docs/EMBEDDING.md](docs/EMBEDDING.md).

## v1.0.0 — 2026-12-16
- **Production Middleware Stack (`gwanrt`)**: `RequestIDMiddleware`, `RecoveryMiddleware`, `AccessLogMiddleware`, and `Chain` wired automatically in `di.BuildApp`.
- **Custom Go Escape Hatches**: `providers` and `middleware` in `gwan.json` plus `di.WithMiddleware`, `di.WithRoute`, `di.WithShutdownHook`, and `App.Close(ctx)` lifecycle cleanup.
- **SQL Readiness Probe**: `sqlstore.RegisterHealthCheck` for `/_gwan/ready`.
- **Cross-File LSP (`gwan-ls`)**: `textDocument/definition`, `textDocument/references`, and `textDocument/rename` across `.gwan` workspaces.
- **Full E2E Server Test**: End-to-end integration test (`TestEndToEndOrdersServer`) exercising REST, RPC, `@cache`, `/metrics`, probes, `X-Request-ID`, and `SIGTERM` shutdown.
- **Documentation**: `docs/PRODUCTION.md`, `CONTRIBUTING.md`, and SemVer API freeze.

## v0.9.0
- `gwan fmt` (`--check`), `gwan lint` (`--strict`), `gwan doctor`, `gwan new domain|worker|sql`, interactive `gwan init`, `gwan completion zsh|bash|fish`, cross-platform release workflow, and `scripts/install.sh`.

## v0.8.0
- Forward Go compatibility `"edition"` (`"2026"`, `"pure-go"`) and granular `"sugar"` toggles, golden Clean Architecture tests, `gwanrt` API contract tests, and multi-Go CI matrix (`1.24`, `stable`).

## v0.7.0
- Volar-style virtual `.gwan -> .go` projection with bidirectional line maps and optional `gopls` subprocess bridge in `gwan-ls`.

## v0.6.0
- Second transport plugin `rpc` (`<rpc service="..." method="..." />`) generating Protobuf v3 (`api/proto/*.proto`) and HTTP/JSON RPC handlers alongside `httpstd`.

## v0.5.0
- Prometheus `/metrics` plugin, `/_gwan/live` & `/_gwan/ready` probes, SQL `Migrator`, and `gwan migrate create|status`.

## v0.4.0
- Canonical module path `github.com/BawNer/gwan`, implicit `ctx` auto-threading, fused `.filter().map()`, untyped `.map()`, `gwan.Map[Target](src)`, `gwan-ls`, and VS Code extension.

## v0.3.0
- `<test>` blocks, auto-generated `mocks.Mock<Port>`, `gwan test`, `@cache`, `auth` + `@from("auth.*")`, `rateLimit`, `<cron>`, and `<subscribe>`.

## v0.2.0
- Built-in Nuxt-style DevTools inspector at `/_gwan/devtools`, `sqlstore` plugin (`<sql>`), `gwan init`, `gwan new feature`, CI, and MIT license.

## v0.1.0
- Initial `.gwan` SFC parser, Clean Architecture `gwanc` compiler, Go+ sugar (`async`/`await`/`await.all`, `?`, `=>`, `??`, `inject[]`, `@tx`/`@trace`/`@retry`), `httpstd`/`memstore`/`openapi` plugins, and zero-downtime `gwan dev` proxy.

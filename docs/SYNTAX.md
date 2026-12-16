# `.wsp` SFC Syntax Reference (v0.4)

A `.wsp` file is a Single-File Component divided into top-level XML-like blocks. Top-level `<!-- ... -->` and `// ...` comments are ignored.

## Domain Blocks (`domain/*.wsp`)

### `<entity name="Name">`
Declares a domain struct. Standard library imports such as `time` are detected automatically.
```go
<entity name="Order">
  ID        string
  UserID    string
  Items     []OrderItem
  Total     int64
  Status    string
  CreatedAt time.Time
</entity>
```

### `<errors>`
Declares typed `welsiprt.DomainError` variables with HTTP status mapping:
```go
<errors>
  ErrEmptyItems    = "order must contain at least one item" @http(400)
  ErrOrderNotFound = "order not found"                       @http(404)
</errors>
```

### `<domain>`
Pure Go+ domain functions. Cannot import transport or database packages.

## Component Blocks (`components/**/*.wsp`)

Reusable, transport-agnostic SFCs compiled into `ports.<Name>Component` interfaces and topologically wired before features (`features/ -> components/ -> domain/`).
- **Allowed blocks**: `<contract>`, `<usecase>`, `<store>`, `<sql>`, `<test>`.
- **Forbidden**: `<route>`, `<rpc>`, `<cron>`, `<subscribe>`, `<entity>`, `<errors>`, `<domain>`, `@from(...)`, feature injection (`ports.*UseCase`), and circular component dependencies.
- **Auto-contract enforcement**: Component `Execute(ctx, in)` automatically calls `in.Normalize()` and `in.Validate()` before running decorators or `execute`.
- See [Application Components Guide](COMPONENTS.md) for patterns, DI injection (`inject[ports.<Name>Component]()`), and examples.

## Feature Blocks (`features/**/*.wsp`)

### `<route method="POST" path="/api/v1/orders" status="201" auth="user" rateLimit="120/m" />`
Self-closing tag declaring the HTTP method, Go 1.22+ path pattern, optional default success status code (defaults to `200`, overridable dynamically per request via `welsiprt.SetStatus(ctx, code)`), optional auth rule (`auth` — enforced globally or resource-scoped via `welsiprt.Authorizer`), rate limiting (`rateLimit="100/m"`, `rateLimitBy="ip|user|user_or_ip"`), multipart input (`content="multipart"`, `maxMemory="32MB"`), per-route body cap (`maxBody="5MB"`), streaming output (`response="stream"` via `welsiprt.SetStream`), empty JSON bodies (`allowEmptyBody="true"`, automatic on `PATCH`), and compile-time HTTP response caching (`cache="30s" | "static"`, `swr="5m"`, `vary="query,auth,header:X-Locale"`, `invalidateOn="orders.updated"` — GET/HEAD only, emits `ETag` + `304 Not Modified` + `X-Welsip-Cache`, and enforces `vary="auth"` when combined with `auth="..."`).

### `<cron every="1m" />` and `<subscribe topic="order.created" />`
Self-closing tags that wire a feature's `<usecase>` into a background `welsiprt.CronWorker` or `welsiprt.EventBus` subscription.

### `<rpc service="OrdersService" method="CreateOrder" />`
Self-closing block handled by the `rpc` plugin. Generates Protobuf v3 schema (`api/proto/<module>.proto`) and an HTTP/JSON RPC adapter mounted at `/rpc/<module>.v1.<Service>/<Method>` sharing the same `<usecase>`.

### `<contract>`
Declares optional Go `import` statements (to reference external DTO types directly) plus `input { ... }` and/or `output` (either a struct block `output { ... }` or a direct Go type / top-level JSON array such as `output []guild.Guild` or `output guild.Guild` — nil slices serialize automatically as `[]`):
- `@normalize("trim,lower")` — runs `Input.Normalize()` automatically before `Input.Validate()` (supports `string`, `*string`, and `welsiprt.Nullable[string]`)
- `@validate("required")`, `@validate("min=1")`, `@validate("email")` — zero-reflection validation collecting all field errors into `Input.Validate() error` (with structured `ValidationIssue` metadata for global translation)
- Validation shorthands with optional custom/localized messages: `@required("обязательное поле")`, `@min(2, "от 2 символов")`, `@max(32, "не более 32 символов")`, `@email("не похоже на e-mail")`, and field-level fallback `@msg("2–32 символа")` (`min`/`max` count UTF-8 runes for strings)
- `@from("path.id")`, `@from("query.status")`, `@from("header.x-request-id")`, `@from("auth.sub")`, `@from("form.title")`, `@from("file.avatar")` — parameter, claim, form, and multipart `*welsiprt.UploadedFile` binding (automatically tagged `json:"-"` unless overridden by `@json`)
- `@json("custom_name")` — explicit JSON field tag (defaults to `snake_case`, or `"-"` for `@from` fields)
- Tri-state PATCH fields via `welsiprt.Nullable[T]` (`Set`, `Valid`, `Value` distinguishing omitted, `null`, and set)

### `<store port="OrdersRepo" entity="domain.Order" key="ID" />`
Self-closing block handled by the `memstore` plugin. Generates `ports.<Port>` and a thread-safe in-memory implementation.

### `<sql port="OrdersSQLRepo">`
Custom block handled by the `sqlstore` plugin. Generates `ports.<Port>`, a `database/sql` repository implementation using `ConnFromCtx`, and `SQLTxManager` implementing `welsiprt.TxManager` for `@tx`.
```sql
<sql port="OrdersSQLRepo">
  -- name: Save(o *domain.Order) error
  INSERT INTO orders (id, user_id, total, status, created_at) VALUES ($1, $2, $3, $4, $5);

  -- name: GetByID(id string) (*domain.Order, error)
  SELECT id, user_id, total, status, created_at FROM orders WHERE id = $1;
</sql>
```

### `<usecase>`
Contains DI macros (`inject[...]()`), optional decorators, and standard Go execution (`"edition": "pure-go"`, default):
- **DI Macro**: `orders := inject[ports.OrdersRepo]()`
- **Decorators** (placed immediately before `func Execute`):
  - `@tx` — wraps `Execute` in `welsiprt.TxManager.WithinTx`. `SQLTxManager` propagates nested `@tx` calls via SQL `SAVEPOINT` (safe on single-connection pools like SQLite), guarantees rollback on `panic`, joins rollback errors, and runs `welsiprt.AfterCommit(ctx, fn)` callbacks only after the root transaction commits.
  - `@memo(ttl="1m", key="in.ID", swr="5m", invalidateOn="topic")` (or `@memo("static")`) — zero-serde L1 typed in-process cache.
  - `@cache(ttl="30s", key="in.ID")` — cache-aside wrapper over `welsiprt.CacheStore` (uses generated `AppendJSON`/`UnmarshalJSONBytes` when present).
  - `@trace("span.name")`, `@retry(3)` (skips non-retryable `ValidationError`, non-408/409/429 4xx `DomainError`, and context cancellation).

#### Opt-In Go+ Sugar (`"edition": "2026"` in `welsip.json`)
Projects that explicitly set `"edition": "2026"` (or individual `"sugar"` flags) also support:
- **Async / Await**: `async func Execute(in Input) (Output, error)`, `fut := async fn(x)`, `a, b := await.all(...)` (rejected inside `@tx` by `welsip lint` rule `tx-concurrent-await`).
- **Error propagation**: `val := expr?` / `stmt()?`
- **Implicit `ctx`**: auto-threaded into context-aware calls (`orders.Save(order)?`)
- **Compile-time mapper**: `out := welsip.Map[Output](order)`
- **Arrow functions & Nullish**: `.filter(i => i.Qty > 0)`, `.map(...)`, `.reduce(...)`, `a ?? fallback`

### `<test>`
Optional unit test block compiled into `internal/gen/usecase/<feature>/usecase_test.go` with access to auto-generated `mocks.Mock<Port>` implementations and executed by `welsip test`.

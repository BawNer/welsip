# Application Components (`components/**/*.wsp`)

`components/**/*.wsp` introduces reusable, transport-agnostic Single-File Components in **welsip**. Just as Vue splits routes (`pages/`) from reusable building blocks (`components/`), `welsip` separates external entrypoints (`features/`) from internal composable steps (`components/`) — solving the multi-thousand-line file problem without turning your service into a dependency tangle.

---

## 1. Where Should Code Live? (Decision Matrix)

| Layer | Directory | Has I/O / `inject`? | Has `<route>` / HTTP? | Decorators (`@tx`, `@memo`, `@cache`) | Use When |
| :--- | :--- | :--- | :--- | :--- | :--- |
| **Domain** | `domain/*.wsp` | No | No | No | Entities, `DomainError`s, pure calculations, state transitions, invariants |
| **Component** | `components/<context>/*.wsp` | **Yes** (`inject[...]`, `<store>`, `<sql>`) | **No** (compiler-enforced) | **Yes** | Reusable application steps with I/O, policy/quota checks, split steps from fat features |
| **Feature** | `features/<context>/*.wsp` | **Yes** (`inject[...]`) | **Yes** (`<route>`, `<rpc>`, `<cron>`, `<subscribe>`) | **Yes** | External entrypoints (HTTP/RPC/Cron/EventBus) orchestrating components & ports |
| **Infra Adapter** | `internal/adapters/*` | Yes (DB/Redis/HTTP SDK) | Escape hatch (`di.WithRoute`) | Manual | `pgxpool`/`sqlc`, Redis, S3, webhooks, WebSockets (`"external": true` providers) |

---

## 2. Anatomy of a Component

Scaffold a component with:

```bash
welsip new component orders/quote_shipping
```

This creates `components/orders/quote_shipping.wsp` with PascalCase identifier `OrdersQuoteShipping`:

```html
<contract>
  input {
    UserID    string @validate("required")
    ItemCount int    @validate("min=1")
  }

  output {
    ShippingCost int64
    Eligible     bool
  }
</contract>

<usecase>
  @cache(ttl="1m", key="in.UserID")
  @trace("orders.quote_shipping")
  func Execute(ctx context.Context, in Input) (Output, error) {
    if in.ItemCount <= 0 {
      return Output{ShippingCost: 0, Eligible: false}, nil
    }
    return Output{ShippingCost: 100, Eligible: true}, nil
  }
</usecase>

<test>
  func TestQuoteShipping(t *testing.T) {
    comp := New(welsiprt.NewMemoryCache())
    out, err := comp.Execute(context.Background(), Input{UserID: "u-1", ItemCount: 2})
    if err != nil || !out.Eligible {
      t.Fatalf("unexpected out=%+v err=%v", out, err)
    }
  }
</test>
```

### Allowed vs. Forbidden in `components/`

| Allowed | Forbidden (Hard Compile Error) |
| :--- | :--- |
| `<contract>` (`input`, `output`, `@normalize`, `@validate`, `import`) | `<route>`, `<rpc>`, `<cron>`, `<subscribe>` |
| `<usecase>` (`inject[...]`, `@tx`, `@cache`, `@trace`, `@retry`, Go+ sugar) | `@from("path.*")`, `@from("query.*")`, `@from("header.*")`, `@from("cookie.*")`, `@from("auth.*")` |
| `<store>` and `<sql>` repository blocks | `<entity>`, `<errors>`, `<domain>` |
| `<test>` (unit tests with generated mocks) | Injecting a feature (`ports.<Feat>UseCase`) |
| Injecting other components (`ports.<Other>Component`) | Circular component dependencies (`A -> B -> A`) |

### What `welsipc` Generates Automatically

For `components/<context>/<name>.wsp` (PascalCase `<Name>`):
1. **Contract & Interface** in `internal/gen/ports/components.go`:
   - `ports.<Name>Input`, `ports.<Name>Output`
   - `ports.<Name>Component` interface with `Execute(ctx context.Context, in <Name>Input) (<Name>Output, error)`
2. **Implementation & Auto-Validation** in `internal/gen/components/<snake>/component.go` (or grouped under `internal/gen/components/<context>/`):
   - `Execute` automatically runs `in.Normalize()` (if `@normalize` is used) and `in.Validate()` (if validation rules exist) **before** entering decorators or `execute`, so internal callers get the exact same contract guarantees as HTTP routes.
3. **Mock** in `internal/gen/mocks/mocks_gen.go`:
   - `mocks.Mock<Name>Component` with `ExecuteFunc` and `ExecuteCalls`.
4. **Topological DI & Test Override** in `internal/gen/di/wire_gen.go`:
   - Components are instantiated in dependency order before features and registered automatically for `inject[ports.<Name>Component]()`.
   - `di.With<Name>Component(impl)` allows overriding any component in integration tests.

---

## 3. Concrete Applicability Patterns

### Pattern 1: Splitting a Growing Feature (>150 LOC)

When `welsip lint` flags `fat-usecase` or a single `.wsp` file starts accumulating multi-step orchestration (pricing, fraud check, inventory reservation, notifications), extract cohesive steps into `components/<context>/`:

```go
// features/orders/create.wsp
<usecase>
  orders   := inject[ports.OrdersRepo]()
  bus      := inject[welsiprt.EventBus]()
  shipping := inject[ports.OrdersQuoteShippingComponent]()

  @tx
  @trace("orders.create")
  func Execute(ctx context.Context, in Input) (Output, error) {
    if _, err := checkUserQuota(ctx, in.UserID); err != nil {
      return Output{}, err
    }
    quote, err := shipping.Execute(ctx, ports.OrdersQuoteShippingInput{
      UserID:    in.UserID,
      ItemCount: len(in.Items),
    })
    if err != nil {
      return Output{}, err
    }

    order, err := domain.NewOrder(in.UserID, in.Items)
    if err != nil {
      return Output{}, err
    }
    order.Total += quote.ShippingCost
    if err := orders.Save(ctx, order); err != nil {
      return Output{}, err
    }

    out := Output{OrderID: order.ID, Total: order.Total, Status: order.Status}
    _ = welsiprt.AfterCommit(ctx, func(txCtx context.Context) error {
      return bus.Publish(txCtx, "order.created", out)
    })
    return out, nil
  }
</usecase>
```

Each piece stays ~30–80 lines, independently readable and testable, while `create.wsp` reads like a high-level checklist and defers `bus.Publish` via `welsiprt.AfterCommit` until the SQL transaction commits.

### Pattern 2: Sharing Logic Across HTTP, RPC, Cron, and Subscribers

If both a REST checkout endpoint (`features/orders/create.wsp`), an event subscriber (`features/billing/on_paid.wsp`), and a scheduled job (`features/billing/reconcile_cron.wsp`) need the exact same tax or shipping calculation backed by a DB/cache port:
- Put the logic once in `components/orders/quote_shipping.wsp`.
- Inject `ports.OrdersQuoteShippingComponent` into any feature without coupling features to each other.

### Pattern 3: Composing Components as a DAG (`feature -> comp A -> comp B`)

Components can inject other components (`ports.<Other>Component`):
- `welsipc` validates the entire graph at compile time and fails immediately with the full cycle path (`circular component dependency detected: ports.AComponent -> ports.BComponent -> ports.AComponent`) if a cycle is introduced.
- **`@tx` composition**: When a feature (or outer component) wraps `Execute` with `@tx`, `SQLTxManager.WithinTx` stores the active transaction in `ctx` and automatically opens a SQL `SAVEPOINT` for nested `@tx` components on the same manager (zero extra pool connections, safe with single-writer SQLite `SetMaxOpenConns(1)`). Use `welsiprt.AfterCommit(ctx, fn)` for event publishing or cache invalidation so rolled-back savepoints/transactions never leak side effects.
- **Per-component `@cache`**: Expensive sub-steps (policy lookups, exchange rates, feature flags) can cache their own outputs independently via `@cache(ttl="...", key="...")` without caching the entire outer request.

### Pattern 4: Clean Unit & Integration Testing

- **Unit-test components directly** in their own `<test>` block using `mocks.Mock*` for their repo/sub-component dependencies.
- **Mock components in feature `<test>` blocks**:
  ```go
  shippingMock := &mocks.MockOrdersQuoteShippingComponent{
    ExecuteFunc: func(ctx context.Context, in ports.OrdersQuoteShippingInput) (ports.OrdersQuoteShippingOutput, error) {
      return ports.OrdersQuoteShippingOutput{ShippingCost: 100, Eligible: true}, nil
    },
  }
  uc := New(welsiprt.NoopTxManager{}, repo, bus, shippingMock)
  ```
- **Stub components in HTTP/integration tests**: `di.BuildApp(di.WithOrdersQuoteShippingComponent(stub))`.

---

## 4. Anti-Patterns (When NOT to Use a Component)

1. **Pure calculations with no I/O → keep in `domain/*.wsp`**.
   Order total calculation (`items.reduce(...)`), slug generation, or state machine transitions (`order.Cancel()`) have no side effects and belong in `<domain>`, not wrapped in an `Execute(ctx, in)` component.
2. **Trivial 1-line repository pass-through → inject the port directly**.
   Do not create `components/orders/get_by_id.wsp` just to call `orders.GetByID(in.ID)`.
3. **External infrastructure clients → keep in `internal/adapters/`**.
   Connection pools (`*pgxpool.Pool`), Redis clients, or third-party HTTP SDKs belong behind `"external": true` ports wired via `di.BuildApp(di.With...)`.
4. **Feature calling feature → rejected by compiler**.
   `welsipc` intentionally forbids injecting `ports.<Feat>UseCase` from either features or components so HTTP/RPC entrypoints never become coupled. Move the shared step into `components/<context>/<name>.wsp` instead.

---

## 5. Architecture & Lint Guardrails

- **Compiler (`welsipc`)**: enforces DAG acyclicity, rejects `@from(...)` and entrypoint tags in `components/`, forbids `component -> feature` and `feature -> feature` injections, and rejects `Name` collisions between `components/` and `features/`.
- **`welsip lint`**:
  - `component-layout` — warns when a component lives directly in `components/` without a `<context>/` folder.
  - `unused-component` — warns when a component in `components/` is never injected by any feature or component.
  - `fat-usecase`, `unused-inject`, `missing-test` — apply to components just like features.
- **`welsip graph`**: prints the `[Components]` layer alongside `[Domain]`, `[Ports & Adapters]`, and `[Features / UseCases / Routes]`.

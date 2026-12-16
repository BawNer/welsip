# Production Guide (`gwan` v1.0)

## 1. Built-in Production Middleware
Every server built via `di.BuildApp()` automatically wraps its HTTP handler with:
1. `gwanrt.RequestIDMiddleware` — preserves incoming `X-Request-ID` or generates a 16-byte random hex ID, sets the response header, and binds it to `ctx` (`gwanrt.RequestIDFromCtx(ctx)`).
2. `gwanrt.RecoveryMiddleware` — recovers panics, logs structured stack traces with `request_id`, and returns a JSON HTTP `500` (`code: "INTERNAL_ERROR"`).
3. `gwanrt.AccessLogMiddleware` — logs `method`, `path`, `status`, `duration_ms`, and `request_id` via `slog`.

## 2. Escape Hatches: Custom Go Packages & `AppOption`
For the 10% of endpoints or infrastructure that belong in plain Go rather than `.gwan` DSL:

### Custom DI Providers & Middleware (`gwan.json`)
Register any Go package as a DI provider (to satisfy `inject[custom.Port]()` or override built-in `gwanrt.TxManager` / `CacheStore` / `EventBus` / `Authenticator`):
```json
{
  "module": "my-service",
  "providers": [
    {
      "port": "custom.BillingClient",
      "import": "my-service/pkg/billing",
      "expr": "billing.NewClientFromEnv()"
    }
  ],
  "middleware": [
    {
      "import": "my-service/pkg/cors",
      "expr": "cors.Middleware()"
    }
  ]
}
```

### Programmatic Customization (`di.BuildApp`)
When embedding `di.BuildApp` in your own `main.go`:
```go
app := di.BuildApp(
  di.WithRoute("GET /ws", wsHandler),
  di.WithMiddleware(customAuthMW),
  di.WithShutdownHook(func(ctx context.Context) error {
    return db.Close()
  }),
)
```

## 3. Observability, Health Probes & Graceful Shutdown
- **Liveness**: `GET /_gwan/live` (`200 {"status":"live"}`)
- **Readiness**: `GET /_gwan/ready` (`200` / `503` running all `gwanrt.DefaultHealth` checks; register SQL DB checks with `sqlstore.RegisterHealthCheck("postgres", db)`)
- **Prometheus Metrics** (enable `"metrics"` plugin): `GET /metrics` exposes `gwan_http_requests_total`, `gwan_http_request_duration_ms_sum`, `gwan_cache_requests_total`, and `gwan_cron_runs_total`.
- **Shutdown**: `cmd/server/main.go` listens for `SIGINT`/`SIGTERM`, gracefully drains `http.Server`, stops background workers, and calls `app.Close(shutdownCtx)`.

## 4. SQL Migrations
Use `gwan migrate create <name>` to author SQL files under `migrations/`, and run `gwanrt.Migrator{DB: db}.Up(ctx, migs)` on startup or in your deployment job.

## 5. Ejecting
Running `gwan eject` verifies standalone compilation of `internal/gen/`. You can delete `.gwan` files and `gwan.json` at any time and continue purely in standard Go.

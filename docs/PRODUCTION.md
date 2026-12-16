# Production Guide (`welsip` v1.5)

## 1. Built-in Production Middleware
Every server built via `di.BuildApp()` automatically wraps its HTTP handler with (unless `di.WithoutDefaultMiddleware()` is passed for embedded router mounting):
1. `welsiprt.RequestIDMiddleware` — preserves incoming `X-Request-ID` or generates a 16-byte random hex ID, sets the response header, binds it to `ctx` (`welsiprt.RequestIDFromCtx(ctx)`), and preserves `r.Pattern`.
2. `welsiprt.RecoveryMiddlewareWithErrorWriter` — recovers panics, logs structured stack traces with `request_id`, and delegates to `WithErrorWriter` (or returns JSON `500` `INTERNAL_ERROR`).
3. `welsiprt.AccessLogMiddleware` — logs `method`, `path`, `pattern`, `status`, `duration_ms`, and `request_id` via `slog`.
4. Optional `welsiprt.CSRFMiddleware` (enabled via `di.WithCSRF(...)`, wrapped *inside* `WithMiddleware` layers) — Fetch Metadata + Origin CSRF protection (`http.CrossOriginProtection` on Go 1.25+, stdlib equivalent on Go 1.24).

## 2. Escape Hatches: Custom Go Packages & `AppOption`
For custom DB/cache stacks (`pgxpool` + `sqlc`, Redis) or embedding into existing routers — see the full [Incremental Embedding & Production Adapter Guide](EMBEDDING.md).

### Custom / External DI Providers & Middleware (`welsip.json`)
Register any Go package as a DI provider (to satisfy `inject[custom.Port]()` or override built-in `welsiprt.TxManager` / `CacheStore` / `EventBus` / `Authenticator`). Mark runtime-injected ports with `"external": true` so `di.BuildApp(di.With<Port>(impl))` wires them without globals:
```json
{
  "module": "my-service",
  "providers": [
    {
      "port": "custom.BillingClient",
      "import": "my-service/pkg/billing",
      "external": true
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
  di.WithBillingClient(billingClient),
  di.WithMaxBodyBytes(1 << 20),
  di.WithMaxMultipartBytes(10 << 20),
  di.WithRateLimitStore(redisLimiter),
  di.WithTrustedProxies("10.0.0.0/8"),
  di.WithErrorWriter(customErrorWriter),
  di.WithAuthErrorHandler(clearCookieOn401),
  di.WithAuthorizer(resourceAuthorizer),
  di.WithCSRF(welsiprt.CSRFConfig{TrustedOrigins: []string{"https://app.example.com"}}),
  di.WithRoute("GET /ws", wsHandler),
  di.WithMiddleware(customAuthMW),
  di.WithShutdownHook(func(ctx context.Context) error {
    return db.Close()
  }),
)
```

## 3. Observability, Health Probes & Graceful Shutdown
- **Liveness**: `GET /_welsip/live` (`200 {"status":"live"}`)
- **Readiness**: `GET /_welsip/ready` (`200` / `503` running all `welsiprt.DefaultHealth` checks; register SQL DB checks with `sqlstore.RegisterHealthCheck("postgres", db)`)
- **Prometheus Metrics** (enable `"metrics"` plugin): `GET /metrics` exposes `welsip_http_requests_total`, `welsip_http_request_duration_ms_sum`, `welsip_cache_requests_total`, and `welsip_cron_runs_total`.
- **Shutdown**: `cmd/server/main.go` listens for `SIGINT`/`SIGTERM`, gracefully drains `http.Server`, stops background workers, and calls `app.Close(shutdownCtx)`.

## 4. SQL Migrations
Use `welsip migrate create <name>` to author SQL files under `migrations/`, and run `welsiprt.Migrator{DB: db}.Up(ctx, migs)` on startup or in your deployment job.

## 5. Ejecting
Running `welsip eject` verifies standalone compilation of `internal/gen/`. You can delete `.wsp` files and `welsip.json` at any time and continue purely in standard Go.

# Incremental Embedding & Production Adapter Guide (`welsip` v1.1)

You do not have to rewrite an existing Go backend to adopt `welsip`. Generated features compile down to a standard `http.Handler` built via `di.BuildApp(...)`, so you can mount new `.wsp` verticals onto an existing router (Gin, chi, `net/http`) and pass existing infrastructure (`*pgxpool.Pool`, `sqlc`, `*redis.Client`) cleanly via typed DI options.

---

## 1. Mounting Under an Existing Router (Gin / chi / `net/http`)

When an outer router already owns request IDs, panic recovery, access logging, `/health`, and its own `openapi.yaml`:

1. Disable `openapi` (and `memstore`/`sqlstore` if using external DB adapters), and optionally disable Go-tested rules like `missing-test` in `welsip.json`:
   ```json
   {
     "module": "github.com/org/app",
     "plugins": ["httpstd"],
     "providers": [
       { "port": "ports.MessagesRepo", "external": true }
     ],
     "lint": {
       "disable": ["missing-test"]
     }
   }
   ```
2. Build an embeddable `app` with `WithoutDefaultMiddleware`, `WithoutInternalRoutes`, `WithBasePath`, and variadic `WithMiddleware` (outer middlewares wrap `WithCSRF` so `403 CSRF` always hits your request ID, access logs, and metrics):
   ```go
   welsipApp := di.BuildApp(
       di.WithoutDefaultMiddleware(),
       di.WithoutInternalRoutes(),
       di.WithBasePath("/api/v2"),
       di.WithMiddleware(reqIDMW, accessLogMW, recoveryMW),
       di.WithMessagesRepo(pgMessagesAdapter),
       di.WithTxManager(pgxTxManager),
       di.WithRateLimitStore(redisLimiter),
       di.WithTrustedProxies("10.0.0.0/8"),
       di.WithErrorWriter(appErrorWriter),
       di.WithAuthErrorHandler(clearCookieOn401Writer),
       di.WithAuthorizer(guildAuthorizer),
       di.WithCSRF(welsiprt.CSRFConfig{
           TrustedOrigins: []string{"https://app.example.com"},
       }),
   )

   // Gin:
   router.Any("/api/v2/*any", gin.WrapH(welsipApp.Handler))

   // chi:
   r.Mount("/api/v2", welsipApp.Handler)

   // stdlib net/http:
   mux.Handle("/api/v2/", welsipApp.Handler)
   ```

---

## 2. Wiring `pgx/v5/pgxpool` + `sqlc` (External DI)

Declare `"external": true` on custom/port providers in `welsip.json`. `welsipc` generates typed `di.With<Port>(impl)` options and never requires global singletons (and fails loudly at startup if a required external dependency was omitted).

```go
// Construct runtime dependencies normally in main.go:
pool, _ := pgxpool.New(ctx, dsn)
queries := sqlcgen.New(pool)
msgRepo := pgadapter.NewMessagesRepo(pool, queries)

app := di.BuildApp(
    di.WithMessagesRepo(msgRepo),
    di.WithTxManager(pgadapter.NewTxManager(pool)),
    di.WithShutdownHook(func(context.Context) error {
        pool.Close()
        return nil
    }),
)
```

---

## 3. Custom `ErrorWriter` & Multi-Field Errors

- Override JSON vs multipart body limits separately via `di.WithMaxBodyBytes(1 << 20)` (JSON only) and `di.WithMaxMultipartBytes(10 << 20)` (multipart only), or set per-route `maxBody="5MB"` on `<route>` — returning `413 welsiprt.ErrBodyTooLarge` inside handlers *after* `CSRFMiddleware`.
- Override the error JSON shape (`welsiprt.ErrorWriter`) via `di.WithErrorWriter(...)` and `di.WithAuthErrorHandler(...)`:
- Body decode failures return distinct typed sentinel errors (`welsiprt.ErrInvalidJSON`, `welsiprt.ErrBodyTooLarge` for `413` / `MaxBytesError`, `welsiprt.ErrInvalidMultipart`) checkable with `errors.Is`, avoiding any ambiguity with a body field named `body`.
- Compiled `Input.Validate()` aggregates **all** failing fields into `*welsiprt.ValidationError` (`Fields map[string]string` + `Issues []welsiprt.ValidationIssue`), supporting both per-field custom messages in `.wsp` (`@min(2, "...")`, `@msg("...")`) and global rule-based translation (`Rule`, `Param`, `Field`) in `ErrorWriter`, while `DomainError.Is` preserves sentinel matching on `WithField`/`WithFields`/`WithMessage` clones.
- Usecases can attach multi-field details immutably on domain errors:
  ```go
  return Output{}, domain.ErrConflict.WithFields(map[string]string{
      "nonce": "already used",
      "body":  "payload differs",
  })
  ```
- Clear expired session cookies inside `WithAuthErrorHandler`:
  ```go
  di.WithAuthErrorHandler(func(w http.ResponseWriter, r *http.Request, err error) {
      http.SetCookie(w, &http.Cookie{Name: "session", MaxAge: -1, Path: "/"})
      appErrorWriter(w, r, err)
  })
  ```

---

## 4. Redis `RateLimitStore`, Keying, & `TrustedProxies`

Implement `welsiprt.RateLimitStore` backed by Redis/Valkey:
```go
type RateLimitStore interface {
    Allow(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, remaining int, resetAt time.Time, err error)
}
```
Pass it with `di.WithRateLimitStore(store)` and configure `di.WithTrustedProxies("10.0.0.0/8", "127.0.0.1")` so spoofed `X-Forwarded-For` headers from untrusted clients are ignored. On `<route>`, choose key strategy via `rateLimitBy="ip|user|user_or_ip"`.

---

## 5. Dynamic Status, Cookies, Headers, Multipart & Streams

Inside `<usecase>`, override HTTP response metadata cleanly through `ctx` without importing `net/http`:
```go
if replayed {
    welsiprt.SetStatus(ctx, 200)
    welsiprt.SetHeader(ctx, "X-Idempotency-Replayed", "true")
} else {
    welsiprt.SetCookie(ctx, welsiprt.Cookie{Name: "sid", Value: sid, HttpOnly: true, SameSite: welsiprt.SameSiteLax})
}
```
- **Multipart uploads**: `<route method="POST" path="/uploads" content="multipart" maxMemory="32MB" />` with `*welsiprt.UploadedFile @from("file.avatar")` and `@from("form.caption")`.
- **Binary/file downloads**: `<route method="GET" path="/export" response="stream" />` calling `welsiprt.SetStream(ctx, "text/csv", "export.csv", reader)`.

---

## 6. Resource-Scoped Authorization & CSRF

- **Resource-scoped `Authorizer`**: implement `welsiprt.Authorizer` (`Authorize(ctx, claims, rule, r) error`) and pass `di.WithAuthorizer(...)` so `<route auth="guild:admin" />` can check `r.PathValue("guild_id")` against membership/role tables.
- **CSRF middleware**: enable `di.WithCSRF(welsiprt.CSRFConfig{TrustedOrigins: []string{...}, BypassPatterns: []string{"POST /webhooks/*"}})` to protect cookie-authenticated endpoints using Fetch Metadata / Origin checks (`http.CrossOriginProtection` on Go 1.25+, stdlib equivalent on Go 1.24).

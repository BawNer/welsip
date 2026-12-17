# Welsip Benchmarks

Reproducible benchmarks comparing **welsip `v1.11.1`** and **welsip `v1.0.0`** (`github.com/BawNer/gwan@v1.0.0`) against the baseline Go HTTP set:

- **`net/http`** (Go stdlib baseline with hand-written validation)
- **`chi`** (`github.com/go-chi/chi/v5` + `github.com/go-playground/validator/v10`)
- **`gin`** (`github.com/gin-gonic/gin` in `ReleaseMode` with `gin.New()` and built-in `validator/v10`)
- **`go-kratos`** (`github.com/go-kratos/kratos/v2/transport/http` + `ctx.Middleware(...)` + `validator/v10`)

> All external benchmark dependencies (including `github.com/BawNer/gwan v1.0.0`) are isolated in [`benchmarks/go.mod`](go.mod). The root `go.mod` of `welsip` stays at **0 external dependencies**.

## Environment

- **Welsip**: `v1.11.1` (workspace) vs `v1.0.0` (`github.com/BawNer/gwan@v1.0.0`)
- **CPU**: Apple M1 Pro (10 cores)
- **OS**: macOS (`darwin/arm64`)
- **Go**: `go1.26.0` (used by `benchmarks/go.mod` due to `validator/v10 v10.30.6`; root `go.mod` targets `go 1.24`)
- **Versions**:
  - `github.com/BawNer/gwan v1.0.0`
  - `github.com/go-kratos/kratos/v2 v2.9.2`
  - `github.com/gin-gonic/gin v1.12.0`
  - `github.com/go-chi/chi/v5 v5.5.0`
  - `github.com/go-playground/validator/v10 v10.30.6`

## Fairness & Methodology

1. **Identical API surface**: Every framework implements the same routes:
   - `POST /api/v1/orders` → HTTP `201`, JSON decode + 5-field validation (`user_id` required/min=3/max=64, `email` required/email, `coupon` max=32, `status` required/min=2/max=20, `items` min=1) + deterministic order total calculation.
   - `GET /api/v1/orders/{id}` → HTTP `200`, path parameter binding + deterministic `*Order` JSON response.
   - `GET /api/v1/auth/orders/{id}` (`net/http`, `welsip v1.0.0`, `welsip v1.11.1`) → HTTP `200`, Bearer auth + `Claims` + path param binding + deterministic `*Order` JSON response.
   - Invalid `POST` payloads return HTTP `400`.
2. **Semantic note on `welsip v1.0.0`**: `v1.0.0` predates `@validate("email")`, UTF-8 rune-count length checks, multi-field validation error aggregation, and `http.MaxBytesReader` 413 handling. As a result, [`welsipv10app`](welsipv10app) checks `Email` with `@validate("required")` only, uses byte `len(...)`, and stops on the first validation error.
3. **Parity verified**: [`parity_test.go`](parity_test.go) asserts identical status codes and response payloads across all 6 targets before benchmarking.
4. **No extra middleware**: Logging, recovery, metrics, rate-limiting, and internal health routes (`DisableInternalRoutes: true` for `v1.11.1`) are disabled across all targets.
5. **Zero-allocation writer**: HTTP benchmarks use an in-memory `discardResponseWriter` instead of `httptest.ResponseRecorder` so test-harness buffer allocations do not distort framework numbers.
6. **Medians of 3 runs**: All results below are medians from `-count=3 -benchmem`.

---

## 1. HTTP End-to-End Performance

### `GET /api/v1/orders/{id}` (path param + JSON response)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| **`welsip v1.11.1`** | **256.5** | **160** | **3** | **0.41x** |
| `gin` | 542.2 | 336 | 4 | 0.86x |
| `net/http` | 631.5 | 176 | 4 | 1.00x |
| `welsip v1.0.0` | 641.2 | 176 | 4 | 1.02x |
| `chi` | 871.5 | 865 | 7 | 1.38x |
| `go-kratos` | 2533.0 | 2773 | 26 | 4.01x |

### `GET /api/v1/auth/orders/{id}` (auth Bearer check + Claims + path param + JSON response)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| **`welsip v1.11.1`** | **283.4** | **160** | **3** | **0.39x** |
| `net/http` | 733.2 | 224 | 5 | 1.00x |
| `welsip v1.0.0` | 846.7 | 544 | 6 | 1.15x |

### `POST /api/v1/orders` — Valid Payload (JSON decode + 5-field validation + JSON encode `201`)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| **`welsip v1.11.1`** | **747.5** | **368** | **11** | **0.23x** |
| `welsip v1.0.0` *(no email/rune check)* | 3082 | 1401 | 24 | 0.95x |
| `net/http` | 3243 | 1537 | 29 | 1.00x |
| `gin` | 4283 | 1689 | 34 | 1.32x |
| `chi` | 4387 | 2076 | 32 | 1.35x |
| `go-kratos` | 5933 | 3398 | 52 | 1.83x |

### `POST /api/v1/orders` — Valid Payload (Parallel, `b.RunParallel`)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| **`welsip v1.11.1`** | **221.7** | **368** | **11** | **0.23x** |
| `welsip v1.0.0` *(no email/rune check)* | 919.1 | 1400 | 24 | 0.95x |
| `net/http` | 969.4 | 1536 | 29 | 1.00x |
| `gin` | 1147.0 | 1645 | 34 | 1.18x |
| `chi` | 1262.0 | 2028 | 32 | 1.30x |
| `go-kratos` | 1807.0 | 3302 | 52 | 1.86x |

### `POST /api/v1/orders` — Invalid Payload (JSON decode + validation failure `400`)

> Note: `net/http` and `welsip v1.0.0` stop on the first validation error, whereas `welsip v1.11.1`, `chi`, `gin`, and `go-kratos` collect all per-field validation errors into a structured response.

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| **`welsip v1.11.1` (all fields)** | **1106** | **877** | **10** | **0.65x** |
| `net/http` (first error) | 1704 | 1225 | 17 | 1.00x |
| `welsip v1.0.0` (first error) | 2202 | 1346 | 24 | 1.29x |
| `chi` (all fields) | 4581 | 4261 | 59 | 2.69x |
| `gin` (all fields) | 4671 | 4309 | 65 | 2.74x |
| `go-kratos` (all fields) | 8378 | 7601 | 106 | 4.92x |

---

## 2. Input Validation Microbenchmark

Compares direct struct validation on the 5-field `CreateOrderInput` struct:

| Validator | Valid: ns/op | Valid: B/op (allocs) | Invalid: ns/op | Invalid: B/op (allocs) |
| --- | ---: | ---: | ---: | ---: |
| `welsip v1.0.0` *(no email/rune, first error)* | 19.22 | 0 (0) | 25.40 | 32 (1) |
| **`welsip v1.11.1`** *(RFC email + UTF-8 rune, all fields)* | **55.26** | **0 (0)** | **357.3** | **656 (4)** |
| `handwritten` *(net/mail + UTF-8 rune, first error)* | 223.6 | 96 (5) | 19.91 | 16 (1) |
| `go-playground/validator` *(all fields)* | 1026.0 | 196 (6) | 937.6 | 1032 (21) |

- On **valid** payloads, `welsip v1.11.1`'s compile-time `Validate()` + zero-alloc `IsValidEmail` + CSE runs in **55.26 ns with 0 B / 0 allocs** — **18.6x faster** than `go-playground/validator/v10` and **4.0x faster** than handwritten Go (`net/mail.ParseAddress`).
- On **invalid** payloads collecting all field errors, `welsip v1.11.1` runs in **357.3 ns / 4 allocs** vs `go-playground/validator`'s **937.6 ns / 21 allocs**.

---

## 3. Caching Primitives (`runtime/welsiprt`)

Measured via `go test -run=^$ -bench='BenchmarkCache_' -benchmem -count=3 ./runtime/welsiprt` (`v1.10.0`+, `BenchmarkCache_*` in root module):

| Primitive | ns/op (median) | B/op | allocs/op | Notes |
| --- | ---: | ---: | ---: | --- |
| `MemoCache.Lookup("")` (`@memo("static")` singleton) | **13.17** | **0** | **0** | Lock-free `atomic.Pointer` |
| `MemoCache.Lookup(key)` (`@memo(...)` keyed) | **77.74** | **0** | **0** | 32 cache-line-padded shards + FNV-1a |
| `Cached[T]` hit (`AppendJSON` + `JSONScanner`) | **214.3** | **100** | **3** | Zero `reflect`, pooled JSON buffers |
| `CachedSWR[T]` hit (9B binary header) | **285.0** | **99** | **3** | `[0x01][8B FreshUntil]` + SWR background refresh |
| `RouteResponseCache` + `WriteCachedHTTP` | **720.2** | **1072** | **11** | Includes `httptest.NewRecorder` + `ETag` / `X-Welsip-Cache` |

---

## 4. `welsipc` Compiler Throughput (`v1.0.0` vs `v1.11.1`)

Measured via `compiler.Compile(dir)` on synthetic `"edition": "2026"` projects with 10, 50, and 100 features (50% `POST` with `<contract>` validation + arrow `.filter`/`.reduce` sugar, 50% `GET` with path params and domain error mapping):

| Project Size | `v1.0.0` Full Build | `v1.11.1` Full Build | `v1.0.0` Incremental No-Op | `v1.11.1` Incremental No-Op |
| --- | ---: | ---: | ---: | ---: |
| 10 features | 11.52 ms (1.43 MB, 23.9k) | **13.89 ms** (3.15 MB, 56.0k) | 9.88 ms (1.46 MB, 23.8k) | **8.49 ms** (1.48 MB, 17.4k) |
| 50 features | 49.99 ms (6.44 MB, 106.6k) | **57.20 ms** (13.73 MB, 239.0k) | 43.77 ms (6.58 MB, 106.3k) | **38.19 ms** (6.49 MB, 83.0k) |
| 100 features | 98.95 ms (12.71 MB, 209.9k) | **107.79 ms** (28.01 MB, 467.4k) | 84.31 ms (12.94 MB, 209.3k) | **73.49 ms** (12.85 MB, 164.9k) |

Despite generating static routers, `JSONScanner` decoders, `AppendJSON` encoders, and edge-cache wiring in `v1.11.1`, 100-feature incremental no-op builds run in **73.49 ms** (**13% faster** and **−21% allocs** vs `v1.0.0`).

---

## 5. Engineering Footprint

Measured on isolated binary entrypoints under [`bins/`](bins) via [`scripts/engineering_metrics.sh`](scripts/engineering_metrics.sh) (`GOCACHE` cleared per target):

| Target | External Modules | Total Packages | Cold Build (s) | Binary Size (MB) | Stripped (`-s -w`, MB) |
| --- | ---: | ---: | ---: | ---: | ---: |
| `nethttp` | 0 | 189 | 4.67 | 8.05 | 5.51 |
| `welsip_v1_0` | 0 | 200 | 4.67 | 8.09 | 5.55 |
| **`welsip` (`v1.11.1`)** | **0** | **200** | **4.78** | **8.14** | **5.58** |
| `chi` | 9 | 217 | 5.06 | 11.91 | 8.23 |
| `go-kratos` | 18 | 308 | 5.59 | 16.17 | 11.11 |
| `gin` | 19 | 314 | 10.58 | 28.24 | 19.14 |

---

## Evolution Summary: `v1.0.0` → `v1.11.1`

| Benchmark | `welsip v1.0.0` | `welsip v1.11.1` | Change |
| --- | ---: | ---: | --- |
| `GET /api/v1/orders/{id}` | 641.2 ns (176 B, 4 allocs) | **256.5 ns (160 B, 3 allocs)** | **2.50× faster** (static router + AOT `AppendJSON`) |
| `GET /api/v1/auth/orders/{id}` | 846.7 ns (544 B, 6 allocs) | **283.4 ns (160 B, 3 allocs)** | **2.99× faster** (stateless auth + static router) |
| `POST /api/v1/orders` (Valid) | 3082 ns (1401 B, 24 allocs) | **747.5 ns (368 B, 11 allocs)** | **4.12× faster**, **−74% bytes**, **−54% allocs** (`JSONScanner` + `AppendJSON`) |
| `POST /api/v1/orders` (Parallel) | 919.1 ns (1400 B, 24 allocs) | **221.7 ns (368 B, 11 allocs)** | **4.15× faster** (**4.37× faster** than `net/http`) |
| `POST /api/v1/orders` (Invalid) | 2202 ns (1346 B, 24 allocs) | **1106 ns (877 B, 10 allocs)** | **1.99× faster** while collecting all field errors |
| Compiler Incremental (100 feat.) | 84.31 ms (12.94 MB, 209.3k) | **73.49 ms (12.85 MB, 164.9k)** | **1.15× faster**, **−21% allocs** |
| Stripped Binary Size | 5.55 MB (0 ext deps) | **5.58 MB (0 ext deps)** | **+0.03 MB** across 11 releases |

---

## Reproducing

```bash
# 1. Verify response parity across all 6 targets
cd benchmarks && go test -v ./...

# 2. Run HTTP and validation benchmarks
cd benchmarks && go test -run=^$ -bench='BenchmarkHTTP|BenchmarkValidate' -benchmem -count=3 .

# 3. Run welsipc compiler benchmarks (v1.0.0 vs v1.11.1)
cd benchmarks && go test -run=^$ -bench='BenchmarkCompiler' -benchmem -count=3 -benchtime=500ms .

# 4. Run runtime cache microbenchmarks
go test -run=^$ -bench='BenchmarkCache_' -benchmem -count=3 ./runtime/welsiprt

# 5. Measure dependencies, cold build time, and binary sizes
cd benchmarks && ./scripts/engineering_metrics.sh
```

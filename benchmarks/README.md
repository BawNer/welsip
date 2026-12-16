# Welsip Benchmarks

Reproducible benchmarks comparing **welsip** (`v1.6.0`, `.wsp` compiled into `httpstd` + `net/http` + zero-reflection validation) against:

- **`net/http`** (Go stdlib baseline with hand-written validation)
- **`chi`** (`github.com/go-chi/chi/v5` + `github.com/go-playground/validator/v10`)
- **`gin`** (`github.com/gin-gonic/gin` in `ReleaseMode` with `gin.New()` and built-in `validator/v10`)
- **`go-kratos`** (`github.com/go-kratos/kratos/v2/transport/http` + `ctx.Middleware(...)` + `validator/v10`)

> All external benchmark dependencies are isolated in [`benchmarks/go.mod`](go.mod). The root `go.mod` of `welsip` stays at **0 external dependencies**.

## Environment

- **Welsip**: `v1.6.0`
- **CPU**: Apple M1 Pro (10 cores)
- **OS**: macOS 27.0.1 (`darwin/arm64`)
- **Go**: `go1.26.0` (used by `benchmarks/go.mod` due to `validator/v10 v10.30.6`)
- **Versions**:
  - `github.com/go-kratos/kratos/v2 v2.9.2`
  - `github.com/gin-gonic/gin v1.12.0`
  - `github.com/go-chi/chi/v5 v5.5.0`
  - `github.com/go-playground/validator/v10 v10.30.6`

## Fairness & Methodology

1. **Identical API surface**: Every framework implements the same 2 routes:
   - `POST /api/v1/orders` → HTTP `201`, JSON decode + 5-field validation (`user_id` required/min=3/max=64, `email` required/email, `coupon` max=32, `status` required/min=2/max=20, `items` min=1) + deterministic order total calculation.
   - `GET /api/v1/orders/{id}` → HTTP `200`, path parameter binding + deterministic `*Order` JSON response.
   - Invalid `POST` payloads return HTTP `400`.
2. **Parity verified**: [`parity_test.go`](parity_test.go) asserts identical status codes and response payloads across all 5 targets before benchmarking.
3. **No extra middleware**: Logging, recovery, metrics, rate-limiting, and internal health routes (`DisableInternalRoutes: true` for `welsip`) are disabled across all targets.
4. **Zero-allocation writer**: HTTP benchmarks use an in-memory `discardResponseWriter` instead of `httptest.ResponseRecorder` so test-harness buffer allocations do not distort framework numbers.
5. **Medians of 3 runs**: All results below are medians from `-count=3 -benchmem`.

---

## 1. HTTP End-to-End Performance

### `GET /api/v1/orders/{id}` (path param + JSON response)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| `gin` | 510.0 | 336 | 4 | 0.84x |
| `net/http` | 605.4 | 176 | 4 | 1.00x |
| `chi` | 800.1 | 865 | 7 | 1.32x |
| **`welsip`** | **807.7** | **688** | **7** | **1.33x** |
| `go-kratos` | 2200.0 | 2772 | 26 | 3.63x |

### `GET /api/v1/auth/orders/{id}` (auth Bearer check + Claims + path param + JSON response)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| `net/http` | 709.3 | 224 | 5 | 1.00x |
| **`welsip`** | **929.2** | **688** | **7** | **1.31x** |

> Because `RequestState` bundles `ResponseMeta` (inline value), request metadata, and `Claims` behind a single `context.WithValue`, enabling `auth="user"` on a route adds **0 extra allocations** (`7 allocs`, `688 B/op`, identical to non-auth `GET`).

### `POST /api/v1/orders` — Valid Payload (JSON decode + 5-field validation + JSON encode `201`)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| `net/http` | 3136 | 1537 | 29 | 1.00x |
| **`welsip`** | **3481** | **2049** | **32** | **1.11x** |
| `gin` | 4160 | 1673 | 34 | 1.33x |
| `chi` | 4204 | 2059 | 32 | 1.34x |
| `go-kratos` | 5498 | 3362 | 52 | 1.75x |

### `POST /api/v1/orders` — Valid Payload (Parallel, `b.RunParallel`)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| `net/http` | 1046.0 | 1536 | 29 | 1.00x |
| `gin` | 1163.0 | 1649 | 34 | 1.11x |
| **`welsip`** | **1228.0** | **2049** | **32** | **1.17x** |
| `chi` | 1255.0 | 2031 | 32 | 1.20x |
| `go-kratos` | 1786.0 | 3308 | 52 | 1.71x |

### `POST /api/v1/orders` — Invalid Payload (JSON decode + validation failure `400`)

> Note: `net/http` uses early-return hand-written validation (stops on first error), whereas `welsip`, `chi`, `gin`, and `go-kratos` collect all per-field validation errors.

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| `net/http` (first error) | 1636 | 1224 | 17 | 1.00x |
| **`welsip` (all fields)** | **3878** | **3505** | **51** | **2.37x** |
| `chi` (all fields) | 4350 | 4259 | 59 | 2.66x |
| `gin` (all fields) | 4559 | 4307 | 65 | 2.79x |
| `go-kratos` (all fields) | 7776 | 7596 | 106 | 4.75x |

---

## 2. Input Validation Microbenchmark

Compares direct struct validation on the 5-field `CreateOrderInput` struct:

| Validator | Valid: ns/op | Valid: B/op (allocs) | Invalid: ns/op | Invalid: B/op (allocs) |
| --- | ---: | ---: | ---: | ---: |
| `handwritten` (early return on invalid) | 216.2 | 96 (5) | 19.28 | 16 (1) |
| **`welsip` generated** (all fields) | **236.5** | **96 (5)** | **765.7** | **1296 (16)** |
| `go-playground/validator` (all fields) | 1026.0 | 196 (6) | 875.1 | 1032 (21) |

- On **valid** payloads, `welsip`'s compile-time generated `Validate()` is **4.3x faster** than `go-playground/validator/v10` (and within ~20 ns of hand-written code, with the same 5 allocs from `net/mail.ParseAddress`).
- On **invalid** payloads where all field errors are collected, removing `_seen` map and `_addErr` closure in `v1.6.0` sped up `Validate()` from **860.5 ns → 765.7 ns** (`-11%`), outperforming `go-playground/validator` in both latency (`765.7 ns` vs `875.1 ns`) and allocations (`16` vs `21`).

---

## 3. `welsipc` Compiler Throughput

Measured via `compiler.Compile(dir)` on synthetic `.wsp` projects with 10, 50, and 100 features (50% `POST` with `<contract>` validation + arrow `.filter`/`.reduce` sugar, 50% `GET` with path params and domain error mapping):

| Project Size | Full Build (`internal/gen` removed) | Incremental No-Op (`0` files written) |
| --- | ---: | ---: |
| 10 features | 11.92 ms (2.26 MB, 38.1k allocs) | 7.45 ms (0.96 MB, 10.6k allocs) |
| 50 features | 50.07 ms (9.91 MB, 167.9k allocs) | 34.71 ms (4.30 MB, 49.6k allocs) |
| 100 features | 98.81 ms (19.35 MB, 330.0k allocs) | 67.87 ms (8.53 MB, 98.3k allocs) |

---

## 4. Engineering Footprint

Measured on isolated binary entrypoints under [`bins/`](bins) via [`scripts/engineering_metrics.sh`](scripts/engineering_metrics.sh) (`GOCACHE` cleared per target):

| Target | External Modules | Total Packages | Cold Build (s) | Binary Size (MB) | Stripped (`-s -w`, MB) |
| --- | ---: | ---: | ---: | ---: | ---: |
| `nethttp` | 0 | 189 | 4.73 | 8.05 | 5.51 |
| **`welsip`** | **0** | **200** | **4.70** | **8.19** | **5.61** |
| `chi` | 9 | 217 | 5.18 | 11.91 | 8.23 |
| `go-kratos` | 18 | 308 | 6.06 | 16.17 | 11.11 |
| `gin` | 19 | 314 | 10.59 | 28.24 | 19.14 |

---

## Key Takeaways & Optimization Notes (`v1.6.0`)

### `v1.5.0` → `v1.6.0` Measured Gains
1. **Single-allocation `RequestState` + lazy `ResponseMeta.Headers`**: Embedding `ResponseMeta` by value inside `RequestState` and deferring `make(http.Header)` allocation dropped **2 heap allocations from every HTTP route** (`GET`: `9 → 7 allocs`, `849 ns → 808 ns`; `POST Valid`: `34 → 32 allocs`; `POST Invalid`: `53 → 51 allocs`), and auth routes run with **0 extra allocations** (`7 allocs`, `688 B/op`).
2. **Zero-map generated `Validate()`**: Replacing `_seen := map[string]struct{}{}` and the `_addErr` closure with static `if ... else if ...` branches per field cut invalid-input validation latency by **11%** (`860.5 ns → 765.7 ns`).
3. **Faster `welsipc` compiler & incremental no-op**: Single-pass `gofmt` when no `//line` directive is needed, parallel formatting for `>4` pending files, and raw-input → formatted SHA-256 caching cut **100-feature full build from `123.0 ms → 98.8 ms` (`-20%`)** and **incremental no-op from `113.9 ms → 67.9 ms` (`-40%` time, `-64%` bytes, `-77%` allocs)**.

---

## Reproducing

```bash
# 1. Verify response parity across all 5 frameworks
cd benchmarks && go test -v ./...

# 2. Run HTTP and validation benchmarks
cd benchmarks && go test -run=^$ -bench='BenchmarkHTTP|BenchmarkValidate' -benchmem -count=3 .

# 3. Run welsipc compiler benchmarks
cd benchmarks && go test -run=^$ -bench='BenchmarkCompiler' -benchmem -count=3 -benchtime=500ms .

# 4. Measure dependencies, cold build time, and binary sizes
cd benchmarks && ./scripts/engineering_metrics.sh
```

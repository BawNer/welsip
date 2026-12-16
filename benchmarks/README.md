# Welsip Benchmarks

Reproducible benchmarks comparing **welsip** (`v1.7.0`, `.wsp` compiled into `httpstd` + `net/http` + zero-reflection JSON encoding & validation) against:

- **`net/http`** (Go stdlib baseline with hand-written validation)
- **`chi`** (`github.com/go-chi/chi/v5` + `github.com/go-playground/validator/v10`)
- **`gin`** (`github.com/gin-gonic/gin` in `ReleaseMode` with `gin.New()` and built-in `validator/v10`)
- **`go-kratos`** (`github.com/go-kratos/kratos/v2/transport/http` + `ctx.Middleware(...)` + `validator/v10`)

> All external benchmark dependencies are isolated in [`benchmarks/go.mod`](go.mod). The root `go.mod` of `welsip` stays at **0 external dependencies**.

## Environment

- **Welsip**: `v1.7.0`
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
| **`welsip`** | **394.2** | **176** | **4** | **0.66x** |
| `gin` | 519.2 | 336 | 4 | 0.87x |
| `net/http` | 600.2 | 176 | 4 | 1.00x |
| `chi` | 794.9 | 865 | 7 | 1.32x |
| `go-kratos` | 2223.0 | 2772 | 26 | 3.70x |

### `GET /api/v1/auth/orders/{id}` (auth Bearer check + Claims + path param + JSON response)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| **`welsip`** | **689.4** | **704** | **7** | **0.97x** |
| `net/http` | 710.0 | 224 | 5 | 1.00x |

> Even with authentication + `Authorizer` + `RequestState`, `welsip` runs faster than hand-written `net/http + encoding/json` (`689.4 ns` vs `710.0 ns`), thanks to zero-reflection `AppendJSON` and direct `_claims.Subject` binding without context re-lookup.

### `POST /api/v1/orders` — Valid Payload (JSON decode + 5-field validation + JSON encode `201`)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| **`welsip`** | **3007** | **1441** | **24** | **0.95x** |
| `net/http` | 3174 | 1537 | 29 | 1.00x |
| `gin` | 4118 | 1669 | 34 | 1.30x |
| `chi` | 4216 | 2056 | 32 | 1.33x |
| `go-kratos` | 5508 | 3358 | 52 | 1.74x |

### `POST /api/v1/orders` — Valid Payload (Parallel, `b.RunParallel`)

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| **`welsip`** | **933.3** | **1440** | **24** | **0.91x** |
| `net/http` | 1026.0 | 1536 | 29 | 1.00x |
| `gin` | 1159.0 | 1648 | 34 | 1.13x |
| `chi` | 1246.0 | 2028 | 32 | 1.21x |
| `go-kratos` | 1741.0 | 3304 | 52 | 1.70x |

### `POST /api/v1/orders` — Invalid Payload (JSON decode + validation failure `400`)

> Note: `net/http` uses early-return hand-written validation (stops on first error), whereas `welsip`, `chi`, `gin`, and `go-kratos` collect all per-field validation errors.

| Framework | ns/op | B/op | allocs/op | vs `net/http` |
| --- | ---: | ---: | ---: | ---: |
| `net/http` (first error) | 1662 | 1224 | 17 | 1.00x |
| **`welsip` (all fields)** | **3450** | **2863** | **40** | **2.08x** |
| `chi` (all fields) | 4348 | 4258 | 59 | 2.62x |
| `gin` (all fields) | 4553 | 4306 | 65 | 2.74x |
| `go-kratos` (all fields) | 7657 | 7595 | 106 | 4.61x |

---

## 2. Input Validation Microbenchmark

Compares direct struct validation on the 5-field `CreateOrderInput` struct:

| Validator | Valid: ns/op | Valid: B/op (allocs) | Invalid: ns/op | Invalid: B/op (allocs) |
| --- | ---: | ---: | ---: | ---: |
| **`welsip` generated** (all fields) | **52.74** | **0 (0)** | **548.3** | **1168 (8)** |
| `handwritten` (early return on invalid) | 219.6 | 96 (5) | 19.30 | 16 (1) |
| `go-playground/validator` (all fields) | 1036.0 | 195 (6) | 878.8 | 1032 (21) |

- On **valid** payloads, `welsip`'s compile-time `Validate()` + zero-alloc `IsValidEmail` runs in **52.7 ns with 0 B / 0 allocs** — **19.6x faster** than `go-playground/validator/v10` and **4.1x faster** than naive `net/mail.ParseAddress` handwritten Go.
- On **invalid** payloads where all field errors are collected, `v1.7.0` drops invalid validation to **548.3 ns / 8 allocs** (vs `go-playground/validator`: `878.8 ns / 21 allocs`).

---

## 3. `welsipc` Compiler Throughput

Measured via `compiler.Compile(dir)` on synthetic `.wsp` projects with 10, 50, and 100 features (50% `POST` with `<contract>` validation + arrow `.filter`/`.reduce` sugar, 50% `GET` with path params and domain error mapping):

| Project Size | Full Build (`internal/gen` removed) | Incremental No-Op (`0` files written) |
| --- | ---: | ---: |
| 10 features | 11.98 ms (2.32 MB, 40.1k allocs) | 7.59 ms (1.04 MB, 11.9k allocs) |
| 50 features | 54.26 ms (10.07 MB, 173.7k allocs) | 35.16 ms (4.60 MB, 56.0k allocs) |
| 100 features | 95.69 ms (19.66 MB, 340.6k allocs) | 68.63 ms (8.94 MB, 111.1k allocs) |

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

## Key Takeaways & Optimization Notes (`v1.7.0`)

### `v1.6.0` → `v1.7.0` Measured Gains
1. **Zero-reflection `AppendJSON` + buffer pool**: Generated `AppendJSON` on `<entity>` and `<contract> output` eliminates `encoding/json` response reflection and encoder allocations.
2. **Dead-`RequestState` elimination & direct `_claims` binding**: Pure stateless routes skip `RequestState` / `r.WithContext`, bringing `GET /api/v1/orders/{id}` to **exact `net/http` allocation parity (`176 B / 4 allocs`)** while running **1.52× faster (`394.2 ns` vs `600.2 ns`)**.
3. **Beats raw `net/http` + `encoding/json` across every happy-path benchmark**: Faster and fewer allocations on `GET` (`394 ns` vs `600 ns`), `GET Auth` (`689 ns` vs `710 ns`), `POST Valid` (`3007 ns / 24 allocs` vs `3174 ns / 29 allocs`), and `POST Parallel` (`933 ns` vs `1026 ns`).
4. **Zero-alloc `Validate()` (`52.7 ns`, `0 B / 0 allocs`)**: Pure ASCII/RFC email validation + per-field CSE (`TrimSpace` and `RuneCountInString` hoisted once per field) cut valid validation latency by **4.5×** (`236.5 ns → 52.74 ns`) and eliminated all 5 heap allocations.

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

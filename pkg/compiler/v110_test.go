package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func writeV110File(tb testing.TB, p, content string) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0644); err != nil {
		tb.Fatal(err)
	}
}

func TestV110RouteCacheGuardrails(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		wantErr string
	}{
		{
			name: "post_cache_rejected",
			src: `
<route method="POST" path="/items" status="201" cache="30s" />
<contract>
  input { Name string }
  output { ID string }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>`,
			wantErr: "only supported on GET/HEAD",
		},
		{
			name: "stream_cache_rejected",
			src: `
<route method="GET" path="/file" status="200" response="stream" cache="30s" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>`,
			wantErr: "incompatible with response=\"stream\"",
		},
		{
			name: "static_swr_rejected",
			src: `
<route method="GET" path="/cfg" status="200" cache="static" swr="1m" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>`,
			wantErr: "swr is not allowed with cache=\"static\"",
		},
		{
			name: "swr_without_cache_rejected",
			src: `
<route method="GET" path="/cfg" status="200" swr="1m" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>`,
			wantErr: "swr requires cache",
		},
		{
			name: "vary_without_cache_rejected",
			src: `
<route method="GET" path="/cfg" status="200" vary="query" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>`,
			wantErr: "vary requires cache",
		},
		{
			name: "invalidateOn_without_cache_rejected",
			src: `
<route method="GET" path="/cfg" status="200" invalidateOn="cfg.updated" />
<contract>
  input {}
  output {}
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{}, nil }
</usecase>`,
			wantErr: "invalidateOn requires cache",
		},
		{
			name: "auth_cache_without_vary_auth_rejected",
			src: `
<route method="GET" path="/me" status="200" auth="user" cache="30s" />
<contract>
  input { UserID string @from("auth.sub") }
  output { UserID string }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) { return Output{UserID: in.UserID}, nil }
</usecase>`,
			wantErr: `requires vary="auth"`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tmp := t.TempDir()
			writeV110File(t, filepath.Join(tmp, "go.mod"), "module guardapp\n\ngo 1.24\n")
			writeV110File(t, filepath.Join(tmp, "welsip.json"), `{"module": "guardapp", "edition": "2026", "plugins": ["httpstd"]}`)
			writeV110File(t, filepath.Join(tmp, "features/test/bad.wsp"), tc.src)

			_, _, _, _, err := LoadProject(tmp)
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("LoadProject err = %v, want substring %q", err, tc.wantErr)
			}
		})
	}
}

func setupV110TestProject(tb testing.TB) string {
	tb.Helper()
	repoRoot, err := filepath.Abs("../..")
	if err != nil {
		tb.Fatal(err)
	}
	tmp := tb.TempDir()
	writeV110File(tb, filepath.Join(tmp, "go.mod"), "module v110app\n\ngo 1.24\n\nrequire github.com/BawNer/welsip v0.0.0\n\nreplace github.com/BawNer/welsip => "+filepath.ToSlash(repoRoot)+"\n")
	writeV110File(tb, filepath.Join(tmp, "welsip.json"), `{
  "module": "v110app",
  "edition": "2026",
  "plugins": ["httpstd"],
  "lint": {
    "disable": ["missing-test"]
  }
}`)

	// Component with keyed @memo + invalidateOn (no DB deps, uses Atomic counter injection or global in test)
	writeV110File(tb, filepath.Join(tmp, "components/pricing/tier.wsp"), `
<contract>
  input {
    Code string @validate("required")
  }
  output {
    Code  string
    Price int64
  }
</contract>
<usecase>
  import "sync/atomic"
  var Counter atomic.Int64

  @memo(ttl="1m", key="in.Code", invalidateOn="pricing.changed")
  func Execute(ctx context.Context, in Input) (Output, error) {
    n := Counter.Add(1)
    return Output{Code: in.Code, Price: n * 100}, nil
  }
</usecase>
`)

	// Unkeyed static @memo + EventBus publish endpoint to trigger invalidation
	writeV110File(tb, filepath.Join(tmp, "features/config/get_static.wsp"), `
<route method="GET" path="/api/v1/config" status="200" cache="static" />
<contract>
  input {}
  output {
    Version int64
    Region  string
  }
</contract>
<usecase>
  import "sync/atomic"
  var Hits atomic.Int64

  @memo("static")
  func Execute(ctx context.Context, in Input) (Output, error) {
    n := Hits.Add(1)
    return Output{Version: n, Region: "eu-central"}, nil
  }
</usecase>
`)

	// Uncached GET baseline for benchmarking vs /api/v1/config
	writeV110File(tb, filepath.Join(tmp, "features/config/get_uncached.wsp"), `
<route method="GET" path="/api/v1/config-raw" status="200" />
<contract>
  input {}
  output {
    Version int64
    Region  string
  }
</contract>
<usecase>
  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{Version: 1, Region: "eu-central"}, nil
  }
</usecase>
`)

	// Query + header varied + invalidateOn route
	writeV110File(tb, filepath.Join(tmp, "features/catalog/list.wsp"), `
<route method="GET" path="/api/v1/catalog/{cat}" status="200" cache="30s" vary="query,header:X-Locale" invalidateOn="catalog.updated" />
<contract>
  input {
    Category string @from("path.cat") @validate("required")
    Page     string @from("query.page")
    Locale   string @from("header.X-Locale")
  }
  output {
    Category string
    Page     string
    Locale   string
    Seq      int64
  }
</contract>
<usecase>
  import "sync/atomic"
  var Seq atomic.Int64

  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{
      Category: in.Category,
      Page:     in.Page,
      Locale:   in.Locale,
      Seq:      Seq.Add(1),
    }, nil
  }
</usecase>
`)

	// Auth route requiring vary="auth"
	writeV110File(tb, filepath.Join(tmp, "features/profile/me.wsp"), `
<route method="GET" path="/api/v1/me" status="200" auth="user" cache="30s" vary="auth" />
<contract>
  input {
    UserID string @from("auth.sub")
  }
  output {
    UserID string
    Seq    int64
  }
</contract>
<usecase>
  import "sync/atomic"
  var Seq atomic.Int64

  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{UserID: in.UserID, Seq: Seq.Add(1)}, nil
  }
</usecase>
`)

	// SWR route
	writeV110File(tb, filepath.Join(tmp, "features/stats/summary.wsp"), `
<route method="GET" path="/api/v1/stats" status="200" cache="40ms" swr="2s" />
<contract>
  input {}
  output {
    Tick int64
  }
</contract>
<usecase>
  import "sync/atomic"
  var Tick atomic.Int64

  func Execute(ctx context.Context, in Input) (Output, error) {
    return Output{Tick: Tick.Add(1)}, nil
  }
</usecase>
`)

	// Mutation route publishing invalidation events via EventBus + calling component
	writeV110File(tb, filepath.Join(tmp, "features/catalog/bump.wsp"), `
<route method="POST" path="/api/v1/catalog/bump" status="200" />
<contract>
  input {
    Topic string
    Code  string
  }
  output {
    Price int64
  }
</contract>
<usecase>
  tier := inject[ports.PricingTierComponent]()
  bus := inject[welsiprt.EventBus]()

  func Execute(ctx context.Context, in Input) (Output, error) {
    if in.Topic != "" {
      _ = bus.Publish(ctx, in.Topic, nil)
    }
    res, err := tier.Execute(ctx, ports.PricingTierInput{Code: in.Code})
    if err != nil {
      return Output{}, err
    }
    return Output{Price: res.Price}, nil
  }
</usecase>
`)

	writeV110File(tb, filepath.Join(tmp, "integration_test.go"), `package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/BawNer/welsip/runtime/welsiprt"
	"v110app/internal/gen/di"
)

type stubAuth struct{}

func (stubAuth) Authenticate(r *http.Request) (*welsiprt.Claims, error) {
	sub := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if sub == "" {
		return nil, welsiprt.ErrUnauthorized
	}
	return &welsiprt.Claims{Subject: sub, Roles: []string{"user"}}, nil
}

func TestCachingE2E(t *testing.T) {
	app := di.BuildApp(di.WithAuthenticator(stubAuth{}))
	defer func() { _ = app.Close(context.Background()) }()

	// 1. Static HTTP route cache + ETag + 304 Not Modified
	rec1 := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/api/v1/config", nil))
	if rec1.Code != http.StatusOK || rec1.Header().Get("X-Welsip-Cache") != "MISS" {
		t.Fatalf("config 1: code=%d cache=%q body=%s", rec1.Code, rec1.Header().Get("X-Welsip-Cache"), rec1.Body.String())
	}
	etag := rec1.Header().Get("ETag")
	if etag == "" {
		t.Fatal("expected ETag header")
	}

	rec2 := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/v1/config", nil))
	if rec2.Header().Get("X-Welsip-Cache") != "HIT" || rec2.Body.String() != rec1.Body.String() {
		t.Fatalf("config 2: cache=%q body=%s", rec2.Header().Get("X-Welsip-Cache"), rec2.Body.String())
	}

	req304 := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	req304.Header.Set("If-None-Match", etag)
	rec304 := httptest.NewRecorder()
	app.Handler.ServeHTTP(rec304, req304)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("config 304: code=%d len=%d", rec304.Code, rec304.Body.Len())
	}

	// 2. Vary by path + query + header, plus EventBus invalidateOn
	doCatalog := func(path, locale string) (map[string]any, string) {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("X-Locale", locale)
		rec := httptest.NewRecorder()
		app.Handler.ServeHTTP(rec, req)
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v (%s)", path, err, rec.Body.String())
		}
		return out, rec.Header().Get("X-Welsip-Cache")
	}
	c1, st1 := doCatalog("/api/v1/catalog/books?page=1", "en")
	c1Hit, st1Hit := doCatalog("/api/v1/catalog/books?page=1", "en")
	c2, st2 := doCatalog("/api/v1/catalog/books?page=2", "en")
	c3, st3 := doCatalog("/api/v1/catalog/books?page=1", "ru")
	if st1 != "MISS" || st1Hit != "HIT" || c1["seq"] != c1Hit["seq"] {
		t.Fatalf("expected catalog HIT: (%v,%s) vs (%v,%s)", c1, st1, c1Hit, st1Hit)
	}
	if st2 != "MISS" || st3 != "MISS" || c2["seq"] == c1["seq"] || c3["seq"] == c1["seq"] {
		t.Fatalf("expected separate cache entries for query/header vary: c1=%v c2=%v c3=%v", c1, c2, c3)
	}

	// 3. @memo keyed component + EventBus invalidation for both @memo and catalog route
	bump := func(topic, code string) float64 {
		b := bytes.NewBufferString("{\"topic\":\"" + topic + "\",\"code\":\"" + code + "\"}")
		rec := httptest.NewRecorder()
		app.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/catalog/bump", b))
		if rec.Code != http.StatusOK {
			t.Fatalf("bump %d: %s", rec.Code, rec.Body.String())
		}
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out["price"].(float64)
	}
	p1 := bump("", "vip")
	p2 := bump("", "vip") // @memo hit -> same price
	if p1 != p2 {
		t.Fatalf("@memo component did not cache key vip: %v vs %v", p1, p2)
	}
	p3 := bump("pricing.changed", "vip") // EventBus publishes pricing.changed -> clears memo BEFORE call
	if p3 == p1 {
		t.Fatalf("expected @memo invalidation after EventBus pricing.changed: p1=%v p3=%v", p1, p3)
	}
	// Publish catalog.updated -> invalidates /api/v1/catalog/{cat}
	_ = bump("catalog.updated", "vip")
	_, stAfterInv := doCatalog("/api/v1/catalog/books?page=1", "en")
	if stAfterInv != "MISS" {
		t.Fatalf("expected catalog MISS after EventBus catalog.updated, got %q", stAfterInv)
	}

	// 4. Auth + vary="auth" prevents cross-user leakage and checks auth before cache
	recUnauth := httptest.NewRecorder()
	app.Handler.ServeHTTP(recUnauth, httptest.NewRequest(http.MethodGet, "/api/v1/me", nil))
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauth, got %d", recUnauth.Code)
	}
	doMe := func(user string) (map[string]any, string) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/me", nil)
		req.Header.Set("Authorization", "Bearer "+user)
		rec := httptest.NewRecorder()
		app.Handler.ServeHTTP(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out, rec.Header().Get("X-Welsip-Cache")
	}
	uA1, stA1 := doMe("alice")
	uB1, stB1 := doMe("bob")
	uA2, stA2 := doMe("alice")
	if uA1["user_id"] != "alice" || uB1["user_id"] != "bob" || stA1 != "MISS" || stB1 != "MISS" || stA2 != "HIT" || uA2["seq"] != uA1["seq"] {
		t.Fatalf("vary=auth isolation failed: A1=(%v,%s) B1=(%v,%s) A2=(%v,%s)", uA1, stA1, uB1, stB1, uA2, stA2)
	}

	// 5. SWR route (/api/v1/stats: cache=40ms swr=2s)
	doStats := func() (float64, string) {
		rec := httptest.NewRecorder()
		app.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/stats", nil))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out["tick"].(float64), rec.Header().Get("X-Welsip-Cache")
	}
	t1, s1 := doStats()
	time.Sleep(55 * time.Millisecond)
	t2, s2 := doStats()
	if s1 != "MISS" || s2 != "STALE" || t2 != t1 {
		t.Fatalf("expected STALE serving t1=%v: t2=%v s1=%q s2=%q", t1, t2, s1, s2)
	}
	deadline := time.Now().Add(time.Second)
	refreshed := false
	for time.Now().Before(deadline) {
		tn, sn := doStats()
		if sn == "HIT" && tn > t1 {
			refreshed = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !refreshed {
		t.Fatal("expected SWR background refresh to produce new HIT value")
	}
}

func BenchmarkV110HTTP_UncachedGET(b *testing.B) {
	app := di.BuildApp(di.WithoutDefaultMiddleware(), di.WithAuthenticator(stubAuth{}))
	defer func() { _ = app.Close(context.Background()) }()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/config-raw", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		app.Handler.ServeHTTP(rec, req)
	}
}

func BenchmarkV110HTTP_CachedGET_Static(b *testing.B) {
	app := di.BuildApp(di.WithoutDefaultMiddleware(), di.WithAuthenticator(stubAuth{}))
	defer func() { _ = app.Close(context.Background()) }()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	recWarm := httptest.NewRecorder()
	app.Handler.ServeHTTP(recWarm, req)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		app.Handler.ServeHTTP(rec, req)
	}
}

func BenchmarkV110HTTP_CachedGET_ETag304(b *testing.B) {
	app := di.BuildApp(di.WithoutDefaultMiddleware(), di.WithAuthenticator(stubAuth{}))
	defer func() { _ = app.Close(context.Background()) }()
	warmReq := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	recWarm := httptest.NewRecorder()
	app.Handler.ServeHTTP(recWarm, warmReq)
	etag := recWarm.Header().Get("ETag")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/config", nil)
	req.Header.Set("If-None-Match", etag)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		rec := httptest.NewRecorder()
		app.Handler.ServeHTTP(rec, req)
	}
}
`)

	if _, err := Compile(tmp); err != nil {
		tb.Fatalf("Compile failed: %v", err)
	}
	return tmp
}

func TestV110EndToEndCaching(t *testing.T) {
	tmp := setupV110TestProject(t)
	cmd := exec.Command("go", "test", "-race", "-v", "./...")
	cmd.Dir = tmp
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generated project tests failed: %v\n%s", err, string(out))
	}
}

func BenchmarkV110HTTP(b *testing.B) {
	tmp := setupV110TestProject(b)
	cmd := exec.Command("go", "test", "-run=^$", "-bench=BenchmarkV110HTTP_", "-benchmem", "-count=3", ".")
	cmd.Dir = tmp
	out, err := cmd.CombinedOutput()
	if err != nil {
		b.Fatalf("compiled benchmark failed: %v\n%s", err, string(out))
	}
	b.Logf("\n%s", string(out))
}

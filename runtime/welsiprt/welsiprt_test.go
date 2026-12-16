package welsiprt

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAsyncAndAwait(t *testing.T) {
	ctx := context.Background()
	f0 := Async0(ctx, func() (int, error) { return 42, nil })
	f1 := Async1(ctx, func(s string) (int, error) { return len(s), nil }, "welsip")
	f2 := Async2(ctx, func(a, b int) (int, error) { return a + b, nil }, 10, 20)

	v0, err := f0.Await(ctx)
	if err != nil || v0 != 42 {
		t.Fatalf("Async0 got (%v, %v)", v0, err)
	}
	v1, err := f1.Await(ctx)
	if err != nil || v1 != 6 {
		t.Fatalf("Async1 got (%v, %v)", v1, err)
	}
	v2, err := f2.Await(ctx)
	if err != nil || v2 != 30 {
		t.Fatalf("Async2 got (%v, %v)", v2, err)
	}
}

func TestGroupSuccessAndCancellation(t *testing.T) {
	ctx := context.Background()
	g := NewGroup(ctx)
	s1 := Group1(g, func(n int) (int, error) { return n * 2, nil }, 5)
	s2 := Group2(g, func(a, b string) (string, error) { return a + b, nil }, "wel", "sip")
	if err := g.Wait(); err != nil {
		t.Fatalf("unexpected group error: %v", err)
	}
	if s1.Val() != 10 || s2.Val() != "welsip" {
		t.Fatalf("unexpected slot values: %d %q", s1.Val(), s2.Val())
	}

	// Error cancellation
	wantErr := errors.New("boom")
	g2 := NewGroup(ctx)
	var cancelled atomic.Bool
	Group1(g2, func(c context.Context) (int, error) {
		<-c.Done()
		cancelled.Store(true)
		return 0, c.Err()
	}, g2.Ctx())
	Group0(g2, func() (int, error) {
		time.Sleep(10 * time.Millisecond)
		return 0, wantErr
	})
	err := g2.Wait()
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected %v, got %v", wantErr, err)
	}
	if !cancelled.Load() {
		t.Fatal("expected sibling task context to be cancelled")
	}
}

func TestSliceHelpers(t *testing.T) {
	if got := Coalesce(0, 20); got != 20 {
		t.Fatalf("Coalesce(0, 20) = %d", got)
	}
	if got := Coalesce("ok", "fallback"); got != "ok" {
		t.Fatalf("Coalesce(ok, fallback) = %q", got)
	}

	nums := []int{1, 2, 3, 4}
	evens := Filter(nums, func(n int) bool { return n%2 == 0 })
	if len(evens) != 2 || evens[0] != 2 || evens[1] != 4 {
		t.Fatalf("Filter got %v", evens)
	}
	doubled := Map(evens, func(n int) int { return n * 10 })
	if len(doubled) != 2 || doubled[0] != 20 || doubled[1] != 40 {
		t.Fatalf("Map got %v", doubled)
	}
	sum := Reduce(doubled, 0, func(acc, n int) int { return acc + n })
	if sum != 60 {
		t.Fatalf("Reduce got %d", sum)
	}
}

func TestDomainErrorAndHTTP(t *testing.T) {
	de := NewDomainError("ErrNotFound", "item missing", http.StatusNotFound)
	if HTTPStatusOf(de) != http.StatusNotFound {
		t.Fatalf("expected 404, got %d", HTTPStatusOf(de))
	}
	rec := httptest.NewRecorder()
	WriteError(rec, de)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("expected HTTP 404, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "ErrNotFound") {
		t.Fatalf("expected ErrNotFound in body: %s", rec.Body.String())
	}
}

func TestRetryAndTrace(t *testing.T) {
	ctx := context.Background()
	var calls int
	err := Retry(ctx, 3, func(ctx context.Context) error {
		calls++
		if calls < 3 {
			return errors.New("transient")
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("Retry got calls=%d err=%v", calls, err)
	}

	if err := Trace(ctx, "test.span", func(ctx context.Context) error { return nil }); err != nil {
		t.Fatalf("Trace unexpected error: %v", err)
	}
}

func TestMemoryCacheAndCached(t *testing.T) {
	ctx := context.Background()
	cache := NewMemoryCache()

	var loads int
	loader := func(ctx context.Context) (int, error) {
		loads++
		return 99, nil
	}

	v1, err := Cached(ctx, cache, "k1", 40*time.Millisecond, loader)
	if err != nil || v1 != 99 || loads != 1 {
		t.Fatalf("first Cached got v=%d loads=%d err=%v", v1, loads, err)
	}
	v2, err := Cached(ctx, cache, "k1", 40*time.Millisecond, loader)
	if err != nil || v2 != 99 || loads != 1 {
		t.Fatalf("expected cache hit with loads=1, got v=%d loads=%d err=%v", v2, loads, err)
	}
	time.Sleep(55 * time.Millisecond)
	v3, err := Cached(ctx, cache, "k1", 40*time.Millisecond, loader)
	if err != nil || v3 != 99 || loads != 2 {
		t.Fatalf("expected expired reload with loads=2, got v=%d loads=%d err=%v", v3, loads, err)
	}
}

func TestBearerAuthenticator(t *testing.T) {
	secret := "super-secret"
	auth := NewBearerAuthenticator(secret)
	tok := SignToken(secret, Claims{
		Subject: "user-42",
		Roles:   []string{"admin"},
		Raw:     map[string]string{"tenant": "acme"},
	})

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	claims, err := auth.Authenticate(req)
	if err != nil || claims.Subject != "user-42" {
		t.Fatalf("expected valid claims, got %+v err=%v", claims, err)
	}
	if err := RequireRole(claims, "admin"); err != nil {
		t.Fatalf("expected admin role check pass, got %v", err)
	}
	if err := RequireRole(claims, "superadmin"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected ErrForbidden, got %v", err)
	}
	ctx := WithClaims(context.Background(), claims)
	if ClaimField(ctx, "sub") != "user-42" || ClaimField(ctx, "tenant") != "acme" {
		t.Fatalf("unexpected ClaimField values: sub=%q tenant=%q", ClaimField(ctx, "sub"), ClaimField(ctx, "tenant"))
	}

	badReq := httptest.NewRequest(http.MethodGet, "/", nil)
	badReq.Header.Set("Authorization", "Bearer bad.sig.tok")
	if _, err := auth.Authenticate(badReq); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expected ErrUnauthorized for bad token, got %v", err)
	}
}

func TestRateLimiter(t *testing.T) {
	n, w, err := ParseRateLimit("2/s")
	if err != nil || n != 2 || w != time.Second {
		t.Fatalf("ParseRateLimit got n=%d w=%v err=%v", n, w, err)
	}
	rl := NewRateLimiter(2, 50*time.Millisecond)
	if !rl.Allow("1.2.3.4") || !rl.Allow("1.2.3.4") {
		t.Fatal("first 2 requests should be allowed")
	}
	if rl.Allow("1.2.3.4") {
		t.Fatal("3rd request should be rate limited")
	}
	time.Sleep(60 * time.Millisecond)
	if !rl.Allow("1.2.3.4") {
		t.Fatal("window reset should allow request")
	}
}

func TestEventBusAndCronWorker(t *testing.T) {
	bus := NewMemoryEventBus()
	var got string
	bus.Subscribe("order.created", func(ctx context.Context, payload []byte) error {
		got = string(payload)
		return nil
	})
	if err := bus.Publish(context.Background(), "order.created", map[string]string{"id": "1"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, `"id":"1"`) {
		t.Fatalf("expected event payload, got %q", got)
	}

	var ticks atomic.Int32
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Millisecond)
	defer cancel()
	w := NewCronWorker("test-cron", 15*time.Millisecond, func(ctx context.Context) error {
		ticks.Add(1)
		return nil
	})
	w.Start(ctx)
	if ticks.Load() < 1 {
		t.Fatalf("expected at least 1 cron tick, got %d", ticks.Load())
	}
}

func TestMetricsPrometheusOutput(t *testing.T) {
	reg := NewMetricsRegistry()
	reg.ObserveHTTP("GET", "/api/v1/orders", 200, 12*time.Millisecond)
	reg.ObserveHTTP("GET", "/api/v1/orders", 200, 8*time.Millisecond)
	reg.IncCache(true)
	reg.IncCache(false)
	reg.IncCron("cleanup", false)

	rec := httptest.NewRecorder()
	reg.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	body := rec.Body.String()
	for _, want := range []string{
		`welsip_http_requests_total{method="GET",path="/api/v1/orders",status="200"} 2`,
		`welsip_cache_requests_total{result="hit"} 1`,
		`welsip_cache_requests_total{result="miss"} 1`,
		`welsip_cron_runs_total{worker="cleanup",status="ok"} 1`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("expected %q in prometheus output:\n%s", want, body)
		}
	}
}

func TestHealthRegistry(t *testing.T) {
	hr := NewHealthRegistry()
	recLive := httptest.NewRecorder()
	hr.LiveHandler().ServeHTTP(recLive, httptest.NewRequest(http.MethodGet, "/_welsip/live", nil))
	if recLive.Code != http.StatusOK {
		t.Fatalf("expected 200 live, got %d", recLive.Code)
	}

	hr.Register("cache", func(ctx context.Context) error { return nil })
	recOK := httptest.NewRecorder()
	hr.ReadyHandler().ServeHTTP(recOK, httptest.NewRequest(http.MethodGet, "/_welsip/ready", nil))
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 ready, got %d", recOK.Code)
	}

	hr.Register("db", func(ctx context.Context) error { return errors.New("conn refused") })
	recFail := httptest.NewRecorder()
	hr.ReadyHandler().ServeHTTP(recFail, httptest.NewRequest(http.MethodGet, "/_welsip/ready", nil))
	if recFail.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 not ready, got %d", recFail.Code)
	}
}

type stubSQLState struct {
	mu      sync.Mutex
	applied map[string]string
	execLog []string
}

type stubDriver struct{ state *stubSQLState }

func (d *stubDriver) Open(name string) (driver.Conn, error) { return &stubConn{state: d.state}, nil }

type stubConn struct{ state *stubSQLState }

func (c *stubConn) Prepare(query string) (driver.Stmt, error) { return nil, errors.New("unsupported") }
func (c *stubConn) Close() error                              { return nil }
func (c *stubConn) Begin() (driver.Tx, error)                 { return &stubTx{}, nil }

func (c *stubConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	c.state.execLog = append(c.state.execLog, query)
	if strings.Contains(query, "INSERT INTO welsip_migrations") && len(args) >= 3 {
		ver, _ := args[0].Value.(string)
		ts, _ := args[2].Value.(string)
		c.state.applied[ver] = ts
	}
	return driver.RowsAffected(1), nil
}

func (c *stubConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	c.state.mu.Lock()
	defer c.state.mu.Unlock()
	var rows [][]driver.Value
	for ver, ts := range c.state.applied {
		rows = append(rows, []driver.Value{ver, ts})
	}
	return &stubRows{rows: rows}, nil
}

type stubTx struct{}

func (t *stubTx) Commit() error   { return nil }
func (t *stubTx) Rollback() error { return nil }

type stubRows struct {
	rows [][]driver.Value
	idx  int
}

func (r *stubRows) Columns() []string { return []string{"version", "applied_at"} }
func (r *stubRows) Close() error      { return nil }
func (r *stubRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

var (
	registerStubOnce sync.Once
	sharedStubState  = &stubSQLState{applied: map[string]string{}}
)

func TestMigratorWithStubDriver(t *testing.T) {
	registerStubOnce.Do(func() {
		sql.Register("welsipstub", &stubDriver{state: sharedStubState})
	})

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "001_init.sql"), []byte("CREATE TABLE t (id TEXT);"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "002_idx.sql"), []byte("CREATE INDEX idx_t ON t(id);"), 0o644); err != nil {
		t.Fatal(err)
	}

	migs, err := LoadMigrationsFromDir(dir)
	if err != nil || len(migs) != 2 {
		t.Fatalf("LoadMigrationsFromDir got len=%d err=%v", len(migs), err)
	}

	db, err := sql.Open("welsipstub", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	mig := &Migrator{DB: db}
	applied, err := mig.Up(context.Background(), migs)
	if err != nil || len(applied) != 2 {
		t.Fatalf("first Up got applied=%v err=%v", applied, err)
	}
	applied2, err := mig.Up(context.Background(), migs)
	if err != nil || len(applied2) != 0 {
		t.Fatalf("second Up should be idempotent, got applied=%v err=%v", applied2, err)
	}
	st, err := mig.Status(context.Background(), migs)
	if err != nil || len(st) != 2 || !st[0].Applied || !st[1].Applied {
		t.Fatalf("unexpected Status: %+v err=%v", st, err)
	}
}

func TestProductionMiddlewareChain(t *testing.T) {
	panicHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if RequestIDFromCtx(r.Context()) == "" {
			t.Fatal("expected request id in context")
		}
		panic("boom")
	})

	h := Chain(panicHandler, RequestIDMiddleware, RecoveryMiddleware, AccessLogMiddleware)

	req := httptest.NewRequest(http.MethodGet, "/boom", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on panic, got %d", rec.Code)
	}
	rid := rec.Header().Get("X-Request-ID")
	if len(rid) != 32 {
		t.Fatalf("expected 32-char hex X-Request-ID, got %q", rid)
	}
	if !strings.Contains(rec.Body.String(), `"code":"INTERNAL_ERROR"`) || !strings.Contains(rec.Body.String(), rid) {
		t.Fatalf("unexpected panic JSON response: %s", rec.Body.String())
	}

	// Verify incoming X-Request-ID preservation
	okHandler := Chain(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]string{"rid": RequestIDFromCtx(r.Context())})
	}), RequestIDMiddleware, RecoveryMiddleware, AccessLogMiddleware)

	req2 := httptest.NewRequest(http.MethodGet, "/ok", nil)
	req2.Header.Set("X-Request-ID", "trace-123")
	rec2 := httptest.NewRecorder()
	okHandler.ServeHTTP(rec2, req2)
	if rec2.Header().Get("X-Request-ID") != "trace-123" || !strings.Contains(rec2.Body.String(), "trace-123") {
		t.Fatalf("expected preserved X-Request-ID 'trace-123', got header=%q body=%s", rec2.Header().Get("X-Request-ID"), rec2.Body.String())
	}
}

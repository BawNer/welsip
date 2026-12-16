package welsiprt

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestAppendJSONParityWithStdlib(t *testing.T) {
	cases := []string{
		"",
		"simple-ascii",
		`quotes "here" and \backslash\`,
		"<script>alert('xss') & foo > bar</script>",
		"lines\nand\r\ttabs\x00\x1f",
		"unicode-кириллица-🚀-\u2028-\u2029",
	}
	for _, s := range cases {
		want, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		got := AppendJSONString(nil, s)
		if !bytes.Equal(got, want) {
			t.Fatalf("AppendJSONString(%q) = %s, want %s", s, got, want)
		}
	}

	// Invalid UTF-8 bytes: Go <=1.26 escapes \ufffd while Go 1.27+ emits UTF-8 ; both unmarshal identically.
	bad := string([]byte{0xff, 'a', 0xfe})
	gotBad := AppendJSONString(nil, bad)
	var gotDecoded, wantDecoded string
	if err := json.Unmarshal(gotBad, &gotDecoded); err != nil {
		t.Fatalf("unmarshal AppendJSONString invalid UTF-8: %v (%s)", err, gotBad)
	}
	wantBad, _ := json.Marshal(bad)
	if err := json.Unmarshal(wantBad, &wantDecoded); err != nil {
		t.Fatalf("unmarshal stdlib invalid UTF-8: %v", err)
	}
	if gotDecoded != wantDecoded {
		t.Fatalf("decoded invalid UTF-8 mismatch: got %q, want %q", gotDecoded, wantDecoded)
	}
}

func TestIsValidEmailZeroAlloc(t *testing.T) {
	valid := []string{
		"user@example.com",
		"a.b+tag_1@sub.domain-name.co.uk",
		"user@xn--bcher-kva.example",
	}
	invalid := []string{
		"",
		"plainaddress",
		" user@example.com",
		"user@example.com ",
		"Alice <alice@example.com>",
		"a..b@example.com",
		".a@example.com",
		"a.@example.com",
		"user@.example.com",
		"user@example.com.",
		"user@-example.com",
		"user@example-.com",
		"user@localhost",
		"user@example.123",
		"user@two@example.com",
	}
	for _, e := range valid {
		if !IsValidEmail(e) {
			t.Fatalf("expected valid email %q", e)
		}
	}
	for _, e := range invalid {
		if IsValidEmail(e) {
			t.Fatalf("expected invalid email %q", e)
		}
	}

	allocs := testing.AllocsPerRun(200, func() {
		if !IsValidEmail("buyer.name+vip@orders.example.com") {
			t.Fatal("unexpected false")
		}
	})
	if allocs != 0 {
		t.Fatalf("expected 0 allocs in IsValidEmail, got %v", allocs)
	}
}

func TestLockFreeEventBusMetricsCacheAndRateLimitConcurrency(t *testing.T) {
	bus := NewMemoryEventBus()
	var seen atomic.Int64
	for range 4 {
		bus.Subscribe("evt.ping", func(ctx context.Context, payload []byte) error {
			seen.Add(1)
			return nil
		})
	}

	cache := NewMemoryCache()
	rl := NewMemoryRateLimitStore()
	metrics := NewMetricsRegistry()

	var wg sync.WaitGroup
	for g := range 16 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			ctx := context.Background()
			for i := range 50 {
				if err := bus.Publish(ctx, "evt.ping", map[string]int{"i": i}); err != nil {
					t.Errorf("publish failed: %v", err)
				}
				key := string(rune('a'+(id%8))) + "_key"
				_ = cache.Set(ctx, key, []byte("val"), 50*time.Millisecond)
				_, _, _ = cache.Get(ctx, key)
				_, _, _, _ = rl.Allow(ctx, key, 1000, time.Minute)
				metrics.ObserveHTTP("GET", "/items/{id}", http.StatusOK, time.Microsecond)
				metrics.IncCache(i%2 == 0)
				metrics.IncCron("cleanup", i%10 == 0)
			}
		}(g)
	}
	wg.Wait()

	if seen.Load() != 16*50*4 {
		t.Fatalf("event count = %d, want %d", seen.Load(), 16*50*4)
	}
	prom := metrics.RenderPrometheus()
	if !strings.Contains(prom, "welsip_http_requests_total") || !strings.Contains(prom, "welsip_cron_runs_total") {
		t.Fatalf("unexpected prometheus output:\n%s", prom)
	}
	_ = cache.Sweep(time.Now().Add(time.Second))
	_ = rl.Sweep(time.Now().Add(2 * time.Minute))
}

func TestBackgroundPoolAfterAndSWR(t *testing.T) {
	// 1. BackgroundPool isolates canceled request context, recovers panics, and drains on Shutdown.
	pool := NewBackgroundPool(BackgroundPoolConfig{
		Workers:     2,
		QueueSize:   16,
		TaskTimeout: 2 * time.Second,
		Overflow:    OverflowDrop,
	})
	reqCtx, cancel := context.WithCancel(context.Background())
	cancel() // already canceled before execution

	var ctxActive atomic.Bool
	var ran atomic.Bool
	if !pool.Submit(reqCtx, "panic-task", func(ctx context.Context) error {
		panic("boom")
	}) {
		t.Fatal("expected panic-task to be accepted")
	}
	if !pool.Submit(reqCtx, "ok-task", func(ctx context.Context) error {
		ctxActive.Store(ctx.Err() == nil)
		time.Sleep(15 * time.Millisecond)
		ran.Store(true)
		return nil
	}) {
		t.Fatal("expected ok-task to be accepted")
	}

	if err := pool.Shutdown(context.Background()); err != nil {
		t.Fatalf("pool.Shutdown failed: %v", err)
	}
	if !ctxActive.Load() || !ran.Load() {
		t.Fatalf("expected non-canceled bgCtx and completed task (ctxActive=%v, ran=%v)", ctxActive.Load(), ran.Load())
	}
	if pool.Submit(context.Background(), "after-close", func(ctx context.Context) error { return nil }) {
		t.Fatal("expected Submit after Shutdown to return false")
	}

	// 2. RequestState After hooks
	bgPool2 := NewBackgroundPool(BackgroundPoolConfig{Workers: 2, QueueSize: 8})
	defer bgPool2.Shutdown(context.Background())
	rs := NewRequestStateForConfig(httptest.NewRequest(http.MethodPost, "/ok", nil), nil, bgPool2)
	ctx := WithRequestState(context.Background(), rs)
	var afterRan atomic.Bool
	After(ctx, func(bgCtx context.Context) error {
		afterRan.Store(true)
		return nil
	})
	rs.RunAfterHooks(ctx, "POST /ok")
	if err := bgPool2.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !afterRan.Load() {
		t.Fatal("expected After hook to run")
	}

	// 3. CachedSWR serves stale value immediately and singleflights background refresh.
	cache := NewMemoryCache()
	swrPool := NewBackgroundPool(BackgroundPoolConfig{Workers: 4, QueueSize: 32})
	defer swrPool.Shutdown(context.Background())

	var calls atomic.Int32
	fetch := func(ctx context.Context) (string, error) {
		n := calls.Add(1)
		if n > 1 {
			time.Sleep(25 * time.Millisecond)
		}
		if n == 1 {
			return "v1", nil
		}
		return "v2", nil
	}

	// Populate initial entry with ttl=20ms, swr=5s
	v, err := CachedSWR(context.Background(), cache, swrPool, "swr-k1", 20*time.Millisecond, 5*time.Second, fetch)
	if err != nil || v != "v1" {
		t.Fatalf("initial CachedSWR = (%q, %v)", v, err)
	}

	// Wait past ttl=20ms so entry is stale (within 5s swr)
	time.Sleep(35 * time.Millisecond)

	// Hammer concurrently with 10 callers: all should immediately get stale "v1", while fetch runs ONLY ONCE for v2!
	var wg sync.WaitGroup
	for range 10 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, gErr := CachedSWR(context.Background(), cache, swrPool, "swr-k1", 20*time.Millisecond, 5*time.Second, fetch)
			if gErr != nil || (got != "v1" && got != "v2") {
				t.Errorf("concurrent stale CachedSWR = (%q, %v)", got, gErr)
			}
		}()
	}
	wg.Wait()

	// Drain swrPool so background refresh completes
	if err := swrPool.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected exactly 2 calls (initial + 1 singleflight SWR refresh), got %d", calls.Load())
	}

	// Next read gets refreshed "v2"
	v3, err := CachedSWR(context.Background(), cache, nil, "swr-k1", 20*time.Millisecond, 5*time.Second, fetch)
	if err != nil || v3 != "v2" {
		t.Fatalf("refreshed CachedSWR = (%q, %v), want v2", v3, err)
	}
	_ = errors.New
}

package welsiprt

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

type v110FastDTO struct {
	ID   string
	Name string
	Hits int
}

func (d v110FastDTO) AppendJSON(dst []byte) []byte {
	dst = append(dst, `{"id":`...)
	dst = AppendJSONString(dst, d.ID)
	dst = append(dst, `,"name":`...)
	dst = AppendJSONString(dst, d.Name)
	dst = append(dst, `,"hits":`...)
	dst = append(dst, byte('0'+d.Hits%10))
	dst = append(dst, '}')
	return dst
}

func (d *v110FastDTO) UnmarshalJSONBytes(data []byte) error {
	sc := JSONScanner{Data: data}
	isNull, err := sc.BeginObject()
	if err != nil || isNull {
		return err
	}
	first := true
	for {
		key, more, err := sc.NextKey(&first)
		if err != nil {
			return err
		}
		if !more {
			return sc.Finish()
		}
		switch string(key) {
		case "id":
			if d.ID, err = sc.ReadString(); err != nil {
				return err
			}
		case "name":
			if d.Name, err = sc.ReadString(); err != nil {
				return err
			}
		case "hits":
			n, rErr := sc.ReadInt64()
			if rErr != nil {
				return rErr
			}
			d.Hits = int(n)
		default:
			if err = sc.SkipValue(); err != nil {
				return err
			}
		}
	}
}

func TestMemoCacheSingletonAndKeyed(t *testing.T) {
	ctx := context.Background()

	// Static unkeyed singleton slot (atomic.Pointer)
	staticMemo := NewMemoCache[int](0, 0, true, nil)
	var loads atomic.Int64
	loadFn := func(_ context.Context) (int, error) {
		return int(loads.Add(1)), nil
	}
	v1, err := staticMemo.GetOrLoad(ctx, "", loadFn)
	if err != nil || v1 != 1 {
		t.Fatalf("static load 1 = (%d, %v), want (1, nil)", v1, err)
	}
	v2, err := staticMemo.GetOrLoad(ctx, "", loadFn)
	if err != nil || v2 != 1 || loads.Load() != 1 {
		t.Fatalf("static hit = (%d, %v, loads=%d), want (1, nil, 1)", v2, err, loads.Load())
	}
	staticMemo.Invalidate("")
	v3, err := staticMemo.GetOrLoad(ctx, "", loadFn)
	if err != nil || v3 != 2 || loads.Load() != 2 {
		t.Fatalf("after invalidate = (%d, %v, loads=%d), want (2, nil, 2)", v3, err, loads.Load())
	}

	// Keyed TTL shards + Sweep + InvalidateAll
	keyed := NewMemoCache[string](40*time.Millisecond, 0, false, nil)
	var keyedLoads atomic.Int64
	kLoad := func(k string) func(context.Context) (string, error) {
		return func(_ context.Context) (string, error) {
			keyedLoads.Add(1)
			return "val:" + k, nil
		}
	}
	s1, _ := keyed.GetOrLoad(ctx, "a", kLoad("a"))
	s2, _ := keyed.GetOrLoad(ctx, "a", kLoad("a"))
	s3, _ := keyed.GetOrLoad(ctx, "b", kLoad("b"))
	if s1 != "val:a" || s2 != "val:a" || s3 != "val:b" || keyedLoads.Load() != 2 {
		t.Fatalf("keyed got (%q, %q, %q, loads=%d)", s1, s2, s3, keyedLoads.Load())
	}
	keyed.Invalidate("a")
	_, _ = keyed.GetOrLoad(ctx, "a", kLoad("a"))
	if keyedLoads.Load() != 3 {
		t.Fatalf("expected keyed reload after Invalidate, loads=%d", keyedLoads.Load())
	}
	time.Sleep(55 * time.Millisecond)
	if swept := keyed.Sweep(); swept < 2 {
		t.Fatalf("Sweep removed %d entries, want >= 2", swept)
	}
	keyed.InvalidateAll()
}

func TestMemoCacheSWR(t *testing.T) {
	ctx := context.Background()
	pool := NewBackgroundPool(BackgroundPoolConfig{Workers: 2, QueueSize: 16})
	defer func() { _ = pool.Shutdown(context.Background()) }()

	memo := NewMemoCache[int](25*time.Millisecond, 2*time.Second, false, pool)
	var gen atomic.Int64
	fn := func(_ context.Context) (int, error) {
		return int(gen.Add(1)), nil
	}

	v1, err := memo.GetOrLoad(ctx, "item:1", fn)
	if err != nil || v1 != 1 {
		t.Fatalf("initial = (%d, %v)", v1, err)
	}
	time.Sleep(35 * time.Millisecond)

	// Should return stale 1 immediately while triggering background refresh to 2
	vStale, err := memo.GetOrLoad(ctx, "item:1", fn)
	if err != nil || vStale != 1 {
		t.Fatalf("stale = (%d, %v), want 1", vStale, err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if val, hit, stale := memo.Lookup("item:1"); hit && !stale && val >= 2 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("expected SWR background refresh to update value to 2, gen=%d", gen.Load())
}

func TestRouteResponseCacheAndETag304(t *testing.T) {
	pool := NewBackgroundPool(BackgroundPoolConfig{Workers: 2, QueueSize: 16})
	defer func() { _ = pool.Shutdown(context.Background()) }()

	rc := NewRouteResponseCache(30*time.Millisecond, time.Second, false, pool)
	if snap, st := rc.Lookup(""); snap != nil || st != "" {
		t.Fatalf("expected initial miss, got (%v, %q)", snap, st)
	}

	body, err := EncodeResponseBytes(v110FastDTO{ID: "1", Name: "ok", Hits: 3})
	if err != nil {
		t.Fatal(err)
	}
	snap := rc.Store("", http.StatusOK, "application/json; charset=utf-8", body)
	if snap.ETag == "" {
		t.Fatal("expected non-empty ETag")
	}

	// HIT returns full body + ETag + X-Welsip-Cache
	got, st := rc.Lookup("")
	if got == nil || st != "HIT" {
		t.Fatalf("Lookup = (%v, %q), want HIT", got, st)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/test", nil)
	WriteCachedHTTP(rec, req, got, st)
	if rec.Code != http.StatusOK || rec.Header().Get("X-Welsip-Cache") != "HIT" || rec.Header().Get("ETag") != snap.ETag {
		t.Fatalf("unexpected HIT response: code=%d headers=%v", rec.Code, rec.Header())
	}
	if rec.Body.String() != string(body) {
		t.Fatalf("body = %q, want %q", rec.Body.String(), string(body))
	}

	// Conditional GET with matching If-None-Match -> 304 Not Modified
	rec304 := httptest.NewRecorder()
	req304 := httptest.NewRequest(http.MethodGet, "/test", nil)
	req304.Header.Set("If-None-Match", snap.ETag)
	WriteCachedHTTP(rec304, req304, got, st)
	if rec304.Code != http.StatusNotModified || rec304.Body.Len() != 0 {
		t.Fatalf("304 response: code=%d bodyLen=%d", rec304.Code, rec304.Body.Len())
	}

	// Wait past TTL -> STALE + TriggerSWR
	time.Sleep(40 * time.Millisecond)
	staleSnap, staleState := rc.Lookup("")
	if staleSnap == nil || staleState != "STALE" {
		t.Fatalf("expected STALE, got (%v, %q)", staleSnap, staleState)
	}
	rc.TriggerSWR(context.Background(), "", staleSnap, func(_ context.Context) (int, string, []byte, error) {
		next, e := EncodeResponseBytes(v110FastDTO{ID: "1", Name: "fresh", Hits: 4})
		return http.StatusOK, "application/json; charset=utf-8", next, e
	})
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if cur, st := rc.Lookup(""); cur != nil && st == "HIT" && string(cur.Body) != string(body) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	cur, st := rc.Lookup("")
	if cur == nil || st != "HIT" {
		t.Fatalf("expected refreshed HIT, got (%v, %q)", cur, st)
	}

	rc.InvalidateAll()
	if cur, st := rc.Lookup(""); cur != nil || st != "" {
		t.Fatalf("expected miss after InvalidateAll, got (%v, %q)", cur, st)
	}
}

func TestCachedZeroReflectAndBinarySWR(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryCache()

	var loads atomic.Int64
	got, err := Cached(ctx, store, "dto:1", time.Minute, func(_ context.Context) (v110FastDTO, error) {
		loads.Add(1)
		return v110FastDTO{ID: "1", Name: "alpha", Hits: 7}, nil
	})
	if err != nil || got.Name != "alpha" || got.Hits != 7 {
		t.Fatalf("Cached load = (%+v, %v)", got, err)
	}
	got2, err := Cached(ctx, store, "dto:1", time.Minute, func(_ context.Context) (v110FastDTO, error) {
		loads.Add(1)
		return v110FastDTO{}, nil
	})
	if err != nil || got2 != got || loads.Load() != 1 {
		t.Fatalf("Cached hit = (%+v, %v, loads=%d)", got2, err, loads.Load())
	}

	// Binary SWR header [0x01][8B big-endian FreshUntil][payload]
	pool := NewBackgroundPool(BackgroundPoolConfig{Workers: 1, QueueSize: 8})
	defer func() { _ = pool.Shutdown(context.Background()) }()

	swrGot, err := CachedSWR(ctx, store, pool, "dto:swr", time.Minute, time.Minute, func(_ context.Context) (v110FastDTO, error) {
		return v110FastDTO{ID: "2", Name: "binary", Hits: 5}, nil
	})
	if err != nil || swrGot.Name != "binary" {
		t.Fatalf("CachedSWR = (%+v, %v)", swrGot, err)
	}
	raw, hit, _ := store.Get(ctx, "dto:swr")
	if !hit || len(raw) < 9 || raw[0] != swrBinaryVersion {
		t.Fatalf("expected 9-byte binary SWR prefix 0x01, got len=%d first=%v", len(raw), raw)
	}
	swrHit, err := CachedSWR(ctx, store, pool, "dto:swr", time.Minute, time.Minute, func(_ context.Context) (v110FastDTO, error) {
		t.Fatal("should not recompute on fresh binary SWR hit")
		return v110FastDTO{}, nil
	})
	if err != nil || swrHit != swrGot {
		t.Fatalf("CachedSWR hit = (%+v, %v)", swrHit, err)
	}

	// Legacy JSON envelope fallback
	legacyPayload, _ := json.Marshal(swrEnvelope{
		Data:       json.RawMessage(`{"id":"3","name":"legacy","hits":9}`),
		FreshUntil: time.Now().Add(time.Minute).UnixNano(),
	})
	_ = store.Set(ctx, "dto:legacy", legacyPayload, time.Minute)
	legacyGot, err := CachedSWR(ctx, store, pool, "dto:legacy", time.Minute, time.Minute, func(_ context.Context) (v110FastDTO, error) {
		t.Fatal("should decode legacy JSON envelope")
		return v110FastDTO{}, nil
	})
	if err != nil || legacyGot.Name != "legacy" || legacyGot.Hits != 9 {
		t.Fatalf("legacy SWR = (%+v, %v)", legacyGot, err)
	}

	// Empty legacy JSON envelope `{}` must fail decode and recompute via fn
	_ = store.Set(ctx, "dto:empty_env", []byte(`{}`), time.Minute)
	var recomputed atomic.Bool
	recompGot, err := CachedSWR(ctx, store, pool, "dto:empty_env", time.Minute, time.Minute, func(_ context.Context) (v110FastDTO, error) {
		recomputed.Store(true)
		return v110FastDTO{ID: "4", Name: "recomputed", Hits: 1}, nil
	})
	if err != nil || !recomputed.Load() || recompGot.Name != "recomputed" {
		t.Fatalf("empty swr envelope fallback = (%+v, %v, recomputed=%v)", recompGot, err, recomputed.Load())
	}
}

func BenchmarkCache_MemoHitSingleton(b *testing.B) {
	memo := NewMemoCache[v110FastDTO](0, 0, true, nil)
	ctx := context.Background()
	_, _ = memo.GetOrLoad(ctx, "", func(_ context.Context) (v110FastDTO, error) {
		return v110FastDTO{ID: "1", Name: "singleton", Hits: 1}, nil
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v, hit, _ := memo.Lookup("")
		if !hit || v.ID == "" {
			b.Fatal("unexpected miss")
		}
	}
}

func BenchmarkCache_MemoHitKeyed(b *testing.B) {
	memo := NewMemoCache[v110FastDTO](time.Minute, 0, false, nil)
	memo.Store("order:42", v110FastDTO{ID: "42", Name: "keyed", Hits: 1})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v, hit, _ := memo.Lookup("order:42")
		if !hit || v.ID == "" {
			b.Fatal("unexpected miss")
		}
	}
}

func BenchmarkCache_RouteWriteHTTP(b *testing.B) {
	rc := NewRouteResponseCache(0, 0, true, nil)
	body, _ := EncodeResponseBytes(v110FastDTO{ID: "1", Name: "edge", Hits: 5})
	rc.Store("", http.StatusOK, "application/json; charset=utf-8", body)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/catalog", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		snap, st := rc.Lookup("")
		rec := httptest.NewRecorder()
		WriteCachedHTTP(rec, req, snap, st)
	}
}

func BenchmarkCache_CachedZeroReflectHit(b *testing.B) {
	ctx := context.Background()
	store := NewMemoryCache()
	_, _ = Cached(ctx, store, "k1", time.Minute, func(_ context.Context) (v110FastDTO, error) {
		return v110FastDTO{ID: "1", Name: "fast", Hits: 3}, nil
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v, err := Cached(ctx, store, "k1", time.Minute, func(_ context.Context) (v110FastDTO, error) {
			return v110FastDTO{}, nil
		})
		if err != nil || v.ID == "" {
			b.Fatal(err)
		}
	}
}

func BenchmarkCache_CachedSWRBinaryHit(b *testing.B) {
	ctx := context.Background()
	store := NewMemoryCache()
	pool := NewBackgroundPool(BackgroundPoolConfig{Workers: 1, QueueSize: 8})
	defer func() { _ = pool.Shutdown(context.Background()) }()
	_, _ = CachedSWR(ctx, store, pool, "k2", time.Minute, time.Minute, func(_ context.Context) (v110FastDTO, error) {
		return v110FastDTO{ID: "2", Name: "swr", Hits: 3}, nil
	})
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		v, err := CachedSWR(ctx, store, pool, "k2", time.Minute, time.Minute, func(_ context.Context) (v110FastDTO, error) {
			return v110FastDTO{}, nil
		})
		if err != nil || v.ID == "" {
			b.Fatal(err)
		}
	}
}

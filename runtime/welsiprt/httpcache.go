package welsiprt

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// CachedHTTPResponse is an immutable snapshot of a compiled HTTP response ready for zero-serde writing.
type CachedHTTPResponse struct {
	Status      int
	ContentType string
	Body        []byte
	ETag        string
	FreshUntil  int64 // unix nano; 0 if static
	ExpiresAt   int64 // unix nano; 0 if static
	refreshing  atomic.Bool
}

type routeCacheShard struct {
	mu      sync.RWMutex
	entries map[string]*CachedHTTPResponse
	_       [64]byte
}

// RouteResponseCache stores pre-serialized HTTP responses per route.
// Unkeyed routes use an atomic.Pointer singleton slot; vary-keyed routes use 32 padded shards.
type RouteResponseCache struct {
	ttl       time.Duration
	swr       time.Duration
	static    bool
	pool      *BackgroundPool
	singleton atomic.Pointer[CachedHTTPResponse]
	shards    [shardCount]routeCacheShard
}

// NewRouteResponseCache creates a per-route HTTP response cache.
func NewRouteResponseCache(ttl, swr time.Duration, static bool, pool *BackgroundPool) *RouteResponseCache {
	c := &RouteResponseCache{
		ttl:    ttl,
		swr:    swr,
		static: static,
		pool:   pool,
	}
	for i := range c.shards {
		c.shards[i].entries = make(map[string]*CachedHTTPResponse)
	}
	return c
}

func (c *RouteResponseCache) bgPool() *BackgroundPool {
	if c.pool != nil {
		return c.pool
	}
	return DefaultBackgroundPool()
}

// ComputeWeakETag computes a weak ETag (`W/"<len>-<fnv64a>"`) from raw response bytes without heap allocations for intermediate formatting.
func ComputeWeakETag(body []byte) string {
	const (
		offset64 = 14695981039346656037
		prime64  = 1099511628211
	)
	var h uint64 = offset64
	for i := 0; i < len(body); i++ {
		h ^= uint64(body[i])
		h *= prime64
	}
	var buf [48]byte
	pos := 0
	buf[pos] = 'W'
	buf[pos+1] = '/'
	buf[pos+2] = '"'
	pos += 3
	pos += appendHexUint(buf[pos:], uint64(len(body)))
	buf[pos] = '-'
	pos++
	pos += appendHexUint(buf[pos:], h)
	buf[pos] = '"'
	pos++
	return string(buf[:pos])
}

func appendHexUint(dst []byte, v uint64) int {
	if v == 0 {
		dst[0] = '0'
		return 1
	}
	var tmp [16]byte
	i := len(tmp)
	for v > 0 {
		i--
		tmp[i] = hexDigits[v&0x0f]
		v >>= 4
	}
	return copy(dst, tmp[i:])
}

// EncodeResponseBytes encodes v using JSONAppender + jsonBufPool when available, falling back to encoding/json.
func EncodeResponseBytes(v any) ([]byte, error) {
	if app, ok := v.(JSONAppender); ok {
		bp := acquireJSONBuf()
		buf := app.AppendJSON((*bp)[:0])
		out := make([]byte, len(buf))
		copy(out, buf)
		releaseJSONBuf(bp)
		return out, nil
	}
	return json.Marshal(v)
}

func matchIfNoneMatch(header, etag string) bool {
	if header == "" || etag == "" {
		return false
	}
	if header == etag || header == "*" {
		return true
	}
	target := strings.TrimPrefix(etag, "W/")
	for header != "" {
		var token string
		if idx := strings.IndexByte(header, ','); idx >= 0 {
			token = header[:idx]
			header = header[idx+1:]
		} else {
			token = header
			header = ""
		}
		token = strings.TrimSpace(token)
		if token == "*" || token == etag || strings.TrimPrefix(token, "W/") == target {
			return true
		}
	}
	return false
}

// WriteCachedHTTP writes a cached HTTP snapshot or 304 Not Modified when If-None-Match matches.
func WriteCachedHTTP(w http.ResponseWriter, r *http.Request, snap *CachedHTTPResponse, cacheState string) {
	ct := snap.ContentType
	if ct == "" {
		ct = "application/json; charset=utf-8"
	}
	h := w.Header()
	h.Set("Content-Type", ct)
	if snap.ETag != "" {
		h.Set("ETag", snap.ETag)
	}
	if cacheState != "" {
		h.Set("X-Welsip-Cache", cacheState)
	}
	if r != nil && snap.ETag != "" && matchIfNoneMatch(r.Header.Get("If-None-Match"), snap.ETag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.WriteHeader(snap.Status)
	if r == nil || r.Method != http.MethodHead {
		_, _ = w.Write(snap.Body)
	}
}

// Lookup returns a cached snapshot and state ("HIT", "STALE", or "" on miss).
func (c *RouteResponseCache) Lookup(key string) (*CachedHTTPResponse, string) {
	if !c.static && c.ttl <= 0 {
		return nil, ""
	}
	var snap *CachedHTTPResponse
	if key == "" {
		snap = c.singleton.Load()
	} else {
		sh := &c.shards[fnv32a(key)&(shardCount-1)]
		sh.mu.RLock()
		snap = sh.entries[key]
		sh.mu.RUnlock()
	}
	if snap == nil {
		DefaultMetrics.IncCache(false)
		return nil, ""
	}
	if !c.static {
		now := time.Now().UnixNano()
		if snap.ExpiresAt > 0 && now > snap.ExpiresAt {
			DefaultMetrics.IncCache(false)
			return nil, ""
		}
		if c.swr > 0 && snap.FreshUntil > 0 && now > snap.FreshUntil {
			DefaultMetrics.IncCache(true)
			return snap, "STALE"
		}
	}
	DefaultMetrics.IncCache(true)
	return snap, "HIT"
}

// Store builds an immutable CachedHTTPResponse and stores it under key (or the singleton slot if key == "").
func (c *RouteResponseCache) Store(key string, status int, contentType string, body []byte) *CachedHTTPResponse {
	if contentType == "" {
		contentType = "application/json; charset=utf-8"
	}
	snap := &CachedHTTPResponse{
		Status:      status,
		ContentType: contentType,
		Body:        body,
		ETag:        ComputeWeakETag(body),
	}
	if !c.static {
		now := time.Now().UnixNano()
		snap.FreshUntil = now + c.ttl.Nanoseconds()
		snap.ExpiresAt = now + (c.ttl + c.swr).Nanoseconds()
	}
	if key == "" {
		c.singleton.Store(snap)
		return snap
	}
	sh := &c.shards[fnv32a(key)&(shardCount-1)]
	sh.mu.Lock()
	sh.entries[key] = snap
	sh.mu.Unlock()
	return snap
}

// TriggerSWR schedules at most one background refresh per stale snapshot via BackgroundPool.
func (c *RouteResponseCache) TriggerSWR(ctx context.Context, key string, snap *CachedHTTPResponse, refresh func(bgCtx context.Context) (int, string, []byte, error)) {
	if snap == nil || !snap.refreshing.CompareAndSwap(false, true) {
		return
	}
	taskName := "route-swr:singleton"
	if key != "" {
		taskName = "route-swr:" + key
	}
	accepted := c.bgPool().Submit(ctx, taskName, func(bgCtx context.Context) error {
		defer snap.refreshing.Store(false)
		status, ct, body, err := refresh(bgCtx)
		if err != nil {
			return err
		}
		c.Store(key, status, ct, body)
		return nil
	})
	if !accepted {
		snap.refreshing.Store(false)
	}
}

// Invalidate removes a single key from the cache, or clears the singleton slot if key == "".
func (c *RouteResponseCache) Invalidate(key string) {
	if key == "" {
		c.singleton.Store(nil)
		return
	}
	sh := &c.shards[fnv32a(key)&(shardCount-1)]
	sh.mu.Lock()
	delete(sh.entries, key)
	sh.mu.Unlock()
}

// InvalidateAll clears both the singleton slot and all sharded entries.
func (c *RouteResponseCache) InvalidateAll() {
	c.singleton.Store(nil)
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		clear(sh.entries)
		sh.mu.Unlock()
	}
}

// Sweep removes expired HTTP response snapshots.
func (c *RouteResponseCache) Sweep() int {
	if c.static {
		return 0
	}
	now := time.Now().UnixNano()
	removed := 0
	if snap := c.singleton.Load(); snap != nil && snap.ExpiresAt > 0 && now > snap.ExpiresAt {
		if c.singleton.CompareAndSwap(snap, nil) {
			removed++
		}
	}
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		for k, snap := range sh.entries {
			if snap.ExpiresAt > 0 && now > snap.ExpiresAt {
				delete(sh.entries, k)
				removed++
			}
		}
		sh.mu.Unlock()
	}
	return removed
}

package welsiprt

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"sync"
	"time"
)

// CacheStore is a byte-oriented TTL cache backend (in-memory by default, replaceable by Redis).
type CacheStore interface {
	Get(ctx context.Context, key string) ([]byte, bool, error)
	Set(ctx context.Context, key string, val []byte, ttl time.Duration) error
}

const shardCount = 32

func fnv32a(s string) uint32 {
	const (
		offset32 = 2166136261
		prime32  = 16777619
	)
	var h uint32 = offset32
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= prime32
	}
	return h
}

type cacheEntry struct {
	data      []byte
	expiresAt time.Time
}

type cacheShard struct {
	mu    sync.RWMutex
	items map[string]cacheEntry
	_     [64]byte // prevent false sharing across CPU cache lines
}

// MemoryCache is a 32-shard cache-line-padded in-memory TTL CacheStore.
type MemoryCache struct {
	shards [shardCount]cacheShard
}

// NewMemoryCache creates an empty sharded MemoryCache.
func NewMemoryCache() *MemoryCache {
	c := &MemoryCache{}
	for i := range c.shards {
		c.shards[i].items = make(map[string]cacheEntry)
	}
	return c
}

func (c *MemoryCache) shard(key string) *cacheShard {
	return &c.shards[fnv32a(key)&(shardCount-1)]
}

func (c *MemoryCache) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	sh := c.shard(key)
	sh.mu.RLock()
	entry, ok := sh.items[key]
	sh.mu.RUnlock()
	if !ok {
		return nil, false, nil
	}
	if !entry.expiresAt.IsZero() && time.Now().After(entry.expiresAt) {
		sh.mu.Lock()
		if cur, still := sh.items[key]; still && !cur.expiresAt.IsZero() && time.Now().After(cur.expiresAt) {
			delete(sh.items, key)
		}
		sh.mu.Unlock()
		return nil, false, nil
	}
	cp := make([]byte, len(entry.data))
	copy(cp, entry.data)
	return cp, true, nil
}

func (c *MemoryCache) Set(ctx context.Context, key string, val []byte, ttl time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	cp := make([]byte, len(val))
	copy(cp, val)
	var exp time.Time
	if ttl > 0 {
		exp = time.Now().Add(ttl)
	}
	sh := c.shard(key)
	sh.mu.Lock()
	sh.items[key] = cacheEntry{data: cp, expiresAt: exp}
	sh.mu.Unlock()
	return nil
}

// Sweep removes expired entries across all shards and returns the total removed.
func (c *MemoryCache) Sweep(now time.Time) int {
	removed := 0
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		for k, e := range sh.items {
			if !e.expiresAt.IsZero() && now.After(e.expiresAt) {
				delete(sh.items, k)
				removed++
			}
		}
		sh.mu.Unlock()
	}
	return removed
}

// StartCleanup launches a background goroutine that periodically sweeps expired entries until ctx is canceled.
func (c *MemoryCache) StartCleanup(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				c.Sweep(now)
			}
		}
	}()
}

const swrBinaryVersion byte = 0x01

func encodeCachedValue[T any](val T) ([]byte, error) {
	if app, ok := any(val).(JSONAppender); ok {
		bp := acquireJSONBuf()
		buf := app.AppendJSON((*bp)[:0])
		out := make([]byte, len(buf))
		copy(out, buf)
		releaseJSONBuf(bp)
		return out, nil
	}
	return json.Marshal(val)
}

func decodeCachedValue[T any](raw []byte) (T, error) {
	var val T
	if u, ok := any(&val).(JSONBytesUnmarshaler); ok {
		if err := u.UnmarshalJSONBytes(raw); err != nil {
			return val, err
		}
		return val, nil
	}
	if err := json.Unmarshal(raw, &val); err != nil {
		return val, err
	}
	return val, nil
}

func encodeSWREnvelope[T any](val T, freshUntil int64) ([]byte, error) {
	if app, ok := any(val).(JSONAppender); ok {
		bp := acquireJSONBuf()
		buf := (*bp)[:0]
		var hdr [9]byte
		hdr[0] = swrBinaryVersion
		binary.BigEndian.PutUint64(hdr[1:9], uint64(freshUntil))
		buf = append(buf, hdr[:]...)
		buf = app.AppendJSON(buf)
		out := make([]byte, len(buf))
		copy(out, buf)
		releaseJSONBuf(bp)
		return out, nil
	}
	payload, err := json.Marshal(val)
	if err != nil {
		return nil, err
	}
	out := make([]byte, 9+len(payload))
	out[0] = swrBinaryVersion
	binary.BigEndian.PutUint64(out[1:9], uint64(freshUntil))
	copy(out[9:], payload)
	return out, nil
}

// Cached performs a typed cache-aside lookup on store using zero-reflection JSON encoding when available.
func Cached[T any](ctx context.Context, store CacheStore, key string, ttl time.Duration, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	if store == nil {
		return fn(ctx)
	}
	if raw, hit, err := store.Get(ctx, key); err == nil && hit {
		if val, uErr := decodeCachedValue[T](raw); uErr == nil {
			DefaultMetrics.IncCache(true)
			return val, nil
		}
	}
	DefaultMetrics.IncCache(false)
	val, err := fn(ctx)
	if err != nil {
		return zero, err
	}
	if raw, mErr := encodeCachedValue(val); mErr == nil {
		_ = store.Set(ctx, key, raw, ttl)
	}
	return val, nil
}

type swrEnvelope struct {
	Data       json.RawMessage `json:"data"`
	FreshUntil int64           `json:"fresh_until"`
}

var swrInflight sync.Map // string -> struct{}

func decodeSWREnvelope[T any](raw []byte) (T, int64, error) {
	var zero T
	if len(raw) >= 9 && raw[0] == swrBinaryVersion {
		freshUntil := int64(binary.BigEndian.Uint64(raw[1:9]))
		val, err := decodeCachedValue[T](raw[9:])
		return val, freshUntil, err
	}
	// Legacy JSON envelope fallback for existing external cache entries.
	var env swrEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return zero, 0, err
	}
	if len(env.Data) == 0 {
		return zero, 0, errors.New("empty swr envelope")
	}
	val, err := decodeCachedValue[T](env.Data)
	return val, env.FreshUntil, err
}

// CachedSWR performs a stale-while-revalidate lookup:
//   - within ttl: serves fresh cached value
//   - between ttl and ttl+swr: serves stale value immediately and deduplicates background refresh via BackgroundPool
//   - expired/missing: computes synchronously via fn and caches for ttl+swr
func CachedSWR[T any](ctx context.Context, store CacheStore, pool *BackgroundPool, key string, ttl, swr time.Duration, fn func(context.Context) (T, error)) (T, error) {
	if swr <= 0 || store == nil {
		return Cached[T](ctx, store, key, ttl, fn)
	}
	var zero T
	totalTTL := ttl + swr
	now := time.Now().UnixNano()

	if raw, hit, err := store.Get(ctx, key); err == nil && hit {
		if val, freshUntil, dErr := decodeSWREnvelope[T](raw); dErr == nil {
			DefaultMetrics.IncCache(true)
			if now > freshUntil {
				if _, loaded := swrInflight.LoadOrStore(key, struct{}{}); !loaded {
					p := pool
					if p == nil {
						p = DefaultBackgroundPool()
					}
					accepted := p.Submit(ctx, "swr:"+key, func(bgCtx context.Context) error {
						defer swrInflight.Delete(key)
						freshVal, fErr := fn(bgCtx)
						if fErr != nil {
							return fErr
						}
						if rawEnv, eErr := encodeSWREnvelope(freshVal, time.Now().Add(ttl).UnixNano()); eErr == nil {
							return store.Set(bgCtx, key, rawEnv, totalTTL)
						}
						return nil
					})
					if !accepted {
						swrInflight.Delete(key)
					}
				}
			}
			return val, nil
		}
	}

	DefaultMetrics.IncCache(false)
	val, err := fn(ctx)
	if err != nil {
		return zero, err
	}
	if rawEnv, eErr := encodeSWREnvelope(val, time.Now().Add(ttl).UnixNano()); eErr == nil {
		_ = store.Set(ctx, key, rawEnv, totalTTL)
	}
	return val, nil
}

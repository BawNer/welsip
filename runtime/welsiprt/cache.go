package welsiprt

import (
	"context"
	"encoding/json"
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

// Cached performs a typed cache-aside lookup on store using JSON encoding.
func Cached[T any](ctx context.Context, store CacheStore, key string, ttl time.Duration, fn func(context.Context) (T, error)) (T, error) {
	var zero T
	if store == nil {
		return fn(ctx)
	}
	if raw, hit, err := store.Get(ctx, key); err == nil && hit {
		var val T
		if uErr := json.Unmarshal(raw, &val); uErr == nil {
			DefaultMetrics.IncCache(true)
			return val, nil
		}
	}
	DefaultMetrics.IncCache(false)
	val, err := fn(ctx)
	if err != nil {
		return zero, err
	}
	if raw, mErr := json.Marshal(val); mErr == nil {
		_ = store.Set(ctx, key, raw, ttl)
	}
	return val, nil
}

type swrEnvelope struct {
	Data       json.RawMessage `json:"data"`
	FreshUntil int64           `json:"fresh_until"`
}

var swrInflight sync.Map // string -> struct{}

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
		var env swrEnvelope
		if uErr := json.Unmarshal(raw, &env); uErr == nil && len(env.Data) > 0 {
			var val T
			if dErr := json.Unmarshal(env.Data, &val); dErr == nil {
				DefaultMetrics.IncCache(true)
				if now > env.FreshUntil {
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
							payload, mErr := json.Marshal(freshVal)
							if mErr != nil {
								return mErr
							}
							nextEnv := swrEnvelope{
								Data:       payload,
								FreshUntil: time.Now().Add(ttl).UnixNano(),
							}
							if rawEnv, eErr := json.Marshal(nextEnv); eErr == nil {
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
	}

	DefaultMetrics.IncCache(false)
	val, err := fn(ctx)
	if err != nil {
		return zero, err
	}
	if payload, mErr := json.Marshal(val); mErr == nil {
		env := swrEnvelope{
			Data:       payload,
			FreshUntil: time.Now().Add(ttl).UnixNano(),
		}
		if rawEnv, eErr := json.Marshal(env); eErr == nil {
			_ = store.Set(ctx, key, rawEnv, totalTTL)
		}
	}
	return val, nil
}

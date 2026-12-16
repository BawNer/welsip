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

type cacheEntry struct {
	data      []byte
	expiresAt time.Time
}

// MemoryCache is a thread-safe in-memory TTL CacheStore.
type MemoryCache struct {
	mu    sync.RWMutex
	items map[string]cacheEntry
}

// NewMemoryCache creates an empty MemoryCache.
func NewMemoryCache() *MemoryCache {
	return &MemoryCache{
		items: make(map[string]cacheEntry),
	}
}

func (c *MemoryCache) Get(ctx context.Context, key string) ([]byte, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	c.mu.RLock()
	entry, ok := c.items[key]
	c.mu.RUnlock()
	if !ok {
		return nil, false, nil
	}
	if !entry.expiresAt.IsZero() && time.Now().After(entry.expiresAt) {
		c.mu.Lock()
		delete(c.items, key)
		c.mu.Unlock()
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
	c.mu.Lock()
	c.items[key] = cacheEntry{data: cp, expiresAt: exp}
	c.mu.Unlock()
	return nil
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

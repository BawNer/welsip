package welsiprt

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

type memoEntry[T any] struct {
	val        T
	freshUntil int64 // unix nano; 0 means static
	expiresAt  int64 // unix nano; 0 means static
	refreshing atomic.Bool
}

type memoShard[T any] struct {
	mu      sync.RWMutex
	entries map[string]*memoEntry[T]
	_       [64]byte
}

// MemoCache is a zero-serde, typed in-process L1 cache.
// Unkeyed lookups (key == "") use a lock-free atomic.Pointer fast slot;
// keyed lookups use 32 cache-line-padded shards with FNV-1a routing.
type MemoCache[T any] struct {
	ttl       time.Duration
	swr       time.Duration
	static    bool
	pool      *BackgroundPool
	singleton atomic.Pointer[memoEntry[T]]
	shards    [shardCount]memoShard[T]
}

// NewMemoCache creates a MemoCache with optional TTL, SWR window, static infinite caching, and background pool.
func NewMemoCache[T any](ttl, swr time.Duration, static bool, pool *BackgroundPool) *MemoCache[T] {
	c := &MemoCache[T]{
		ttl:    ttl,
		swr:    swr,
		static: static,
		pool:   pool,
	}
	for i := range c.shards {
		c.shards[i].entries = make(map[string]*memoEntry[T])
	}
	return c
}

func (c *MemoCache[T]) newEntry(val T, now int64) *memoEntry[T] {
	e := &memoEntry[T]{val: val}
	if !c.static {
		e.freshUntil = now + c.ttl.Nanoseconds()
		e.expiresAt = now + (c.ttl + c.swr).Nanoseconds()
	}
	return e
}

func (c *MemoCache[T]) bgPool(ctx context.Context) *BackgroundPool {
	if c.pool != nil {
		return c.pool
	}
	return BackgroundPoolFromCtx(ctx)
}

// Lookup performs a zero-allocation cache check without constructing a loader closure on hit.
// Returns (val, hit, stale). On miss, returns (zero, false, false).
func (c *MemoCache[T]) Lookup(key string) (T, bool, bool) {
	var zero T
	if !c.static && c.ttl <= 0 {
		return zero, false, false
	}
	var e *memoEntry[T]
	if key == "" {
		e = c.singleton.Load()
	} else {
		sh := &c.shards[fnv32a(key)&(shardCount-1)]
		sh.mu.RLock()
		e = sh.entries[key]
		sh.mu.RUnlock()
	}
	if e == nil {
		DefaultMetrics.IncCache(false)
		return zero, false, false
	}
	if c.static || e.expiresAt == 0 {
		DefaultMetrics.IncCache(true)
		return e.val, true, false
	}
	now := time.Now().UnixNano()
	if now > e.expiresAt {
		DefaultMetrics.IncCache(false)
		return zero, false, false
	}
	DefaultMetrics.IncCache(true)
	stale := c.swr > 0 && e.freshUntil > 0 && now > e.freshUntil
	return e.val, true, stale
}

// Store inserts val under key (or the singleton slot if key is "").
func (c *MemoCache[T]) Store(key string, val T) {
	if !c.static && c.ttl <= 0 {
		return
	}
	var storeNow int64
	if !c.static {
		storeNow = time.Now().UnixNano()
	}
	e := c.newEntry(val, storeNow)
	if key == "" {
		c.singleton.Store(e)
		return
	}
	sh := &c.shards[fnv32a(key)&(shardCount-1)]
	sh.mu.Lock()
	sh.entries[key] = e
	sh.mu.Unlock()
}

// TriggerSWR triggers a deduplicated background refresh for key via BackgroundPool.
func (c *MemoCache[T]) TriggerSWR(ctx context.Context, key string, fn func(context.Context) (T, error)) {
	var e *memoEntry[T]
	if key == "" {
		e = c.singleton.Load()
	} else {
		sh := &c.shards[fnv32a(key)&(shardCount-1)]
		sh.mu.RLock()
		e = sh.entries[key]
		sh.mu.RUnlock()
	}
	if e == nil || !e.refreshing.CompareAndSwap(false, true) {
		return
	}
	taskName := "memo-swr:singleton"
	if key != "" {
		taskName = "memo-swr:" + key
	}
	accepted := c.bgPool(ctx).Submit(ctx, taskName, func(bgCtx context.Context) error {
		defer e.refreshing.Store(false)
		freshVal, err := fn(bgCtx)
		if err != nil {
			return err
		}
		c.Store(key, freshVal)
		return nil
	})
	if !accepted {
		e.refreshing.Store(false)
	}
}

// GetOrLoad returns a cached value or loads it via fn.
// Empty key uses the lock-free singleton atomic.Pointer slot; non-empty key routes to a shard.
func (c *MemoCache[T]) GetOrLoad(ctx context.Context, key string, fn func(context.Context) (T, error)) (T, error) {
	if !c.static && c.ttl <= 0 {
		return fn(ctx)
	}
	if val, hit, stale := c.Lookup(key); hit {
		if stale {
			c.TriggerSWR(ctx, key, fn)
		}
		return val, nil
	}
	val, err := fn(ctx)
	if err != nil {
		var zero T
		return zero, err
	}
	c.Store(key, val)
	return val, nil
}

// Invalidate removes a single key from the cache, or clears the singleton slot when key is "".
func (c *MemoCache[T]) Invalidate(key string) {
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
func (c *MemoCache[T]) InvalidateAll() {
	c.singleton.Store(nil)
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		clear(sh.entries)
		sh.mu.Unlock()
	}
}

// Sweep removes expired entries from singleton and sharded slots.
func (c *MemoCache[T]) Sweep() int {
	if c.static {
		return 0
	}
	now := time.Now().UnixNano()
	removed := 0
	if e := c.singleton.Load(); e != nil && e.expiresAt > 0 && now > e.expiresAt {
		if c.singleton.CompareAndSwap(e, nil) {
			removed++
		}
	}
	for i := range c.shards {
		sh := &c.shards[i]
		sh.mu.Lock()
		for k, e := range sh.entries {
			if e.expiresAt > 0 && now > e.expiresAt {
				delete(sh.entries, k)
				removed++
			}
		}
		sh.mu.Unlock()
	}
	return removed
}

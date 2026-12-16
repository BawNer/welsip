package welsiprt

import (
	"context"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrRateLimited indicates too many requests in the configured window (HTTP 429).
var ErrRateLimited = NewDomainError("RATE_LIMITED", "rate limit exceeded", http.StatusTooManyRequests)

// RateLimitStore is a pluggable backend for rate limiting (e.g. in-memory or Redis).
type RateLimitStore interface {
	Allow(ctx context.Context, key string, limit int, window time.Duration) (allowed bool, remaining int, resetAt time.Time, err error)
}

// RateLimitKeyFunc derives the rate-limit bucket key for an HTTP request.
type RateLimitKeyFunc func(r *http.Request) string

type rateBucket struct {
	count   int
	resetAt time.Time
}

type rateLimitShard struct {
	mu        sync.Mutex
	buckets   map[string]rateBucket
	lastSweep time.Time
	_         [64]byte // prevent false sharing across CPU cache lines
}

// MemoryRateLimitStore is a 32-shard fixed-window in-memory RateLimitStore with TTL eviction.
type MemoryRateLimitStore struct {
	shards [shardCount]rateLimitShard
}

// NewMemoryRateLimitStore constructs a sharded in-memory RateLimitStore.
func NewMemoryRateLimitStore() *MemoryRateLimitStore {
	s := &MemoryRateLimitStore{}
	now := time.Now()
	for i := range s.shards {
		s.shards[i].buckets = make(map[string]rateBucket)
		s.shards[i].lastSweep = now
	}
	return s
}

func (s *MemoryRateLimitStore) shard(key string) *rateLimitShard {
	return &s.shards[fnv32a(key)&(shardCount-1)]
}

// Allow checks and increments the fixed-window counter for key.
func (s *MemoryRateLimitStore) Allow(_ context.Context, key string, limit int, window time.Duration) (bool, int, time.Time, error) {
	if limit <= 0 {
		limit = 1
	}
	if window <= 0 {
		window = time.Minute
	}
	now := time.Now()
	sh := s.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()

	if len(sh.buckets) > 128 && now.Sub(sh.lastSweep) > time.Minute {
		sweepShardLocked(sh, now)
	}

	b, ok := sh.buckets[key]
	if !ok || !now.Before(b.resetAt) {
		resetAt := now.Add(window)
		sh.buckets[key] = rateBucket{count: 1, resetAt: resetAt}
		return true, max(limit-1, 0), resetAt, nil
	}
	if b.count >= limit {
		return false, 0, b.resetAt, nil
	}
	b.count++
	sh.buckets[key] = b
	return true, max(limit-b.count, 0), b.resetAt, nil
}

// Sweep removes expired rate-limit buckets across all shards and returns the total removed.
func (s *MemoryRateLimitStore) Sweep(now time.Time) int {
	removed := 0
	for i := range s.shards {
		sh := &s.shards[i]
		sh.mu.Lock()
		removed += sweepShardLocked(sh, now)
		sh.mu.Unlock()
	}
	return removed
}

func sweepShardLocked(sh *rateLimitShard, now time.Time) int {
	removed := 0
	for k, b := range sh.buckets {
		if !now.Before(b.resetAt) {
			delete(sh.buckets, k)
			removed++
		}
	}
	sh.lastSweep = now
	return removed
}

// StartCleanup launches a background goroutine that periodically sweeps expired buckets until ctx is canceled.
func (s *MemoryRateLimitStore) StartCleanup(ctx context.Context, interval time.Duration) {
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
				s.Sweep(now)
			}
		}
	}()
}

// RateLimiter is a thread-safe per-key fixed-window rate limiter.
type RateLimiter struct {
	mu        sync.Mutex
	limit     int
	window    time.Duration
	buckets   map[string]rateBucket
	lastSweep time.Time
}

// NewRateLimiter constructs a RateLimiter allowing limit requests per window.
func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	if limit <= 0 {
		limit = 1
	}
	if window <= 0 {
		window = time.Minute
	}
	return &RateLimiter{
		limit:     limit,
		window:    window,
		buckets:   make(map[string]rateBucket),
		lastSweep: time.Now(),
	}
}

// Allow reports whether key is permitted to proceed under the rate limit.
func (rl *RateLimiter) Allow(key string) bool {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if len(rl.buckets) > 1024 && now.Sub(rl.lastSweep) > time.Minute {
		for k, b := range rl.buckets {
			if !now.Before(b.resetAt) {
				delete(rl.buckets, k)
			}
		}
		rl.lastSweep = now
	}

	b, ok := rl.buckets[key]
	if !ok || now.After(b.resetAt) {
		rl.buckets[key] = rateBucket{count: 1, resetAt: now.Add(rl.window)}
		return true
	}
	if b.count >= rl.limit {
		return false
	}
	b.count++
	rl.buckets[key] = b
	return true
}

// ParseTrustedProxies parses CIDR blocks (e.g. "10.0.0.0/8") or single IP addresses (e.g. "127.0.0.1")
// into []netip.Prefix for ClientIPWithTrustedProxies.
func ParseTrustedProxies(specs []string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, raw := range specs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			pfx, err := netip.ParsePrefix(s)
			if err != nil {
				return nil, fmt.Errorf("invalid trusted proxy CIDR %q: %w", raw, err)
			}
			out = append(out, pfx)
			continue
		}
		addr, err := netip.ParseAddr(s)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy IP %q: %w", raw, err)
		}
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return out, nil
}

func remoteHostIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(remoteAddr)
}

func isTrustedAddr(ipStr string, trusted []netip.Prefix) bool {
	addr, err := netip.ParseAddr(strings.TrimSpace(ipStr))
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, pfx := range trusted {
		if pfx.Contains(addr) {
			return true
		}
	}
	return false
}

// ClientIPWithTrustedProxies extracts the client IP from r.RemoteAddr, trusting X-Forwarded-For / X-Real-IP
// only when r.RemoteAddr belongs to one of the configured trusted proxies.
func ClientIPWithTrustedProxies(r *http.Request, trusted []netip.Prefix) string {
	remote := remoteHostIP(r.RemoteAddr)
	if len(trusted) == 0 || !isTrustedAddr(remote, trusted) {
		return remote
	}
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		parts := strings.Split(xff, ",")
		// Walk right-to-left skipping trusted proxies to locate the originating client IP.
		for i := len(parts) - 1; i >= 0; i-- {
			cand := strings.TrimSpace(parts[i])
			if cand == "" {
				continue
			}
			if _, err := netip.ParseAddr(cand); err != nil {
				continue
			}
			if !isTrustedAddr(cand, trusted) {
				return cand
			}
		}
		if first := strings.TrimSpace(parts[0]); first != "" {
			return first
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		return xri
	}
	return remote
}

// ClientIP extracts the client IP from X-Forwarded-For or r.RemoteAddr.
func ClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx >= 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return xff
	}
	return remoteHostIP(r.RemoteAddr)
}

// RateLimitKeyByIP keys rate limits by client IP (respecting trusted proxies when provided).
func RateLimitKeyByIP(trusted []netip.Prefix) RateLimitKeyFunc {
	return func(r *http.Request) string {
		return "ip:" + ClientIPWithTrustedProxies(r, trusted)
	}
}

// RateLimitKeyByUser keys rate limits by authenticated subject (falling back to IP if unauthenticated).
func RateLimitKeyByUser(trusted []netip.Prefix) RateLimitKeyFunc {
	return RateLimitKeyByUserOrIP(trusted)
}

// RateLimitKeyByUserOrIP keys rate limits by authenticated user Subject when present in ctx, else client IP.
func RateLimitKeyByUserOrIP(trusted []netip.Prefix) RateLimitKeyFunc {
	return func(r *http.Request) string {
		if c, ok := ClaimsFromCtx(r.Context()); ok && c.Subject != "" {
			return "user:" + c.Subject
		}
		return "ip:" + ClientIPWithTrustedProxies(r, trusted)
	}
}

// CheckRateLimit evaluates store for the given route and writes standard X-RateLimit-* and Retry-After headers.
func CheckRateLimit(w http.ResponseWriter, r *http.Request, store RateLimitStore, routeKey string, limit int, window time.Duration, keyFn RateLimitKeyFunc) error {
	if store == nil {
		return nil
	}
	if keyFn == nil {
		keyFn = RateLimitKeyByIP(nil)
	}
	key := routeKey + ":" + keyFn(r)
	allowed, remaining, resetAt, err := store.Allow(r.Context(), key, limit, window)
	if err != nil {
		return err
	}
	w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
	w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(max(remaining, 0)))
	if !resetAt.IsZero() {
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(resetAt.Unix(), 10))
	}
	if !allowed {
		retryAfter := 1
		if !resetAt.IsZero() {
			if secs := int(math.Ceil(time.Until(resetAt).Seconds())); secs > 1 {
				retryAfter = secs
			}
		}
		w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
		return ErrRateLimited
	}
	return nil
}

// ParseRateLimit parses specs like "100/m", "10/s", or "1000/h".
func ParseRateLimit(spec string) (int, time.Duration, error) {
	parts := strings.Split(strings.TrimSpace(spec), "/")
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("invalid rateLimit %q (expected e.g. '100/m', '10/s', '1000/h')", spec)
	}
	n, err := strconv.Atoi(strings.TrimSpace(parts[0]))
	if err != nil || n <= 0 {
		return 0, 0, fmt.Errorf("invalid rateLimit count %q", parts[0])
	}
	switch strings.ToLower(strings.TrimSpace(parts[1])) {
	case "s", "sec":
		return n, time.Second, nil
	case "m", "min":
		return n, time.Minute, nil
	case "h", "hr":
		return n, time.Hour, nil
	default:
		return 0, 0, fmt.Errorf("invalid rateLimit unit %q (use s, m, or h)", parts[1])
	}
}

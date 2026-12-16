package gwanrt

import (
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrRateLimited indicates too many requests in the configured window (HTTP 429).
var ErrRateLimited = NewDomainError("RATE_LIMITED", "rate limit exceeded", http.StatusTooManyRequests)

type rateBucket struct {
	count   int
	resetAt time.Time
}

// RateLimiter is a thread-safe per-key fixed-window rate limiter.
type RateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	buckets map[string]rateBucket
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
		limit:   limit,
		window:  window,
		buckets: make(map[string]rateBucket),
	}
}

// Allow reports whether key is permitted to proceed under the rate limit.
func (rl *RateLimiter) Allow(key string) bool {
	now := time.Now()
	rl.mu.Lock()
	defer rl.mu.Unlock()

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

// ClientIP extracts the client IP from X-Forwarded-For or r.RemoteAddr.
func ClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if idx := strings.IndexByte(xff, ','); idx >= 0 {
			return strings.TrimSpace(xff[:idx])
		}
		return xff
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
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

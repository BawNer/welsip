package welsiprt

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"log/slog"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var (
	reqIDPrefix [8]byte
	reqIDSeq    atomic.Uint64
)

func init() {
	if _, err := rand.Read(reqIDPrefix[:]); err != nil {
		binary.BigEndian.PutUint64(reqIDPrefix[:], uint64(time.Now().UnixNano()))
	}
}

func nextRequestID() string {
	var raw [16]byte
	copy(raw[:8], reqIDPrefix[:])
	binary.BigEndian.PutUint64(raw[8:], reqIDSeq.Add(1))
	var out [32]byte
	for i, b := range raw {
		out[i*2] = hexDigits[b>>4]
		out[i*2+1] = hexDigits[b&0xF]
	}
	return string(out[:])
}

type requestIDCtxKey struct{}

// RequestIDFromCtx returns the request ID bound to ctx, or "".
func RequestIDFromCtx(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDCtxKey{}).(string); ok {
		return v
	}
	return ""
}

// RequestIDMiddleware preserves an incoming X-Request-ID header or generates a unique 32-char hex ID without syscalls.
func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if rid == "" {
			rid = nextRequestID()
		}
		w.Header().Set("X-Request-ID", rid)
		ctx := context.WithValue(r.Context(), requestIDCtxKey{}, rid)
		r2 := r.WithContext(ctx)
		next.ServeHTTP(w, r2)
		if r2.Pattern != "" {
			r.Pattern = r2.Pattern
		}
	})
}

// RecoveryMiddlewareWithErrorWriter catches panics in HTTP handlers, logs stack traces with request_id,
// and delegates error formatting to ew (or emits the default structured JSON 500 response when ew is nil).
func RecoveryMiddlewareWithErrorWriter(ew ErrorWriter) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					rid := RequestIDFromCtx(r.Context())
					slog.Error("http.panic",
						"err", rec,
						"request_id", rid,
						"method", r.Method,
						"path", r.URL.Path,
						"stack", string(debug.Stack()),
					)
					if ew != nil {
						ew(w, r, NewDomainError("INTERNAL_ERROR", "internal server error", http.StatusInternalServerError))
						return
					}
					WriteJSON(w, http.StatusInternalServerError, map[string]string{
						"error":      http.StatusText(http.StatusInternalServerError),
						"code":       "INTERNAL_ERROR",
						"request_id": rid,
						"message":    "internal server error",
					})
				}
			}()
			next.ServeHTTP(w, r)
		})
	}
}

// RecoveryMiddleware catches panics in HTTP handlers, logs stack traces with request_id,
// and returns a structured JSON 500 response.
func RecoveryMiddleware(next http.Handler) http.Handler {
	return RecoveryMiddlewareWithErrorWriter(nil)(next)
}

type accessLogRecorder struct {
	http.ResponseWriter
	status int
}

func (a *accessLogRecorder) WriteHeader(code int) {
	a.status = code
	a.ResponseWriter.WriteHeader(code)
}

func (a *accessLogRecorder) Unwrap() http.ResponseWriter {
	return a.ResponseWriter
}

var accessLogPool = sync.Pool{
	New: func() any {
		return &accessLogRecorder{}
	},
}

// AccessLogMiddleware logs completed HTTP requests with method, path, status, duration_ms, and request_id.
func AccessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := accessLogPool.Get().(*accessLogRecorder)
		rec.ResponseWriter = w
		rec.status = http.StatusOK
		defer func() {
			rec.ResponseWriter = nil
			accessLogPool.Put(rec)
		}()
		next.ServeHTTP(rec, r)
		slog.Info("http.access",
			"method", r.Method,
			"path", r.URL.Path,
			"pattern", r.Pattern,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", RequestIDFromCtx(r.Context()),
		)
	})
}

// StripPrefixPreservePattern behaves like http.StripPrefix while copying the matched r2.Pattern
// from the inner handler back onto r.Pattern so outer logging/metrics middlewares see the route pattern.
func StripPrefixPreservePattern(prefix string, h http.Handler) http.Handler {
	if prefix == "" {
		return h
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, prefix)
		rp := strings.TrimPrefix(r.URL.RawPath, prefix)
		if len(p) < len(r.URL.Path) && (r.URL.RawPath == "" || len(rp) < len(r.URL.RawPath)) {
			r2 := new(http.Request)
			*r2 = *r
			r2.URL = new(url.URL)
			*r2.URL = *r.URL
			r2.URL.Path = p
			r2.URL.RawPath = rp
			h.ServeHTTP(w, r2)
			if r2.Pattern != "" {
				r.Pattern = r2.Pattern
			}
			return
		}
		http.NotFound(w, r)
	})
}

// Chain wraps h with middlewares applied left-to-right (outermost first).
func Chain(h http.Handler, mws ...func(http.Handler) http.Handler) http.Handler {
	wrapped := h
	for i := len(mws) - 1; i >= 0; i-- {
		if mws[i] != nil {
			wrapped = mws[i](wrapped)
		}
	}
	return wrapped
}

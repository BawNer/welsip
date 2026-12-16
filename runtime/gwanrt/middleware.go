package gwanrt

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

type requestIDCtxKey struct{}

// RequestIDFromCtx returns the request ID bound to ctx, or "".
func RequestIDFromCtx(ctx context.Context) string {
	if v, ok := ctx.Value(requestIDCtxKey{}).(string); ok {
		return v
	}
	return ""
}

// RequestIDMiddleware preserves an incoming X-Request-ID header or generates a 16-byte random hex ID.
func RequestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rid := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if rid == "" {
			var b [16]byte
			_, _ = rand.Read(b[:])
			rid = hex.EncodeToString(b[:])
		}
		w.Header().Set("X-Request-ID", rid)
		ctx := context.WithValue(r.Context(), requestIDCtxKey{}, rid)
		next.ServeHTTP(w, r.WithContext(ctx))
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

// AccessLogMiddleware logs completed HTTP requests with method, path, status, duration_ms, and request_id.
func AccessLogMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &accessLogRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		slog.Info("http.access",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"request_id", RequestIDFromCtx(r.Context()),
		)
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

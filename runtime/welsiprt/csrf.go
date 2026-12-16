package welsiprt

import "net/http"

// ErrCSRF indicates a blocked cross-origin state-changing request (HTTP 403).
var ErrCSRF = NewDomainError("CSRF_FORBIDDEN", "cross-origin request rejected", http.StatusForbidden)

// CSRFConfig configures Fetch-Metadata / Origin CSRF protection for CSRFMiddleware.
type CSRFConfig struct {
	TrustedOrigins []string
	BypassPatterns []string
	ErrorWriter    ErrorWriter
}

// CSRFMiddleware returns a middleware that blocks unsafe cross-origin browser requests
// using Go 1.25+ http.CrossOriginProtection (or an equivalent stdlib implementation on Go 1.24).
func CSRFMiddleware(cfg CSRFConfig) func(http.Handler) http.Handler {
	return newCSRFMiddleware(cfg)
}

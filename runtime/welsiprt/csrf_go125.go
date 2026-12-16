//go:build go1.25

package welsiprt

import (
	"fmt"
	"net/http"
	"strings"
)

func newCSRFMiddleware(cfg CSRFConfig) func(http.Handler) http.Handler {
	cop := http.NewCrossOriginProtection()
	for _, orig := range cfg.TrustedOrigins {
		if err := cop.AddTrustedOrigin(orig); err != nil {
			panic(fmt.Sprintf("welsiprt.CSRFMiddleware: invalid trusted origin %q: %v", orig, err))
		}
	}
	for _, pat := range cfg.BypassPatterns {
		if strings.TrimSpace(pat) != "" {
			cop.AddInsecureBypassPattern(pat)
		}
	}
	ew := cfg.ErrorWriter
	if ew == nil {
		ew = DefaultErrorWriter
	}
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ew(w, r, ErrCSRF)
	}))
	return cop.Handler
}

//go:build !go1.25

package welsiprt

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

func newCSRFMiddleware(cfg CSRFConfig) func(http.Handler) http.Handler {
	trusted := make(map[string]struct{}, len(cfg.TrustedOrigins))
	for _, orig := range cfg.TrustedOrigins {
		norm, err := normalizeOrigin(orig)
		if err != nil {
			panic(fmt.Sprintf("welsiprt.CSRFMiddleware: %v", err))
		}
		trusted[norm] = struct{}{}
	}

	var bypassMux *http.ServeMux
	if len(cfg.BypassPatterns) > 0 {
		bypassMux = http.NewServeMux()
		okHandler := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})
		for _, pat := range cfg.BypassPatterns {
			if strings.TrimSpace(pat) != "" {
				bypassMux.Handle(pat, okHandler)
			}
		}
	}

	ew := cfg.ErrorWriter
	if ew == nil {
		ew = DefaultErrorWriter
	}

	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isSafeMethod(r.Method) {
				next.ServeHTTP(w, r)
				return
			}
			if bypassMux != nil {
				if _, pat := bypassMux.Handler(r); pat != "" {
					next.ServeHTTP(w, r)
					return
				}
			}

			origin := strings.TrimSpace(r.Header.Get("Origin"))
			if origin != "" {
				if norm, err := normalizeOrigin(origin); err == nil {
					if _, ok := trusted[norm]; ok {
						next.ServeHTTP(w, r)
						return
					}
				}
			}

			secFetchSite := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")))
			switch secFetchSite {
			case "same-origin", "none":
				next.ServeHTTP(w, r)
				return
			case "cross-site", "same-site":
				ew(w, r, ErrCSRF)
				return
			case "":
				// Fallback to Origin vs Host when Sec-Fetch-Site is absent (non-browser clients without Origin are allowed).
				if origin == "" {
					next.ServeHTTP(w, r)
					return
				}
				u, err := url.Parse(origin)
				if err == nil && strings.EqualFold(u.Host, r.Host) {
					next.ServeHTTP(w, r)
					return
				}
				ew(w, r, ErrCSRF)
				return
			default:
				ew(w, r, ErrCSRF)
				return
			}
		})
	}
}

func isSafeMethod(m string) bool {
	switch m {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}

func normalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid origin %q (expected scheme://host[:port])", raw)
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), nil
}

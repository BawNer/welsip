package welsiprt

import (
	"context"
	"net/http"
	"sync"
)

// ReadinessCheck validates a runtime dependency (DB, cache, etc.).
type ReadinessCheck func(ctx context.Context) error

// HealthRegistry manages liveness and readiness probes.
type HealthRegistry struct {
	mu     sync.RWMutex
	checks map[string]ReadinessCheck
}

// DefaultHealth is the process-wide health registry.
var DefaultHealth = NewHealthRegistry()

// NewHealthRegistry constructs an empty HealthRegistry.
func NewHealthRegistry() *HealthRegistry {
	return &HealthRegistry{
		checks: make(map[string]ReadinessCheck),
	}
}

// Register adds a named readiness check.
func (h *HealthRegistry) Register(name string, fn ReadinessCheck) {
	if h == nil || fn == nil || name == "" {
		return
	}
	h.mu.Lock()
	h.checks[name] = fn
	h.mu.Unlock()
}

// LiveHandler responds 200 OK as long as the process is running.
func (h *HealthRegistry) LiveHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		WriteJSON(w, http.StatusOK, map[string]string{"status": "live"})
	}
}

// ReadyHandler executes all registered ReadinessChecks and returns 200 or 503.
func (h *HealthRegistry) ReadyHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		h.mu.RLock()
		snapshot := make(map[string]ReadinessCheck, len(h.checks))
		for k, v := range h.checks {
			snapshot[k] = v
		}
		h.mu.RUnlock()

		results := make(map[string]string, len(snapshot))
		allOK := true
		for name, fn := range snapshot {
			if err := fn(r.Context()); err != nil {
				allOK = false
				results[name] = "error: " + err.Error()
			} else {
				results[name] = "ok"
			}
		}

		status := http.StatusOK
		overall := "ready"
		if !allOK {
			status = http.StatusServiceUnavailable
			overall = "not_ready"
		}
		WriteJSON(w, status, map[string]any{
			"status": overall,
			"checks": results,
		})
	}
}

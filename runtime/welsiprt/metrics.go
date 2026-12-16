package welsiprt

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type httpMetricKey struct {
	method string
	path   string
	status int
}

type httpMetricStat struct {
	count      uint64
	durationMs float64
}

// MetricsRegistry collects HTTP, cache, and cron metrics and exposes Prometheus text format.
type MetricsRegistry struct {
	mu          sync.RWMutex
	httpStats   map[httpMetricKey]*httpMetricStat
	cacheHits   atomic.Uint64
	cacheMisses atomic.Uint64
	cronMu      sync.Mutex
	cronRuns    map[string]*cronStat
}

type cronStat struct {
	runs   uint64
	errors uint64
}

// DefaultMetrics is the process-wide metrics registry used by welsip runtime and HTTP adapters.
var DefaultMetrics = NewMetricsRegistry()

// NewMetricsRegistry constructs an empty MetricsRegistry.
func NewMetricsRegistry() *MetricsRegistry {
	return &MetricsRegistry{
		httpStats: make(map[httpMetricKey]*httpMetricStat),
		cronRuns:  make(map[string]*cronStat),
	}
}

// ObserveHTTP records a completed HTTP request with method, route pattern, status, and duration.
func (m *MetricsRegistry) ObserveHTTP(method, path string, status int, dur time.Duration) {
	if m == nil {
		return
	}
	k := httpMetricKey{method: method, path: path, status: status}
	m.mu.Lock()
	st, ok := m.httpStats[k]
	if !ok {
		st = &httpMetricStat{}
		m.httpStats[k] = st
	}
	st.count++
	st.durationMs += float64(dur.Microseconds()) / 1000.0
	m.mu.Unlock()
}

// IncCache increments cache hit or miss counters.
func (m *MetricsRegistry) IncCache(hit bool) {
	if m == nil {
		return
	}
	if hit {
		m.cacheHits.Add(1)
	} else {
		m.cacheMisses.Add(1)
	}
}

// IncCron records a cron worker execution.
func (m *MetricsRegistry) IncCron(worker string, failed bool) {
	if m == nil {
		return
	}
	m.cronMu.Lock()
	st, ok := m.cronRuns[worker]
	if !ok {
		st = &cronStat{}
		m.cronRuns[worker] = st
	}
	st.runs++
	if failed {
		st.errors++
	}
	m.cronMu.Unlock()
}

// RenderPrometheus formats all metrics using Prometheus text exposition format 0.0.4.
func (m *MetricsRegistry) RenderPrometheus() string {
	var b strings.Builder

	m.mu.RLock()
	keys := make([]httpMetricKey, 0, len(m.httpStats))
	for k := range m.httpStats {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].path != keys[j].path {
			return keys[i].path < keys[j].path
		}
		if keys[i].method != keys[j].method {
			return keys[i].method < keys[j].method
		}
		return keys[i].status < keys[j].status
	})
	if len(keys) > 0 {
		b.WriteString("# HELP welsip_http_requests_total Total HTTP requests handled.\n")
		b.WriteString("# TYPE welsip_http_requests_total counter\n")
		for _, k := range keys {
			st := m.httpStats[k]
			b.WriteString(fmt.Sprintf("welsip_http_requests_total{method=%q,path=%q,status=\"%d\"} %d\n",
				k.method, k.path, k.status, st.count))
		}
		b.WriteString("# HELP welsip_http_request_duration_ms_sum Total HTTP request duration in milliseconds.\n")
		b.WriteString("# TYPE welsip_http_request_duration_ms_sum counter\n")
		for _, k := range keys {
			st := m.httpStats[k]
			b.WriteString(fmt.Sprintf("welsip_http_request_duration_ms_sum{method=%q,path=%q,status=\"%d\"} %.3f\n",
				k.method, k.path, k.status, st.durationMs))
		}
	}
	m.mu.RUnlock()

	b.WriteString("# HELP welsip_cache_requests_total Total cache lookups by result.\n")
	b.WriteString("# TYPE welsip_cache_requests_total counter\n")
	b.WriteString(fmt.Sprintf("welsip_cache_requests_total{result=\"hit\"} %d\n", m.cacheHits.Load()))
	b.WriteString(fmt.Sprintf("welsip_cache_requests_total{result=\"miss\"} %d\n", m.cacheMisses.Load()))

	m.cronMu.Lock()
	var workers []string
	for w := range m.cronRuns {
		workers = append(workers, w)
	}
	sort.Strings(workers)
	if len(workers) > 0 {
		b.WriteString("# HELP welsip_cron_runs_total Total cron executions by worker.\n")
		b.WriteString("# TYPE welsip_cron_runs_total counter\n")
		for _, w := range workers {
			st := m.cronRuns[w]
			b.WriteString(fmt.Sprintf("welsip_cron_runs_total{worker=%q,status=\"ok\"} %d\n", w, st.runs-st.errors))
			b.WriteString(fmt.Sprintf("welsip_cron_runs_total{worker=%q,status=\"error\"} %d\n", w, st.errors))
		}
	}
	m.cronMu.Unlock()

	return b.String()
}

// Handler returns an http.Handler serving Prometheus metrics.
func (m *MetricsRegistry) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(m.RenderPrometheus()))
	})
}

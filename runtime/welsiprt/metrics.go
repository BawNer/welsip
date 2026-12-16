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
	count      atomic.Uint64
	durationUs atomic.Uint64
}

// MetricsRegistry collects HTTP, cache, cron, and background task metrics with lock-free counters
// and exposes Prometheus text format.
type MetricsRegistry struct {
	httpStats   sync.Map // httpMetricKey -> *httpMetricStat
	cacheHits   atomic.Uint64
	cacheMisses atomic.Uint64
	cronRuns    sync.Map // string -> *cronStat
	bgEnqueued  atomic.Uint64
	bgCompleted atomic.Uint64
	bgErrors    atomic.Uint64
	bgDropped   atomic.Uint64
}

type cronStat struct {
	runs   atomic.Uint64
	errors atomic.Uint64
}

// DefaultMetrics is the process-wide metrics registry used by welsip runtime and HTTP adapters.
var DefaultMetrics = NewMetricsRegistry()

// NewMetricsRegistry constructs an empty MetricsRegistry.
func NewMetricsRegistry() *MetricsRegistry {
	return &MetricsRegistry{}
}

// ObserveHTTP records a completed HTTP request with method, route pattern, status, and duration without global locks.
func (m *MetricsRegistry) ObserveHTTP(method, path string, status int, dur time.Duration) {
	if m == nil {
		return
	}
	k := httpMetricKey{method: method, path: path, status: status}
	var st *httpMetricStat
	if raw, ok := m.httpStats.Load(k); ok {
		st = raw.(*httpMetricStat)
	} else {
		raw, _ = m.httpStats.LoadOrStore(k, &httpMetricStat{})
		st = raw.(*httpMetricStat)
	}
	st.count.Add(1)
	if us := dur.Microseconds(); us > 0 {
		st.durationUs.Add(uint64(us))
	}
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
	var st *cronStat
	if raw, ok := m.cronRuns.Load(worker); ok {
		st = raw.(*cronStat)
	} else {
		raw, _ = m.cronRuns.LoadOrStore(worker, &cronStat{})
		st = raw.(*cronStat)
	}
	st.runs.Add(1)
	if failed {
		st.errors.Add(1)
	}
}

// IncBackground records background pool activity (enqueued, completed/failed, dropped).
func (m *MetricsRegistry) IncBackground(enqueued, failed, dropped bool) {
	if m == nil {
		return
	}
	if enqueued {
		m.bgEnqueued.Add(1)
		return
	}
	if dropped {
		m.bgDropped.Add(1)
		return
	}
	if failed {
		m.bgErrors.Add(1)
		return
	}
	m.bgCompleted.Add(1)
}

// RenderPrometheus formats all metrics using Prometheus text exposition format 0.0.4.
func (m *MetricsRegistry) RenderPrometheus() string {
	var b strings.Builder

	type httpSnapshot struct {
		key   httpMetricKey
		count uint64
		durMs float64
	}
	var httpRows []httpSnapshot
	m.httpStats.Range(func(k, v any) bool {
		mk := k.(httpMetricKey)
		st := v.(*httpMetricStat)
		httpRows = append(httpRows, httpSnapshot{
			key:   mk,
			count: st.count.Load(),
			durMs: float64(st.durationUs.Load()) / 1000.0,
		})
		return true
	})
	sort.Slice(httpRows, func(i, j int) bool {
		if httpRows[i].key.path != httpRows[j].key.path {
			return httpRows[i].key.path < httpRows[j].key.path
		}
		if httpRows[i].key.method != httpRows[j].key.method {
			return httpRows[i].key.method < httpRows[j].key.method
		}
		return httpRows[i].key.status < httpRows[j].key.status
	})
	if len(httpRows) > 0 {
		b.WriteString("# HELP welsip_http_requests_total Total HTTP requests handled.\n")
		b.WriteString("# TYPE welsip_http_requests_total counter\n")
		for _, r := range httpRows {
			b.WriteString(fmt.Sprintf("welsip_http_requests_total{method=%q,path=%q,status=\"%d\"} %d\n",
				r.key.method, r.key.path, r.key.status, r.count))
		}
		b.WriteString("# HELP welsip_http_request_duration_ms_sum Total HTTP request duration in milliseconds.\n")
		b.WriteString("# TYPE welsip_http_request_duration_ms_sum counter\n")
		for _, r := range httpRows {
			b.WriteString(fmt.Sprintf("welsip_http_request_duration_ms_sum{method=%q,path=%q,status=\"%d\"} %.3f\n",
				r.key.method, r.key.path, r.key.status, r.durMs))
		}
	}

	b.WriteString("# HELP welsip_cache_requests_total Total cache lookups by result.\n")
	b.WriteString("# TYPE welsip_cache_requests_total counter\n")
	b.WriteString(fmt.Sprintf("welsip_cache_requests_total{result=\"hit\"} %d\n", m.cacheHits.Load()))
	b.WriteString(fmt.Sprintf("welsip_cache_requests_total{result=\"miss\"} %d\n", m.cacheMisses.Load()))

	type cronSnapshot struct {
		worker string
		runs   uint64
		errors uint64
	}
	var cronRows []cronSnapshot
	m.cronRuns.Range(func(k, v any) bool {
		st := v.(*cronStat)
		cronRows = append(cronRows, cronSnapshot{
			worker: k.(string),
			runs:   st.runs.Load(),
			errors: st.errors.Load(),
		})
		return true
	})
	sort.Slice(cronRows, func(i, j int) bool {
		return cronRows[i].worker < cronRows[j].worker
	})
	if len(cronRows) > 0 {
		b.WriteString("# HELP welsip_cron_runs_total Total cron executions by worker.\n")
		b.WriteString("# TYPE welsip_cron_runs_total counter\n")
		for _, c := range cronRows {
			b.WriteString(fmt.Sprintf("welsip_cron_runs_total{worker=%q,status=\"ok\"} %d\n", c.worker, c.runs-c.errors))
			b.WriteString(fmt.Sprintf("welsip_cron_runs_total{worker=%q,status=\"error\"} %d\n", c.worker, c.errors))
		}
	}

	if m.bgEnqueued.Load() > 0 || m.bgDropped.Load() > 0 {
		b.WriteString("# HELP welsip_background_tasks_total Total background pool tasks by outcome.\n")
		b.WriteString("# TYPE welsip_background_tasks_total counter\n")
		b.WriteString(fmt.Sprintf("welsip_background_tasks_total{status=\"enqueued\"} %d\n", m.bgEnqueued.Load()))
		b.WriteString(fmt.Sprintf("welsip_background_tasks_total{status=\"ok\"} %d\n", m.bgCompleted.Load()))
		b.WriteString(fmt.Sprintf("welsip_background_tasks_total{status=\"error\"} %d\n", m.bgErrors.Load()))
		b.WriteString(fmt.Sprintf("welsip_background_tasks_total{status=\"dropped\"} %d\n", m.bgDropped.Load()))
	}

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

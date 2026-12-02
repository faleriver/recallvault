// Package metrics provides a zero-dependency Prometheus text-format (0.0.4) observability
// registry for RecallVault's Go data plane without bloating the pure-Go static binary.
package metrics

import (
	"fmt"
	"io"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

// Histogram buckets in seconds tailored to interactive search/upload SLOs.
var latencyBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5, 5.0}

// LiveGauges carries point-in-time operational gauges sampled on /metrics scrape.
type LiveGauges struct {
	SSEActiveClients  int
	StreamRealtimeLen int64
	StreamBulkLen     int64
	StreamDLQLen      int64
	QueryCacheEntries int
}

type histogram struct {
	mu      sync.Mutex
	buckets []uint64
	count   uint64
	sumSec  float64
}

func newHistogram() *histogram {
	return &histogram{buckets: make([]uint64, len(latencyBuckets))}
}

func (h *histogram) observe(d time.Duration) {
	sec := d.Seconds()
	h.mu.Lock()
	for i, ub := range latencyBuckets {
		if sec <= ub {
			h.buckets[i]++
		}
	}
	h.count++
	h.sumSec += sec
	h.mu.Unlock()
}

func (h *histogram) snapshot() ([]uint64, uint64, float64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cp := make([]uint64, len(h.buckets))
	copy(cp, h.buckets)
	return cp, h.count, h.sumSec
}

// Registry aggregates bounded-cardinality RED/USE counters and latency histograms.
type Registry struct {
	mu sync.RWMutex

	httpReqs   map[string]*atomic.Uint64
	searchReqs map[string]*atomic.Uint64
	ingestReqs map[string]*atomic.Uint64
	authLogins map[string]*atomic.Uint64

	httpLatency   *histogram
	searchLatency *histogram
}

// Default is the process-wide metrics registry used by go-core components.
var Default = NewRegistry()

// NewRegistry creates an isolated Registry (useful for unit tests).
func NewRegistry() *Registry {
	return &Registry{
		httpReqs:      make(map[string]*atomic.Uint64),
		searchReqs:    make(map[string]*atomic.Uint64),
		ingestReqs:    make(map[string]*atomic.Uint64),
		authLogins:    make(map[string]*atomic.Uint64),
		httpLatency:   newHistogram(),
		searchLatency: newHistogram(),
	}
}

func (r *Registry) incMap(m map[string]*atomic.Uint64, key string) {
	r.mu.RLock()
	c, ok := m[key]
	r.mu.RUnlock()
	if ok {
		c.Add(1)
		return
	}
	r.mu.Lock()
	c, ok = m[key]
	if !ok {
		c = &atomic.Uint64{}
		m[key] = c
	}
	r.mu.Unlock()
	c.Add(1)
}

// ObserveHTTP records one bounded-cardinality HTTP request count and duration.
func (r *Registry) ObserveHTTP(route, method string, statusClass string, d time.Duration) {
	key := fmt.Sprintf(`route=%q,method=%q,status=%q`, route, method, statusClass)
	r.incMap(r.httpReqs, key)
	r.httpLatency.observe(d)
}

// ObserveSearch records a search execution mode ("hybrid" | "fts_degraded"), cache status, and latency.
func (r *Registry) ObserveSearch(mode string, cacheHit bool, d time.Duration) {
	cacheLabel := "miss"
	if cacheHit {
		cacheLabel = "hit"
	}
	key := fmt.Sprintf(`mode=%q,cache=%q`, mode, cacheLabel)
	r.incMap(r.searchReqs, key)
	r.searchLatency.observe(d)
}

// IncIngest records an ingested or deduplicated item by kind.
func (r *Registry) IncIngest(kind string, deduplicated bool) {
	dedupLabel := "false"
	if deduplicated {
		dedupLabel = "true"
	}
	key := fmt.Sprintf(`kind=%q,deduplicated=%q`, kind, dedupLabel)
	r.incMap(r.ingestReqs, key)
}

// IncAuthLogin records a login attempt outcome ("ok" | "invalid" | "rate_limited").
func (r *Registry) IncAuthLogin(outcome string) {
	key := fmt.Sprintf(`outcome=%q`, outcome)
	r.incMap(r.authLogins, key)
}

func (r *Registry) writeCounterMap(w io.Writer, name, help string, m map[string]*atomic.Uint64) {
	_, _ = fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s counter\n", name, help, name)
	r.mu.RLock()
	keys := make([]string, 0, len(m))
	vals := make(map[string]uint64, len(m))
	for k, c := range m {
		keys = append(keys, k)
		vals[k] = c.Load()
	}
	r.mu.RUnlock()
	sort.Strings(keys)
	for _, k := range keys {
		_, _ = fmt.Fprintf(w, "%s{%s} %d\n", name, k, vals[k])
	}
}

func writeHistogram(w io.Writer, name, help string, h *histogram) {
	_, _ = fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s histogram\n", name, help, name)
	buckets, count, sum := h.snapshot()
	for i, ub := range latencyBuckets {
		_, _ = fmt.Fprintf(w, "%s_bucket{le=\"%g\"} %d\n", name, ub, buckets[i])
	}
	_, _ = fmt.Fprintf(w, "%s_bucket{le=\"+Inf\"} %d\n", name, count)
	_, _ = fmt.Fprintf(w, "%s_sum %.6f\n", name, sum)
	_, _ = fmt.Fprintf(w, "%s_count %d\n", name, count)
}

// WritePrometheus serializes all counters, histograms, and live gauges in Prometheus 0.0.4 format.
func (r *Registry) WritePrometheus(w io.Writer, gauges LiveGauges) {
	r.writeCounterMap(
		w,
		"recallvault_http_requests_total",
		"Total HTTP requests served by go-core grouped by normalized route, method, and status class.",
		r.httpReqs,
	)
	writeHistogram(
		w,
		"recallvault_http_request_duration_seconds",
		"HTTP request duration distribution in seconds.",
		r.httpLatency,
	)
	r.writeCounterMap(
		w,
		"recallvault_search_requests_total",
		"Total Cmd+K search executions grouped by mode (hybrid/fts_degraded) and embedding cache status.",
		r.searchReqs,
	)
	writeHistogram(
		w,
		"recallvault_search_duration_seconds",
		"Hybrid search execution latency distribution in seconds.",
		r.searchLatency,
	)
	r.writeCounterMap(
		w,
		"recallvault_ingest_items_total",
		"Total items ingested or deduplicated grouped by item kind.",
		r.ingestReqs,
	)
	r.writeCounterMap(
		w,
		"recallvault_auth_login_attempts_total",
		"Total login attempts grouped by outcome (ok, invalid, rate_limited).",
		r.authLogins,
	)

	_, _ = fmt.Fprintf(w, "# HELP recallvault_sse_active_clients Active SSE client connections.\n# TYPE recallvault_sse_active_clients gauge\nrecallvault_sse_active_clients %d\n", gauges.SSEActiveClients)
	_, _ = fmt.Fprintf(w, "# HELP recallvault_query_cache_entries Cached query embedding entries.\n# TYPE recallvault_query_cache_entries gauge\nrecallvault_query_cache_entries %d\n", gauges.QueryCacheEntries)
	_, _ = fmt.Fprintf(w, "# HELP recallvault_queue_stream_length Current Valkey Stream message depth.\n# TYPE recallvault_queue_stream_length gauge\n")
	_, _ = fmt.Fprintf(w, "recallvault_queue_stream_length{stream=\"realtime\"} %d\n", gauges.StreamRealtimeLen)
	_, _ = fmt.Fprintf(w, "recallvault_queue_stream_length{stream=\"bulk\"} %d\n", gauges.StreamBulkLen)
	_, _ = fmt.Fprintf(w, "recallvault_queue_stream_length{stream=\"dlq\"} %d\n", gauges.StreamDLQLen)
}

package gateway

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"
)

// MetricsConfig enables the optional monitoring handler. ExportBacklog reads the
// number of events awaiting delivery from the exporter's durable checkpoint.
// It must honor context cancellation and return an error when delivery state is unavailable.
type MetricsConfig struct {
	ExportBacklog func(context.Context) (int64, error)
}

type transactionMetrics struct {
	taskIssued, taskExpired         uint64
	resourceIssued, resourceExpired uint64
}

type gatewayMetrics struct {
	mu            sync.Mutex
	routes        map[string]*routeMetrics
	leases        transactionMetrics
	lockLatency   latencyDistribution
	lockErrors    uint64
	exportBacklog func(context.Context) (int64, error)
}

type routeMetrics struct {
	statuses [5]uint64
	latency  latencyDistribution
}

var latencyBounds = [...]float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 60}

type latencyDistribution struct {
	bins [len(latencyBounds) + 1]uint64
	sum  float64
}

func (d *latencyDistribution) observe(seconds float64) {
	d.bins[sort.SearchFloat64s(latencyBounds[:], seconds)]++
	d.sum += seconds
}

func newGatewayMetrics(backlog func(context.Context) (int64, error)) *gatewayMetrics {
	return &gatewayMetrics{routes: make(map[string]*routeMetrics), exportBacklog: backlog}
}

func (op *operation) commit() error {
	if err := op.tx.Commit(); err != nil {
		return err
	}
	if m := op.gateway.metrics; m != nil && op.metrics != (transactionMetrics{}) {
		m.mu.Lock()
		m.leases.taskIssued += op.metrics.taskIssued
		m.leases.taskExpired += op.metrics.taskExpired
		m.leases.resourceIssued += op.metrics.resourceIssued
		m.leases.resourceExpired += op.metrics.resourceExpired
		m.mu.Unlock()
	}
	return nil
}

func (m *gatewayMetrics) observeLock(elapsed time.Duration, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		m.lockErrors++
		return
	}
	m.lockLatency.observe(elapsed.Seconds())
}

type metricResponse struct {
	http.ResponseWriter
	status int
}

func (w *metricResponse) WriteHeader(status int) {
	if status >= 200 && w.status == 0 {
		w.status = status
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *metricResponse) Write(data []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(data)
}

func (w *metricResponse) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (g *Gateway) serveMeasured(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	response := &metricResponse{ResponseWriter: w}
	// The embedding mux may already have set Pattern. Use only this Gateway's
	// route templates, or a fixed fallback for early rejection and unmatched paths.
	parentPattern := r.Pattern
	r.Pattern = ""
	g.serveHTTP(response, r)
	route := r.Pattern
	if r.Pattern == "" {
		r.Pattern = parentPattern
	}
	if g.a2a != nil && r.Method == http.MethodPost && (r.URL.Path == A2APath || r.URL.Path == A2APath+"/") {
		route = "POST " + A2APath
	}
	if route == "" || route == "/" {
		route = "other"
	}
	class := max(1, min(5, response.status/100))
	if response.status == 0 {
		class = 2
	}
	elapsed := time.Since(started).Seconds()
	m := g.metrics
	m.mu.Lock()
	defer m.mu.Unlock()
	values := m.routes[route]
	if values == nil {
		values = new(routeMetrics)
		m.routes[route] = values
	}
	values.statuses[class-1]++
	values.latency.observe(elapsed)
}

// MetricsHandler is a separate Prometheus handler. An embedding host must
// provide access control and attach it to its private monitoring listener.
func (g *Gateway) MetricsHandler() http.Handler {
	if g.metrics == nil {
		return http.NotFoundHandler()
	}
	return http.HandlerFunc(g.serveMetrics)
}

func (g *Gateway) serveMetrics(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	var oldest float64
	queueErr := g.db.QueryRowContext(ctx, `SELECT COALESCE((
		SELECT GREATEST(0, EXTRACT(EPOCH FROM clock_timestamp()-updated_at))::float8
		FROM gateway_tasks WHERE status='queued' ORDER BY queue_order LIMIT 1
	), 0)`).Scan(&oldest)
	m := g.metrics
	var backlog int64
	exportAvailable := false
	if m.exportBacklog != nil {
		events, err := m.exportBacklog(ctx)
		if err == nil && events >= 0 {
			backlog, exportAvailable = events, true
		}
	}
	pool := g.db.Stats()
	var out metricText
	out.gauge("queue_sample_available", "Whether the shared queue snapshot was read.", available(queueErr == nil))
	if queueErr == nil {
		out.gauge("queue_oldest_wait_seconds", "Elapsed time since the oldest queued task last entered the queue.", oldest)
	}
	out.family("db_connections", "gauge", "Current connections in this instance's Go database pool.")
	out.sample("db_connections", `{state="open"}`, pool.OpenConnections)
	out.sample("db_connections", `{state="in_use"}`, pool.InUse)
	out.sample("db_connections", `{state="idle"}`, pool.Idle)
	out.gauge("db_connection_limit", "Configured maximum open database connections per instance.", pool.MaxOpenConnections)
	out.counter("db_pool_wait_total", "Number of waits for a Go database pool connection.", pool.WaitCount)
	out.counter("db_pool_wait_seconds_total", "Total time waiting for a Go database pool connection.", pool.WaitDuration.Seconds())
	out.gauge("export_backlog_available", "Whether the exporter's durable backlog was read.", available(exportAvailable))
	if exportAvailable {
		out.gauge("export_backlog_events", "Events awaiting delivery from the durable checkpoint.", backlog)
	}
	m.writeProcessMetrics(&out)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(out.Bytes())
}

func (m *gatewayMetrics) writeProcessMetrics(out *metricText) {
	m.mu.Lock()
	routes := make(map[string]routeMetrics, len(m.routes))
	for route, values := range m.routes {
		routes[route] = *values
	}
	leases, lock, lockErrors := m.leases, m.lockLatency, m.lockErrors
	m.mu.Unlock()
	out.family("http_requests_total", "counter", "Gateway HTTP requests by route template and status class.")
	for route, values := range routes {
		for index, count := range values.statuses {
			out.sample("http_requests_total", fmt.Sprintf(`{route=%q,status_class="%dxx"}`, route, index+1), count)
		}
	}
	out.family("http_request_duration_seconds", "histogram", "Gateway HTTP request duration.")
	for route, values := range routes {
		out.histogram("http_request_duration_seconds", fmt.Sprintf("route=%q", route), values.latency)
	}
	out.family("lease_issued_total", "counter", "New committed task dispatches and resource leases.")
	out.sample("lease_issued_total", `{kind="task"}`, leases.taskIssued)
	out.sample("lease_issued_total", `{kind="resource"}`, leases.resourceIssued)
	out.family("lease_expired_total", "counter", "Committed lease cancellations due to expiry.")
	out.sample("lease_expired_total", `{kind="task"}`, leases.taskExpired)
	out.sample("lease_expired_total", `{kind="resource"}`, leases.resourceExpired)
	out.family("db_advisory_lock_acquire_duration_seconds", "histogram", "Time to acquire the transaction advisory lock, including the SQL round trip.")
	out.histogram("db_advisory_lock_acquire_duration_seconds", "", lock)
	out.counter("db_advisory_lock_errors_total", "Failed advisory lock acquisition calls.", lockErrors)
}

type metricText struct{ bytes.Buffer }

func (w *metricText) family(name, kind, help string) {
	fmt.Fprintf(w, "# HELP corgi_gateway_%s %s\n# TYPE corgi_gateway_%s %s\n", name, help, name, kind)
}

func (w *metricText) sample(name, labels string, value any) {
	fmt.Fprintf(w, "corgi_gateway_%s%s %v\n", name, labels, value)
}

func (w *metricText) gauge(name, help string, value any) {
	w.family(name, "gauge", help)
	w.sample(name, "", value)
}

func (w *metricText) counter(name, help string, value any) {
	w.family(name, "counter", help)
	w.sample(name, "", value)
}

func (w *metricText) histogram(name, labels string, d latencyDistribution) {
	var cumulative uint64
	prefix, suffix := "{", ""
	if labels != "" {
		prefix += labels + ","
		suffix = "{" + labels + "}"
	}
	for i, upper := range latencyBounds {
		cumulative += d.bins[i]
		w.sample(name+"_bucket", prefix+`le="`+strconv.FormatFloat(upper, 'g', -1, 64)+`"}`, cumulative)
	}
	cumulative += d.bins[len(latencyBounds)]
	w.sample(name+"_bucket", prefix+`le="+Inf"}`, cumulative)
	w.sample(name+"_sum", suffix, d.sum)
	w.sample(name+"_count", suffix, cumulative)
}

func available(ok bool) int {
	if ok {
		return 1
	}
	return 0
}

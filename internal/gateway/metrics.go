package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/whippet/corgi/internal/telemetry"
)

type transactionMetrics struct {
	taskIssued, taskExpired         uint64
	resourceIssued, resourceExpired uint64
}

type gatewayMetrics struct {
	mu              sync.Mutex
	routes          map[string]*routeMetrics
	leases          transactionMetrics
	lockLatency     latencyDistribution
	lockErrors      uint64
	eventDeliveries map[string]uint64
	rateLimited     map[string]uint64
	traces          atomic.Pointer[telemetry.Exporter]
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

func newGatewayMetrics() *gatewayMetrics {
	return &gatewayMetrics{
		routes: make(map[string]*routeMetrics), eventDeliveries: make(map[string]uint64), rateLimited: make(map[string]uint64),
	}
}

func (m *gatewayMetrics) observeRateLimit(project string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rateLimited[project]++
}

func (op *operation) commit() error {
	var traces *telemetry.Exporter
	var started time.Time
	if m := op.gateway.metrics; m != nil && (op.event.TaskID != "" || op.event.AttemptID != "") {
		traces = m.traces.Load()
		if traces != nil {
			started = time.Now()
		}
	}
	if err := op.tx.Commit(); err != nil {
		return err
	}
	if traces != nil {
		traces.Committed(op.ctx, op.event.TaskID, op.event.AttemptID, started)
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

func (m *gatewayMetrics) observeEventDelivery(result string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.eventDeliveries[result]++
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

// Preserve SSE streaming for handlers that assert http.Flusher directly.
func (w *metricResponse) Flush() { _ = w.FlushError() }
func (w *metricResponse) FlushError() error {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return http.NewResponseController(w.ResponseWriter).Flush()
}

// EnableOTLP attaches a single optional traces exporter to OpenWithMetrics.
// The caller must defer the returned stop function after a successful start.
func (g *Gateway) EnableOTLP(endpoint string) (func(), error) {
	if g.metrics == nil {
		return nil, errors.New("OTLP requires OpenWithMetrics")
	}
	e, err := telemetry.New(endpoint)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return func() {}, nil
	}
	if !g.metrics.traces.CompareAndSwap(nil, e) {
		e.Close()
		return nil, errors.New("OTLP already enabled")
	}
	return func() {
		if g.metrics.traces.CompareAndSwap(e, nil) {
			e.Close()
		}
	}, nil
}

func metricRoute(path, pattern string, status int) string {
	// Protocol SDKs can replace Pattern with their own nested resource paths.
	if tail, ok := strings.CutPrefix(path, "/v1/projects/"); ok {
		_, rest, _ := strings.Cut(tail, "/")
		switch {
		case strings.HasPrefix(rest, "agents/"):
			return "/v1/projects/{project}/agents/{alias}/"
		case rest == "mcp":
			return "/v1/projects/{project}/mcp"
		case rest == "agents":
			return "/v1/projects/{project}/agents"
		}
	}
	switch {
	case pattern == "" || pattern == "/" || status/100 == 3:
		return "other"
	default:
		return pattern
	}
}

func (g *Gateway) serveMeasured(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	response := &metricResponse{ResponseWriter: w}
	traces := g.metrics.traces.Load()
	original := r
	path := r.URL.Path
	ctx := r.Context()
	if traces != nil {
		ctx = traces.Start(ctx)
		r = r.WithContext(ctx)
	}
	parentPattern := r.Pattern
	r.Pattern = ""
	g.serveHTTP(response, r)
	route := metricRoute(path, r.Pattern, response.status)
	original.Pattern = r.Pattern
	if original.Pattern == "" {
		original.Pattern = parentPattern
	}
	if response.status == 0 && r.Context().Err() == context.Canceled {
		return
	}
	class := max(1, min(5, response.status/100))
	if response.status == 0 {
		class = 2
	}
	elapsed := time.Since(started).Seconds()
	if traces != nil {
		traces.End(ctx, route, class, started)
	}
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
		FROM gateway_tasks t WHERE `+managedQueue+` ORDER BY queue_order LIMIT 1
	), 0)`).Scan(&oldest)
	backlog, exportErr := g.exportBacklog(ctx)
	var pendingEvents, pendingTasks, pendingPush int64
	taskErr := g.db.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM gateway_tasks WHERE reconciliation_pending),
		(SELECT count(DISTINCT event_id) FROM gateway_task_deliveries WHERE state='pending')`).Scan(&pendingTasks, &pendingPush)
	eventErr := g.db.QueryRowContext(ctx, `SELECT COUNT(DISTINCT event_id)
		FROM gateway_event_deliveries WHERE status='pending'`).Scan(&pendingEvents)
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
	out.gauge("export_backlog_available", "Whether the exporters' durable backlog was read.", available(exportErr == nil))
	if exportErr == nil {
		out.gauge("export_backlog_events", "Events awaiting delivery from the durable checkpoint.", backlog)
	}
	out.gauge("event_sample_available", "Whether event and reconciliation snapshots were read.", available(eventErr == nil && taskErr == nil))
	if taskErr == nil {
		out.gauge("reconciliation_pending", "Tasks awaiting reconciliation.", pendingTasks)
		out.gauge("push_pending", "Task events awaiting push delivery.", pendingPush)
	}
	if eventErr == nil {
		fmt.Fprintln(&out, "# HELP gateway_event_outbox_pending Outbox events with one or more pending deliveries.")
		fmt.Fprintln(&out, "# TYPE gateway_event_outbox_pending gauge")
		fmt.Fprintf(&out, "gateway_event_outbox_pending %d\n", pendingEvents)
	}
	g.metrics.writeProcessMetrics(&out)
	g.writeSuspendedKeyMetrics(ctx, &out)
	g.sessions.metrics.write(&out)
	g.writeWorkerPoolMetrics(ctx, &out)
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(out.Bytes())
}

func (g *Gateway) writeSuspendedKeyMetrics(ctx context.Context, out *metricText) {
	rows, err := g.db.QueryContext(ctx, `SELECT project_id,COALESCE(suspended_reason_code,'unknown'),count(*)
		FROM gateway_keys k JOIN gateway_key_lineages l USING(workspace_id,lineage_id)
 JOIN gateway_consumers c USING(workspace_id,lineage_id)
 WHERE c.enabled AND l.suspended_at IS NOT NULL AND k.revoked_at IS NULL AND l.revoked_at IS NULL
		AND (expires_at IS NULL OR expires_at>statement_timestamp())
		GROUP BY 1,2 ORDER BY 1,2`)
	if err != nil {
		return
	}
	type suspendedCount struct {
		project, reason string
		count           int64
	}
	counts, err := collect(rows, func(row scanner) (suspendedCount, error) {
		var value suspendedCount
		err := row.Scan(&value.project, &value.reason, &value.count)
		return value, err
	})
	if err != nil {
		return
	}
	fmt.Fprintln(out, "# HELP gateway_keys_suspended Currently suspended Keys in the shared database.")
	fmt.Fprintln(out, "# TYPE gateway_keys_suspended gauge")
	for _, value := range counts {
		fmt.Fprintf(out, "gateway_keys_suspended{project=%q,reason=%q} %d\n", value.project, value.reason, value.count)
	}
}

func (m *gatewayMetrics) writeProcessMetrics(out *metricText) {
	if e := m.traces.Load(); e != nil {
		stats := e.Stats()
		out.counter("otlp_sent_total", "Spans in acknowledged OTLP batches.", stats.Sent)
		out.counter("otlp_failed_total", "Spans in failed or partially rejected OTLP batches.", stats.Failed)
		out.counter("otlp_dropped_total", "Spans discarded because the queue was full.", stats.Dropped)
	}
	m.mu.Lock()
	routes := make(map[string]routeMetrics, len(m.routes))
	for route, values := range m.routes {
		routes[route] = *values
	}
	rateLimited := make(map[string]uint64, len(m.rateLimited))
	for project, value := range m.rateLimited {
		rateLimited[project] = value
	}
	leases, lock, lockErrors := m.leases, m.lockLatency, m.lockErrors
	delivered, retry, dead := m.eventDeliveries[eventDelivered], m.eventDeliveries[eventRetry], m.eventDeliveries[eventDead]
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
	fmt.Fprintln(out, "# HELP gateway_event_deliveries_total Committed event delivery results in this instance.")
	fmt.Fprintln(out, "# TYPE gateway_event_deliveries_total counter")
	fmt.Fprintf(out, "gateway_event_deliveries_total{result=%q} %d\n", eventDelivered, delivered)
	fmt.Fprintf(out, "gateway_event_deliveries_total{result=%q} %d\n", eventRetry, retry)
	fmt.Fprintf(out, "gateway_event_deliveries_total{result=%q} %d\n", eventDead, dead)
	fmt.Fprintln(out, "# HELP gateway_rate_limited_total Requests rejected by the Key rate limiter in this instance.")
	fmt.Fprintln(out, "# TYPE gateway_rate_limited_total counter")
	for project, value := range rateLimited {
		fmt.Fprintf(out, "gateway_rate_limited_total{project=%q} %d\n", project, value)
	}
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

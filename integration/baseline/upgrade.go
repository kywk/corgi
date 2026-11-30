package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	drainedSignal = "EA4_GATEWAY_2_DRAINED"
	metricsToken  = "synthetic-ea4-monitoring-token-0001"
)

type rollingRoute struct {
	mu       sync.Mutex
	phase    string
	pending  [2]int
	observed *httpMetrics
}

type upgradeResult struct {
	FromRevision         string                           `json:"from_revision"`
	DrainStartedAt       time.Time                        `json:"drain_started_at"`
	DrainedAt            time.Time                        `json:"drained_at"`
	AdmittedAt           time.Time                        `json:"admitted_at"`
	InflightAtDrain      int                              `json:"inflight_at_drain"`
	QueueSecondsAtAdmit  float64                          `json:"queue_seconds_at_admit"`
	SmallClaimsWithQueue int                              `json:"mixed_small_claims_while_large_queued"`
	SmallMaxClaimGapMS   float64                          `json:"mixed_small_max_claim_gap_ms"`
	DataCrossRead        bool                             `json:"old_and_new_data_cross_read"`
	MetricsVerified      bool                             `json:"metrics_verified"`
	ExportBacklogEvents  int64                            `json:"export_backlog_events"`
	HTTP                 map[string]map[string]*httpStats `json:"http"`
}

func (a *api) selectHost() (string, string, func()) {
	pos := int((a.next.Add(1) - 1) % uint64(len(a.hosts)))
	rolling := a.rolling
	if rolling == nil {
		return a.hosts[pos], "", nil
	}
	rolling.mu.Lock()
	phase := rolling.phase
	if phase == "survivor" {
		pos = 0
	}
	rolling.pending[pos]++
	rolling.mu.Unlock()
	return a.hosts[pos], phase, func() {
		rolling.mu.Lock()
		rolling.pending[pos]--
		rolling.mu.Unlock()
	}
}

func (a *api) record(started time.Time, phase, op, host string, status int, err error) {
	a.metrics.record(started, op, host, status, err)
	if a.rolling != nil && started.Before(a.metrics.end) {
		a.rolling.observed.recordPhase(started, phase, op, host, status, err)
	}
}

type cutover struct {
	result *upgradeResult
	err    error
}

func (a *api) upgrade(ctx context.Context, begin, end time.Time) cutover {
	r := a.rolling
	result := &upgradeResult{FromRevision: os.Getenv("EA4_FROM_REVISION")}
	ctx, cancel := context.WithDeadline(ctx, end)
	defer cancel()
	if !wait(ctx, time.Until(begin)) {
		return cutover{result, ctx.Err()}
	}
	r.mu.Lock()
	r.phase = "survivor" // New consumer and Worker requests now go to gateway-1.
	result.DrainStartedAt = time.Now().UTC()
	result.InflightAtDrain = r.pending[1]
	for r.pending[1] > 0 {
		r.mu.Unlock()
		if !wait(ctx, 10*time.Millisecond) {
			return cutover{result, errors.New("gateway-2 had requests in flight when the load window ended")}
		}
		r.mu.Lock()
	}
	r.mu.Unlock()
	result.DrainedAt = time.Now().UTC()
	fmt.Fprintln(os.Stderr, drainedSignal)
	for {
		// The old binary has no monitoring listener. A successful scrape and
		// health check together identify the ready candidate in the same slot.
		body, err := a.scrape(ctx, metricsToken, http.StatusOK)
		if err == nil {
			_, err = a.send(ctx, a.hosts[1], http.MethodGet, "/healthz", "", nil, nil, http.StatusOK)
		}
		if err == nil {
			value, found := metricValue(body, "corgi_gateway_queue_oldest_wait_seconds")
			if !found {
				return cutover{result, errors.New("candidate did not expose a shared queue sample")}
			}
			result.QueueSecondsAtAdmit = value
			r.mu.Lock()
			result.AdmittedAt = time.Now().UTC()
			r.phase = "mixed"
			r.mu.Unlock()
			return cutover{result, nil}
		}
		if !wait(ctx, 100*time.Millisecond) {
			return cutover{result, fmt.Errorf("candidate did not become ready under load: %w", err)}
		}
	}
}

func (a *api) scrape(ctx context.Context, token string, expected int) (string, error) {
	url := "http://" + a.hosts[1] + ":9090/metrics"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := a.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != expected {
		return "", fmt.Errorf("metrics listener returned HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return string(body), err
}

func metricValue(body, name string) (float64, bool) {
	for _, line := range strings.Split(body, "\n") {
		if raw, ok := strings.CutPrefix(line, name+" "); ok {
			value, err := strconv.ParseFloat(raw, 64)
			return value, err == nil
		}
	}
	return 0, false
}

func (a *api) verifyMetrics(ctx context.Context, secrets ...string) error {
	if _, err := a.send(ctx, a.hosts[1], http.MethodGet, "/metrics", metricsToken, nil, nil, http.StatusNotFound); err != nil {
		return err
	}
	if _, err := a.scrape(ctx, adminToken, http.StatusUnauthorized); err != nil {
		return err
	}
	if _, err := a.scrape(ctx, "", http.StatusUnauthorized); err != nil {
		return err
	}
	body, err := a.scrape(ctx, metricsToken, http.StatusOK)
	if err != nil {
		return err
	}
	checks := map[string]float64{
		"corgi_gateway_queue_sample_available":                                         1,
		"corgi_gateway_db_connection_limit":                                            1,
		"corgi_gateway_db_pool_wait_total":                                             0,
		"corgi_gateway_db_advisory_lock_acquire_duration_seconds_count":                1,
		`corgi_gateway_http_requests_total{route="POST /v1/tasks",status_class="2xx"}`: 1,
		`corgi_gateway_http_request_duration_seconds_count{route="POST /v1/tasks"}`:    1,
		`corgi_gateway_lease_issued_total{kind="task"}`:                                1,
		`corgi_gateway_lease_expired_total{kind="task"}`:                               0,
	}
	for metric, minimum := range checks {
		if value, found := metricValue(body, metric); !found || value < minimum {
			return fmt.Errorf("missing or invalid metric %s", metric)
		}
	}
	for _, secret := range append(secrets, adminToken, metricsToken, modelCredential, "baseline-consumer") {
		if secret != "" && strings.Contains(body, secret) {
			return errors.New("metrics included a fixture identifier or credential")
		}
	}
	return nil
}

func (a *api) verifyExportBacklog(ctx context.Context, db *sql.DB) (int64, error) {
	// Use an isolated fixture checkpoint scoped to the old and new model
	// history. The focused PostgreSQL test covers the E3 authorization/ACK API.
	if _, err := db.ExecContext(ctx, `INSERT INTO gateway_audit_checkpoints (id,project_id,workspace_id,filters,cursor)
		VALUES ('ea4-checkpoint',$1,$2,'{"action":"task.create"}','ea4-cursor')`, recoveryProject, workspace); err != nil {
		return 0, err
	}
	body, err := a.scrape(ctx, metricsToken, http.StatusOK)
	if err != nil {
		return 0, err
	}
	available, found := metricValue(body, "corgi_gateway_export_backlog_available")
	if !found || available != 1 {
		return 0, errors.New("candidate export backlog is unavailable")
	}
	events, found := metricValue(body, "corgi_gateway_export_backlog_events")
	if !found || events != 2 || strings.Contains(body, "ea4-checkpoint") || strings.Contains(body, "ea4-cursor") {
		return 0, errors.New("candidate did not expose the expected two pending deliveries without checkpoint identifiers")
	}
	return int64(events), nil
}

func (a *api) checkUpgrade(ctx context.Context, db *sql.DB, result *upgradeResult, end time.Time) error {
	for phase, stats := range result.HTTP {
		for _, project := range []string{large, small} {
			s := stats["submit_"+project]
			if s == nil || s.Requests == 0 {
				return fmt.Errorf("no %s Project submissions during %s", project, phase)
			}
		}
		for op, s := range stats {
			if s.Errors != 0 {
				return fmt.Errorf("%s had HTTP errors during %s", op, phase)
			}
			if phase == "survivor" && s.ByGateway[a.hosts[1]] != 0 {
				return errors.New("gateway-2 received new workload during its drain")
			}
		}
	}
	for _, op := range []string{"legacy_finish", "finish", "submit_large", "submit_small"} {
		s := result.HTTP["mixed"][op]
		if s == nil || s.ByGateway[a.hosts[1]] == 0 {
			return fmt.Errorf("candidate did not handle %s under mixed-version load", op)
		}
	}
	smallRun, err := projectOutcome(ctx, db, small, result.AdmittedAt, end)
	if err != nil {
		return err
	}
	result.SmallClaimsWithQueue = smallRun.ClaimsWithLargeQueue
	result.SmallMaxClaimGapMS = smallRun.MaxPressureClaimGapMS
	if result.SmallClaimsWithQueue == 0 {
		return errors.New("small Project made no progress while the large Project queued work after cutover")
	}
	return nil
}

type proxyStatus struct {
	http.ResponseWriter
	status int
}

func (w *proxyStatus) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *proxyStatus) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (a *api) legacyProxy() http.Handler {
	proxies := make(map[string]*httputil.ReverseProxy)
	for _, host := range a.hosts {
		proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "http", Host: host + ":8080"})
		proxy.Transport = a.client.Transport
		proxies[host] = proxy
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, phase, release := a.selectHost()
		defer release()
		started := time.Now()
		response := &proxyStatus{ResponseWriter: w, status: http.StatusOK}
		proxies[host].ServeHTTP(response, r)
		// Older runtime calls use fixed suffixes; no task or attempt ID is a label.
		operation := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		var err error
		if response.status >= 400 {
			err = errors.New("legacy node HTTP failure")
		}
		if r.Context().Err() == nil {
			a.record(started, phase, "legacy_"+operation, host, response.status, err)
		}
	})
}

func (a *api) startLegacy(ctx context.Context, n node, workTime time.Duration) (func() error, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	proxy := &http.Server{Handler: a.legacyProxy(), ReadHeaderTimeout: 3 * time.Second}
	go func() { _ = proxy.Serve(listener) }()
	cmd := exec.CommandContext(ctx, "/legacy-node")
	cmd.Env = []string{
		"LEGACY_GATEWAY=http://" + listener.Addr().String(), "LEGACY_NODE=" + strings.TrimPrefix(n.path, "/v1/nodes/"),
		"LEGACY_TOKEN=" + n.token, "LEGACY_WORK_TIME=" + workTime.String(),
	}
	cmd.Stderr = os.Stderr
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		proxy.Close()
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	return func() error {
		err := <-done
		proxy.Close()
		if errors.Is(err, ctx.Err()) {
			return nil
		}
		return err
	}, nil
}

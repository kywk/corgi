package main

import (
	"context"
	"database/sql"
	"math"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/lib/pq"
)

type report struct {
	SchemaVersion           int                              `json:"schema_version"`
	Revision                string                           `json:"revision"`
	Dirty                   bool                             `json:"dirty"`
	StartedAt               time.Time                        `json:"started_at"`
	Instances               int                              `json:"gateway_instances"`
	Go                      string                           `json:"go"`
	Platform                string                           `json:"platform"`
	CPUs                    int                              `json:"runner_cpus"`
	Postgres                string                           `json:"postgres"`
	PostgresMaxConnections  int                              `json:"postgres_max_connections"`
	Workload                workloadReport                   `json:"workload"`
	DrainMS                 float64                          `json:"drain_ms"`
	Projects                map[string]projectResult         `json:"projects"`
	HTTP                    map[string]map[string]*httpStats `json:"http"`
	Database                databaseResult                   `json:"database"`
	Renewal                 renewalResult                    `json:"renewal_probe"`
	Upgrade                 *upgradeResult                   `json:"upgrade,omitempty"`
	ProbeSettlementVerified bool                             `json:"probe_settlement_verified"`
	Issues                  []string                         `json:"issues"`
}

type workloadReport struct {
	Duration             string `json:"duration"`
	DrainTimeout         string `json:"drain_timeout"`
	Workers              int    `json:"workers"`
	WorkTime             string `json:"work_time"`
	SmallRate            int    `json:"small_rate_per_second"`
	LargeRate            int    `json:"large_rate_per_second"`
	SubmitWindow         int    `json:"max_in_flight_submissions_per_project"`
	Heartbeat            string `json:"worker_heartbeat_interval"`
	RenewalProbeInterval string `json:"renewal_probe_interval"`
	SampleInterval       string `json:"database_sample_interval"`
}

type renewalResult struct {
	Target   int `json:"target"`
	Extended int `json:"extended"`
	Failed   int `json:"failed"`
}

type projectResult struct {
	Target                int      `json:"target_submissions"`
	Sent                  int      `json:"sent_submissions"`
	Accepted              int      `json:"accepted"`
	Claimed               int      `json:"claimed"`
	Completed             int      `json:"succeeded"`
	Charges               int      `json:"charges"`
	ChargeMismatches      int      `json:"charge_mismatches"`
	Expired               int      `json:"lease_expired"`
	ExpiryRate            *float64 `json:"lease_expiry_rate"`
	ClaimsDuringPressure  int      `json:"claims_during_pressure"`
	ClaimsWithLargeQueue  int      `json:"claims_while_large_queued"`
	ClaimsPerSecond       float64  `json:"claims_per_second_during_pressure"`
	CompletionsPerSecond  float64  `json:"completions_per_second_during_pressure"`
	PeakOldestQueueMS     float64  `json:"peak_sampled_oldest_queue_ms"`
	QueueP95MS            *float64 `json:"queue_p95_ms"`
	MaxPressureClaimGapMS float64  `json:"max_pressure_claim_gap_ms"`
}

func projectOutcome(ctx context.Context, db *sql.DB, project string, started, end time.Time) (projectResult, error) {
	var r projectResult
	var pressureSuccesses int
	// In this workload each task is submitted once and can have only one successful claim.
	err := db.QueryRowContext(ctx, `WITH claims AS (
		SELECT task_id, min(at) AS claimed_at FROM gateway_audit
		WHERE action='attempt.claim' AND outcome='ok' GROUP BY task_id
	), jobs AS (
		SELECT t.project_id, t.status, t.reason_code, t.created_at, t.updated_at, claims.claimed_at,
			c.task_id IS NOT NULL AS charged, COALESCE(c.amount_minor=1 AND c.currency='TWD', false) AS price_matches
		FROM gateway_tasks t LEFT JOIN claims ON claims.task_id=t.id
		LEFT JOIN gateway_task_charges c ON c.task_id=t.id WHERE t.idempotency_key<>$4
	), pressure_claims AS (
		SELECT claimed_at, claimed_at - lag(claimed_at, 1, $2::timestamptz) OVER (ORDER BY claimed_at) AS gap,
			EXISTS (SELECT 1 FROM jobs queued WHERE queued.project_id=$5 AND queued.created_at<=j.claimed_at
				AND (queued.claimed_at IS NULL OR queued.claimed_at>j.claimed_at)) AS large_queued
		FROM jobs j WHERE project_id=$1 AND claimed_at>=$2 AND claimed_at<$3
	)
	SELECT count(*), count(claimed_at), count(*) FILTER (WHERE status='succeeded'),
		count(*) FILTER (WHERE charged), count(*) FILTER (WHERE charged<>(status='succeeded') OR charged AND NOT price_matches),
		count(*) FILTER (WHERE reason_code='lease_expired'),
		(SELECT count(*) FROM pressure_claims), (SELECT count(*) FROM pressure_claims WHERE large_queued),
		count(*) FILTER (WHERE status='succeeded' AND updated_at>=$2 AND updated_at<$3),
		percentile_disc(0.95) WITHIN GROUP (ORDER BY EXTRACT(EPOCH FROM claimed_at-created_at)*1000)::float8,
		(EXTRACT(EPOCH FROM GREATEST((SELECT max(gap) FROM pressure_claims),
			$3::timestamptz - COALESCE((SELECT max(claimed_at) FROM pressure_claims), $2)))*1000)::float8
	FROM jobs WHERE project_id=$1`, project, started, end, probeKey, large).Scan(
		&r.Accepted, &r.Claimed, &r.Completed, &r.Charges, &r.ChargeMismatches, &r.Expired,
		&r.ClaimsDuringPressure, &r.ClaimsWithLargeQueue, &pressureSuccesses, &r.QueueP95MS, &r.MaxPressureClaimGapMS,
	)
	seconds := end.Sub(started).Seconds()
	r.ClaimsPerSecond = float64(r.ClaimsDuringPressure) / seconds
	r.CompletionsPerSecond = float64(pressureSuccesses) / seconds
	if r.Claimed > 0 {
		rate := float64(r.Expired) / float64(r.Claimed)
		r.ExpiryRate = &rate
	}
	return r, err
}

type httpMetrics struct {
	mu     sync.Mutex
	end    time.Time
	phases map[string]map[string]*httpStats
}

type httpStats struct {
	Requests     int            `json:"requests"`
	Errors       int            `json:"errors"`
	ErrorRate    float64        `json:"error_rate"`
	SuccessP95MS *float64       `json:"success_p95_ms"`
	Statuses     map[string]int `json:"http_status_counts"`
	ByGateway    map[string]int `json:"requests_by_gateway"`
	latencies    []float64
}

func newHTTPMetrics(end time.Time) *httpMetrics {
	return &httpMetrics{end: end, phases: map[string]map[string]*httpStats{"pressure": {}, "drain": {}}}
}

func (m *httpMetrics) record(started time.Time, operation, host string, status int, err error) {
	phase := "pressure"
	if !started.Before(m.end) {
		phase = "drain"
	}
	m.recordPhase(started, phase, operation, host, status, err)
}

func (m *httpMetrics) recordPhase(started time.Time, phase, operation, host string, status int, err error) {
	elapsed := milliseconds(time.Since(started))
	m.mu.Lock()
	defer m.mu.Unlock()
	entries := m.phases[phase]
	s := entries[operation]
	if s == nil {
		s = &httpStats{Statuses: make(map[string]int), ByGateway: make(map[string]int)}
		entries[operation] = s
	}
	s.Requests++
	s.Statuses[strconv.Itoa(status)]++
	s.ByGateway[host]++
	if err != nil {
		s.Errors++
	} else {
		s.latencies = append(s.latencies, elapsed)
	}
}

func (m *httpMetrics) finish() map[string]map[string]*httpStats {
	for _, phase := range m.phases {
		for _, s := range phase {
			s.ErrorRate = float64(s.Errors) / float64(s.Requests)
			s.SuccessP95MS = p95(s.latencies)
			s.latencies = nil
		}
	}
	return m.phases
}

type databaseResult struct {
	Samples            int                    `json:"samples"`
	Errors             int                    `json:"sample_errors"`
	LastSampleError    string                 `json:"last_sample_error,omitempty"`
	LargeQueuedSamples int                    `json:"large_queued_samples"`
	WaitSamples        int                    `json:"advisory_wait_samples"`
	PeakWaiters        int                    `json:"peak_sampled_advisory_waiters"`
	WaitAgeP95MS       *float64               `json:"advisory_wait_age_p95_ms"`
	Sessions           map[string]sessionPeak `json:"gateway_sessions"`
	PeakOldestQueueMS  map[string]float64     `json:"-"`
}

type sessionPeak struct {
	Total  int64 `json:"peak_sampled_total"`
	Active int64 `json:"peak_sampled_active"`
}

func observe(ctx context.Context, db *sql.DB, end time.Time, hosts []string) databaseResult {
	r := databaseResult{Sessions: make(map[string]sessionPeak), PeakOldestQueueMS: make(map[string]float64)}
	var waitAges []float64
	for ctx.Err() == nil && time.Now().Before(end) {
		var oldestLarge, oldestSmall float64
		var waiters int
		var ages []float64
		var total, active []int64
		// objsubid=2 selects the two-integer advisory lock used by Gateway transactions.
		err := db.QueryRowContext(ctx, `WITH waits AS (
			SELECT EXTRACT(EPOCH FROM clock_timestamp()-waitstart)*1000 AS age_ms FROM pg_locks
			WHERE locktype='advisory' AND NOT granted AND classid=741409 AND objid=1 AND objsubid=2
			AND database=(SELECT oid FROM pg_database WHERE datname=current_database())
		), queue AS (
			SELECT project_id, EXTRACT(EPOCH FROM clock_timestamp()-min(created_at))*1000 AS oldest_ms
			FROM gateway_tasks WHERE status='queued' GROUP BY project_id
		)
		SELECT COALESCE((SELECT oldest_ms FROM queue WHERE project_id=$1), 0)::float8,
			COALESCE((SELECT oldest_ms FROM queue WHERE project_id=$2), 0)::float8,
			(SELECT count(*) FROM waits), (SELECT array_agg(age_ms::float8) FROM waits WHERE age_ms>=0),
			ARRAY[count(*) FILTER (WHERE application_name='gateway-1'), count(*) FILTER (WHERE application_name='gateway-2')],
			ARRAY[count(*) FILTER (WHERE application_name='gateway-1' AND state='active'),
				count(*) FILTER (WHERE application_name='gateway-2' AND state='active')]
		FROM pg_stat_activity WHERE datname=current_database() AND backend_type='client backend'`, large, small).Scan(
			&oldestLarge, &oldestSmall, &waiters, pq.Array(&ages), pq.Array(&total), pq.Array(&active),
		)
		if err != nil {
			r.Errors++
			r.LastSampleError = err.Error()
		} else {
			r.Samples++
			if oldestLarge > 0 {
				r.LargeQueuedSamples++
			}
			if waiters > 0 {
				r.WaitSamples++
			}
			r.PeakWaiters = max(r.PeakWaiters, waiters)
			waitAges = append(waitAges, ages...)
			r.PeakOldestQueueMS[large] = max(r.PeakOldestQueueMS[large], oldestLarge)
			r.PeakOldestQueueMS[small] = max(r.PeakOldestQueueMS[small], oldestSmall)
			for i, host := range hosts {
				peak := r.Sessions[host]
				r.Sessions[host] = sessionPeak{Total: max(peak.Total, total[i]), Active: max(peak.Active, active[i])}
			}
		}
		wait(ctx, min(sampleEvery, time.Until(end)))
	}
	r.WaitAgeP95MS = p95(waitAges)
	return r
}

func milliseconds(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }

func p95(samples []float64) *float64 {
	if len(samples) == 0 {
		return nil
	}
	slices.Sort(samples)
	value := samples[int(math.Ceil(float64(len(samples))*0.95))-1]
	return &value
}

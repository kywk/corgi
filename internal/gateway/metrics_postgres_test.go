package gateway

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPostgresMetricsCommittedLeasesAndBacklog(t *testing.T) {
	f := postgresFixtureConfig(t)
	f.config.LeaseTTL = 30 * time.Second
	var sourceUnavailable atomic.Bool
	f.config.Metrics = &MetricsConfig{ExportBacklog: func(context.Context) (int64, error) {
		if sourceUnavailable.Load() {
			return 0, errors.New("synthetic-private-export-error")
		}
		return 17, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	g, err := Open(ctx, f.config)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	mux := http.NewServeMux()
	mux.Handle("/v1/", g.Handler())
	mux.Handle("/monitor", g.MetricsHandler())
	server := httptest.NewServer(mux)
	defer server.Close()
	f.base = server.URL

	policy := basicPolicy("qa")
	policy.MaxConcurrency = 2
	f.project("alpha", policy, policy)
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", testAgent)
	token := f.key("alpha", RoleProject, "qa").Token
	node := f.node("task-fixture", "self_managed", "alpha")
	f.node("resource-fixture", "self_managed", "alpha")
	task := f.submit(token, taskInput("synthetic-key"))
	active := f.claim(http.StatusOK, "task-fixture", node, "claim-fixture")
	f.claim(http.StatusOK, "task-fixture", node, "claim-fixture")
	resource := unpack[ResourceLease](t, f.want(http.StatusCreated, "POST", "/resources/leases", token, "alice", map[string]string{
		"workspace_id": "qa", "node_id": "resource-fixture", "idempotency_key": "lease-fixture",
	}))
	f.task(token, task)

	readMetrics := func(expected ...string) string {
		t.Helper()
		r, err := f.exchangeAt("GET", "/monitor", "", "", nil)
		if err != nil || r.code != http.StatusOK {
			t.Fatalf("metrics response %d: %v", r.code, err)
		}
		body := string(r.body)
		for _, sample := range expected {
			if !strings.Contains(body, "\n"+sample+"\n") {
				t.Errorf("metrics omitted %s", sample)
			}
		}
		for _, private := range []string{task, active.AttemptID, token, node, "alice", "synthetic-private-export-error"} {
			if strings.Contains(body, private) {
				t.Error("metrics disclosed fixture data")
			}
		}
		return body
	}
	readMetrics(
		`corgi_gateway_lease_issued_total{kind="task"} 1`,
		`corgi_gateway_lease_issued_total{kind="resource"} 1`,
		`corgi_gateway_http_requests_total{route="GET /v1/tasks/{id}",status_class="2xx"} 1`,
		`corgi_gateway_export_backlog_available 1`,
		`corgi_gateway_export_backlog_events 17`,
	)
	expire := func(commit bool) {
		t.Helper()
		tx, now, err := g.transaction(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
		if _, err := op.exec("UPDATE gateway_attempts SET expires_at=$2 WHERE id=$1", active.AttemptID, now.Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		if _, err := op.exec("UPDATE gateway_resource_leases SET expires_at=$2 WHERE id=$1", resource.ID, now.Add(-time.Second)); err != nil {
			t.Fatal(err)
		}
		if err := op.expire(); err != nil {
			t.Fatal(err)
		}
		if commit {
			if err := op.commit(); err != nil {
				t.Fatal(err)
			}
		}
	}
	expire(false)
	readMetrics(`corgi_gateway_lease_expired_total{kind="task"} 0`, `corgi_gateway_lease_expired_total{kind="resource"} 0`)
	expire(true)
	expire(true)
	sourceUnavailable.Store(true)
	body := readMetrics(`corgi_gateway_lease_expired_total{kind="task"} 1`, `corgi_gateway_lease_expired_total{kind="resource"} 1`,
		`corgi_gateway_export_backlog_available 0`)
	if strings.Contains(body, "corgi_gateway_export_backlog_events") {
		t.Error("unavailable backlog must have no event gauge")
	}
}

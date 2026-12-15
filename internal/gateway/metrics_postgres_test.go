package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestPostgresSweepUsesInjectedClock(t *testing.T) {
	f := newPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Date(2026, time.December, 8, 0, 0, 0, 0, time.UTC)
	var elapsed atomic.Int64
	g, err := open(ctx, f.config, f.adminConfig(), true, func() time.Time {
		return start.Add(time.Duration(elapsed.Load()))
	})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	server := httptest.NewServer(g.Handler())
	defer server.Close()
	f.base = server.URL

	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA)
	token := f.key("alpha", fixtureQA).Token
	stNodeWithReady(f, "resource-fixture", routeGateway, nil, NodeProject{WorkspaceID: "alpha", ProjectID: fixtureQA})
	lease := unpack[ResourceLease](t, f.want(http.StatusCreated, "POST", "/projects/"+fixtureQA+"/resources/leases", token, "", map[string]string{
		"node_id": "resource-fixture", "idempotency_key": "clock-fixture",
	}))
	if want := start.Add(f.config.LeaseTTL); !lease.ExpiresAt.Equal(want) {
		t.Fatalf("lease expires at %s, want %s", lease.ExpiresAt, want)
	}

	elapsed.Store(int64(f.config.LeaseTTL))
	// The metrics endpoint does not run the request-time sweep.
	readMetrics := func() bool {
		recorder := httptest.NewRecorder()
		g.MetricsHandler().ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/metrics", nil))
		return strings.Contains(recorder.Body.String(), "\ncorgi_gateway_lease_expired_total{kind=\"resource\"} 1\n")
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for !readMetrics() {
		select {
		case <-ticker.C:
		case <-timeout.C:
			t.Fatal("background sweep did not expire the resource lease after advancing the clock")
		}
	}
}

func TestPostgresMetricsAdminReadCancellation(t *testing.T) {
	f := newPostgresFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	g, err := OpenWithMetrics(ctx, f.config, AdminConfig{})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	g.stop()
	g.background.Wait()

	var tableOID int
	if err := g.db.QueryRowContext(ctx, `SELECT 'gateway_tasks'::regclass::oid`).Scan(&tableOID); err != nil {
		t.Fatal(err)
	}
	lock, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()
	if _, err := lock.ExecContext(ctx, `LOCK TABLE gateway_tasks IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	read := func(requestContext context.Context) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "/v1/admin/statistics", nil).WithContext(requestContext)
		r.Header.Set("Authorization", "Bearer "+testAdmin)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		return w
	}
	waitForBlockedRead := func(t *testing.T) int {
		t.Helper()
		for {
			var pid int
			if err := g.db.QueryRowContext(ctx, `SELECT COALESCE(min(pid), 0) FROM pg_locks
				WHERE relation=$1 AND NOT granted`, tableOID).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			if pid != 0 {
				return pid
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	blockedRead := func(t *testing.T, interrupt func(pid int, cancelRequest context.CancelFunc)) *httptest.ResponseRecorder {
		t.Helper()
		requestContext, cancelRequest := context.WithCancel(ctx)
		defer cancelRequest()
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- read(requestContext) }()
		interrupt(waitForBlockedRead(t), cancelRequest)
		select {
		case response := <-done:
			return response
		case <-ctx.Done():
			t.Fatal("Gateway did not finish the interrupted request")
			return nil
		}
	}
	t.Run("canceled before database checkout", func(t *testing.T) {
		requestContext, cancelRequest := context.WithCancel(ctx)
		cancelRequest()
		if read(requestContext).Body.Len() != 0 {
			t.Error("canceled request wrote an HTTP error body")
		}
	})
	t.Run("caller disconnect", func(t *testing.T) {
		response := blockedRead(t, func(_ int, cancelRequest context.CancelFunc) { cancelRequest() })
		if response.Body.Len() != 0 {
			t.Error("canceled request wrote an HTTP error body")
		}
	})
	t.Run("database cancels query for active caller", func(t *testing.T) {
		response := blockedRead(t, func(pid int, _ context.CancelFunc) {
			var canceled bool
			if err := g.db.QueryRowContext(ctx, `SELECT pg_cancel_backend($1)`, pid).Scan(&canceled); err != nil || !canceled {
				t.Fatalf("cancel the blocked PostgreSQL statement: %t (%v)", canceled, err)
			}
		})
		if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), `"code":"internal_error"`) {
			t.Errorf("database failure returned status %d", response.Code)
		}
	})
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	if response := read(ctx); response.Code != http.StatusOK {
		t.Errorf("retry after releasing the lock returned status %d", response.Code)
	}
	var metrics metricText
	g.metrics.writeProcessMetrics(&metrics)
	for _, sample := range []string{
		`corgi_gateway_http_requests_total{route="GET /v1/admin/statistics",status_class="2xx"} 1`,
		`corgi_gateway_http_requests_total{route="GET /v1/admin/statistics",status_class="5xx"} 1`,
		`corgi_gateway_http_request_duration_seconds_count{route="GET /v1/admin/statistics"} 2`,
	} {
		if !strings.Contains(metrics.String(), "\n"+sample+"\n") {
			t.Errorf("metrics omitted %s", sample)
		}
	}
}

func TestPostgresMetricsCommittedLeasesAndBacklog(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 30 * time.Second
	exporterScope := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
	admin := resourceNodeAdmin("task-fixture")
	admin.Identity = func(r *http.Request) (AdminIdentity, error) {
		if r.Header.Get("X-EA3-Actor") != "exporter" {
			return testAdminIdentity(r)
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "fixture-exporter"}, Assignments: []RoleAssignment{
			{Role: workbenchAudit, Scope: Scope{WorkspaceID: exporterScope.WorkspaceID}, Permissions: []string{PermissionAuditExport}},
		}}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	g, err := OpenWithMetrics(ctx, f.config, admin)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	snapshot := consumerFixtureSnapshot(testAgent, "work", 1)
	f.app = g
	mux := http.NewServeMux()
	mux.Handle("/v1/", g.Handler())
	mux.Handle("/monitor", g.MetricsHandler())
	server := httptest.NewServer(mux)
	defer server.Close()
	f.base = server.URL

	policy := basicPolicy()
	policy.MaxConcurrency, policy.ModelRequestBudget = 2, 2
	f.project("alpha", policy, policy, fixtureQA)
	seedConsumerModel(t, g.db, "alpha", ProviderModelRef{ProviderID: snapshot.ProviderID, ModelID: snapshot.ModelID})
	f.addConsumerAgent(snapshot)
	seedConsumerAgent(t, g.db, exporterScope, testAgent)
	key := f.key("alpha", fixtureQA)
	token := key.Token
	projects := NodeProject{WorkspaceID: "alpha", ProjectID: fixtureQA}
	node := stNodeWithReady(f, "task-fixture", routeGateway, []string{"assist"}, projects)
	ea3Readiness(f, "task-fixture", node, []string{"assist"})
	stNodeWithReady(f, "resource-fixture", routeGateway, nil, projects)
	task := f.seedTask(token, snapshot, "synthetic-key")
	active := f.claim(http.StatusOK, "task-fixture", node, "claim-fixture")
	f.claim(http.StatusOK, "task-fixture", node, "claim-fixture")
	resource := unpack[ResourceLease](t, f.want(http.StatusCreated, "POST", "/projects/"+fixtureQA+"/resources/leases", token, "", map[string]string{
		"node_id": "resource-fixture", "idempotency_key": "lease-fixture",
	}))
	f.want(200, "GET", "/projects/"+fixtureQA+"/resources/leases/"+resource.ID, token, "", nil)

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
		for _, private := range []string{task, active.AttemptID, token, node, resource.UserID, "fixture-exporter", "synthetic-export-event"} {
			if strings.Contains(body, private) {
				t.Error("metrics disclosed fixture data")
			}
		}
		return body
	}
	readMetrics(
		`corgi_gateway_lease_issued_total{kind="task"} 1`,
		`corgi_gateway_lease_issued_total{kind="resource"} 1`,
		`corgi_gateway_http_requests_total{route="POST /v1/nodes/{node_id}/claim",status_class="2xx"} 2`,
		`corgi_gateway_event_sample_available 1`,
		`corgi_gateway_push_pending 0`,
		`corgi_gateway_reconciliation_pending 0`,
		`corgi_gateway_export_backlog_available 1`,
		`corgi_gateway_export_backlog_events 0`,
	)
	ea3Exec(t, g.db, `UPDATE gateway_tasks SET reconciliation_pending=true WHERE id=$1`, task)
	readMetrics("corgi_gateway_reconciliation_pending 1")
	ea3Exec(t, g.db, `UPDATE gateway_tasks SET reconciliation_pending=false WHERE id=$1`, task)
	readMetrics("corgi_gateway_reconciliation_pending 0")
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
	readMetrics(`corgi_gateway_lease_expired_total{kind="task"} 1`, `corgi_gateway_lease_expired_total{kind="resource"} 1`)
	var attributed int
	err = g.db.QueryRowContext(ctx, `SELECT count(*) FROM gateway_audit
		WHERE action IN ('task.stop','resource.stop') AND actor_kind='system' AND actor_id='gateway'
		AND decision_policy_version>0 AND (action='resource.stop' OR lease_version=$1)`, active.LeaseVersion).Scan(&attributed)
	if err != nil || attributed != 2 {
		t.Fatalf("expected two attributed expiry events, got %d (%v)", attributed, err)
	}

	const exports = "/admin/audit/exports"
	const action = "fixture.seed"
	at := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	ea3Exec(t, g.db, `INSERT INTO gateway_audit
		(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version,audit_retained,export_retained)
		VALUES ($1,$2,'ok','`+fixtureQA+`','alpha','','synthetic-export-event','','','',1,false,true),
		       ($1,$2,'ok','`+fixtureQA+`','alpha','','second-event','','','',1,true,true),
		       ($1,$2,'ok','`+fixtureQA+`','beta','','other-workspace','','','',1,true,true),
		       ($1,$2,'ok','`+fixtureOps+`','alpha','','other-project','','','',1,true,true),
		       ($1,$2,'ok','`+fixtureQA+`','alpha','','export-purged','','','',1,true,false),
		       ($1,'different.action','ok','`+fixtureQA+`','alpha','','other-action','','','',1,true,true)`, at, action)
	create := func(filters eventFilters) auditCheckpoint {
		return unpack[auditCheckpoint](t, ea3Scoped(t, f, 201, "POST", exports, "exporter",
			map[string]any{"scope": exporterScope, "query": filters}))
	}
	checkpoint := create(eventFilters{Action: action, From: &at})
	other := create(eventFilters{Action: action, TaskID: "second-event"})
	path := exports + "/" + checkpoint.ID
	page := unpack[auditDelivery](t, ea3Scoped(t, f, 200, "GET", path+"?limit=1", "exporter", nil))
	if len(page.Events) != 1 {
		t.Fatalf("expected one event in the first delivery, got %d", len(page.Events))
	}
	body := readMetrics(`corgi_gateway_export_backlog_available 1`, `corgi_gateway_export_backlog_events 3`)
	if strings.Contains(body, checkpoint.ID) || strings.Contains(body, other.ID) {
		t.Error("metrics disclosed an export checkpoint ID")
	}
	ea3Scoped(t, f, 200, "POST", path+"/ack", "exporter", map[string]string{"cursor": page.DeliveryCursor})
	readMetrics(`corgi_gateway_export_backlog_events 2`)
	f.want(200, "POST", "/admin/retention/purge", testAdmin, "", map[string]any{
		"scope": exporterScope, "export_before": at.Add(time.Second),
	})
	ea3Scoped(t, f, 410, "GET", path, "exporter", nil)
	ea3Exec(t, g.db, `INSERT INTO gateway_audit
		(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version)
		VALUES ($1,$2,'ok','`+fixtureQA+`','alpha','','second-event','','','',1)`, at.Add(time.Minute), action)
	readMetrics(`corgi_gateway_export_backlog_events 0`)
}

func TestMeasuredProtocolRoutes(t *testing.T) {
	g := &Gateway{mux: http.NewServeMux(), metrics: newGatewayMetrics()}
	g.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		r.Pattern = r.URL.RequestURI() // Simulate a nested SDK router.
		w.(http.Flusher).Flush()
	})
	for _, path := range []string{"/v1/projects/" + fixtureQA + "/agents/private-alias/http/tasks/private-task", "/v1/projects/" + fixtureQA + "/agents/private-alias/a2a", "/v1/projects/" + fixtureQA + "/mcp", "/v1/projects/" + fixtureQA + "/agents"} {
		r := httptest.NewRequest("PRIVATE", path+"?token=private-token", nil)
		r.Pattern = "private-parent"
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if !w.Flushed {
			t.Fatal("SSE flush lost")
		}
	}
	g.metrics.observeRateLimit("example-project")
	var out metricText
	g.metrics.writeProcessMetrics(&out)
	if strings.Contains(strings.ToLower(out.String()), "private") || len(g.metrics.routes) != 3 {
		t.Fatal("unbounded metric label")
	}
	for route, n := range map[string]uint64{"/v1/projects/{project}/agents/{alias}/": 2, "/v1/projects/{project}/mcp": 1, "/v1/projects/{project}/agents": 1} {
		if values := g.metrics.routes[route]; values == nil || values.statuses[1] != n {
			t.Errorf("wrong count for %s", route)
		}
	}
}

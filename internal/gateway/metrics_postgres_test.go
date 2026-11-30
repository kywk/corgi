package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPostgresMetricsCommittedLeasesAndBacklog(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 30 * time.Second
	exporterScope := Scope{ProjectID: "alpha", WorkspaceID: "qa"}
	admin := AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		if r.Header.Get("X-EA3-Actor") != "exporter" {
			return AdminIdentity{}, nil
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "fixture-exporter"}, Grants: []Grant{
			{Role: RoleAuditor, Scope: exporterScope, Permissions: []string{PermissionAuditExport}},
		}}, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	g, err := OpenWithMetrics(ctx, f.config, admin)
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
		for _, private := range []string{task, active.AttemptID, token, node, "alice", "fixture-exporter", "synthetic-export-event"} {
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
		`corgi_gateway_export_backlog_events 0`,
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
	readMetrics(`corgi_gateway_lease_expired_total{kind="task"} 1`, `corgi_gateway_lease_expired_total{kind="resource"} 1`)
	var attributed int
	err = g.db.QueryRowContext(ctx, `SELECT count(*) FROM gateway_audit
		WHERE action IN ('task.stop','resource.stop') AND actor_kind='system' AND actor_id='gateway'
		AND decision_policy_version>0 AND (action='resource.stop' OR lease_version=$1)`, active.LeaseVersion).Scan(&attributed)
	if err != nil || attributed != 2 {
		t.Fatalf("expected two attributed expiry events, got %d (%v)", attributed, err)
	}

	const exports = "/admin/audit/exports"
	const action = "legacy.seed"
	at := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	ea3Exec(t, g.db, `INSERT INTO gateway_audit
		(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version,audit_retained,export_retained)
		VALUES ($1,$2,'ok','alpha','qa','','synthetic-export-event','','','',1,false,true),
		       ($1,$2,'ok','alpha','qa','','second-event','','','',1,true,true),
		       ($1,$2,'ok','alpha','ops','','other-workspace','','','',1,true,true),
		       ($1,$2,'ok','beta','qa','','other-project','','','',1,true,true),
		       ($1,$2,'ok','alpha','qa','','export-purged','','','',1,true,false),
		       ($1,'different.action','ok','alpha','qa','','other-action','','','',1,true,true)`, at, action)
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
		VALUES ($1,$2,'ok','alpha','qa','','second-event','','','',1)`, at.Add(time.Minute), action)
	readMetrics(`corgi_gateway_export_backlog_events 0`)
}

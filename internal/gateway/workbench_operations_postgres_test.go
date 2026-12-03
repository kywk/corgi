package gateway

import (
	"bytes"
	"net/http"
	"net/url"
	"sync/atomic"
	"testing"
	"time"
)

func TestPostgresPW08LedgerProjection(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy("qa")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	f.node("statistics-node", "managed", "alpha")
	admin := f.key("alpha", RoleProjectAdmin).Token
	db := adminTaskFixtureDB(t, f)
	at := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	for _, task := range []Task{
		{ID: "billed", ProjectID: "alpha", CreatedAt: at, Status: "succeeded"},
		{ID: "other-tenant", ProjectID: "beta", CreatedAt: at, Status: "succeeded"},
	} {
		seedAdminTask(t, db, task, "", 0)
	}
	attempt := seedStatisticsAttempt(t, db, "billed", 1, at, routeGateway)
	ea3Exec(t, db, `INSERT INTO gateway_workbench_workspaces (id) VALUES ('alpha-team'),('beta-team');
		INSERT INTO gateway_workbench_projects (id,workspace_id) VALUES ('alpha-qa','alpha-team'),('beta-qa','beta-team');
		INSERT INTO gateway_workbench_scope_mappings
			(legacy_project_id,legacy_workspace_id,workspace_id,project_id,source,confirmed_by)
			VALUES ('alpha','qa','alpha-team','alpha-qa','fixture','test'),('beta','qa','beta-team','beta-qa','fixture','test');`)
	ea3Exec(t, db, `INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at)
		VALUES ('billed',9,'TWD',$1),('other-tenant',99,'USD',$1)`, at)
	ea3Exec(t, db, `INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status) VALUES
		($1,'released',''::bytea,'failed'),($1,'pending',''::bytea,'unknown'),
		($1,'settled',''::bytea,'succeeded'),($1,'legacy',''::bytea,'succeeded')`, attempt)
	ea3Exec(t, db, `INSERT INTO gateway_model_ledger
		(attempt_id,request_id,route_attempt,route_key,project_id,model_id,model_version,model_route,reserved_at,
		period_start,period_end,currency,price_snapshot,reserved_cost_micros,state,outcome,reason_code,input_tokens,
		output_tokens,estimated_cost_micros) VALUES
		($1,'released',1,'primary','alpha','assist',1,'gateway',$2,$2,$3,'TWD','{"version":1}',40,'released','not_sent','not_sent',NULL,NULL,NULL),
		($1,'pending',1,'primary','alpha','assist',1,'gateway',$2,$2,$3,'USD','{"version":2}',70,'pending','unknown','outcome_unknown',NULL,NULL,NULL),
		($1,'settled',1,'primary','alpha','assist',1,'gateway',$2,$2,$3,'USD',
			'{"version":2,"input_micros_per_token":"3","output_micros_per_token":"8"}',70,'settled','succeeded','estimated',2,1,14)`,
		attempt, at, at.Add(time.Hour))

	q := url.Values{"from": {at.Format(time.RFC3339)}, "before": {at.Add(time.Hour).Format(time.RFC3339)}}
	read := func(token, filters string) costPage {
		t.Helper()
		return unpack[costPage](t, f.want(200, "GET", "/admin/costs?"+q.Encode()+filters, token, "", nil))
	}
	page := read(admin, "&limit=1")
	if len(page.Entries) != 1 || page.NextOffset == nil || len(page.Totals) != 3 || len(page.ByPriceVersion) != 2 {
		t.Fatalf("incorrect currency or price totals across pages: %+v", page)
	}
	price := page.ByPriceVersion[1]
	if price.PriceVersion != 2 || price.Currency == nil || *price.Currency != "USD" || price.EntryCount != 2 || price.Unresolved != 1 {
		t.Fatalf("incorrect price group: %+v", price)
	}
	ea5Value(t, price.EstimatedCost, "14")
	ea5Value(t, price.Hold, "70")
	stats := unpack[adminStatistics](t, f.want(200, "GET", "/admin/statistics?workbench_project_id=alpha-qa&"+q.Encode(), testAdmin, "", nil))
	if len(stats.ByPriceVersion.Current) != 2 || len(stats.ByPriceVersion.Previous) != 0 ||
		stats.ByPriceVersion.Current[1].EntryCount != price.EntryCount || stats.Current.Tasks.TaskCount != 1 {
		t.Fatalf("statistics and ledger price groups disagree: %+v", stats)
	}
	second := read(testAdmin, "&workbench_project_id=alpha-qa&attempt_id="+attempt)
	if len(second.Entries) != 5 || len(second.Totals) != 3 {
		t.Fatalf("receipt and fee drill-down was not scoped to one attempt: %+v", second)
	}
	fee := read(admin, "&source=task_fee&attempt_id="+attempt)
	if len(fee.Entries) != 1 || fee.Entries[0].TaskID != "billed" || fee.Entries[0].AttemptID != attempt {
		t.Fatalf("success fee association: %+v", fee.Entries)
	}
	ea5Value(t, fee.Entries[0].TaskFee, "9")
	settled := read(admin, "&request_id=settled&route_attempt=1&route_key=primary&price_version=2")
	if len(settled.Entries) != 1 || settled.Entries[0].AttemptID != attempt {
		t.Fatalf("receipt identity filter: %+v", settled.Entries)
	}
	ea5Value(t, settled.Entries[0].InputRate, "3")
	ea5Value(t, settled.Entries[0].OutputRate, "8")
	legacy := read(admin, "&currency=unknown")
	if len(legacy.Entries) != 1 || legacy.Entries[0].PriceVersion != nil || legacy.Entries[0].EstimatedCost != nil {
		t.Fatalf("historical unknown amount or duplicate ledger row: %+v", legacy.Entries)
	}
	diagnostic := unpack[taskDiagnostic](t, f.want(200, "GET", "/admin/tasks/billed/diagnostics", admin, "", nil))
	if diagnostic.TaskFee == nil || diagnostic.TaskFee.AttemptID == nil || *diagnostic.TaskFee.AttemptID != attempt ||
		len(diagnostic.Attempts) != 1 || diagnostic.Attempts[0].Snapshot != nil || !diagnostic.Attempts[0].PendingReconciliation {
		t.Fatalf("legacy attempt and success fee projection: %+v", diagnostic)
	}
	f.want(404, "GET", "/admin/tasks/other-tenant/diagnostics", admin, "", nil)
	f.want(404, "GET", "/admin/costs?project_id=beta&workspace_id=qa", admin, "", nil)
	f.want(403, "GET", "/admin/costs", "", "", nil) // fixture supplies a verified host session
	f.want(401, "GET", "/admin/costs", "invalid-test-token", "", nil)
	node := f.want(200, "GET", "/admin/nodes/availability?project_id=alpha&workspace_id=qa", admin, "", nil)
	if nodes := unpack[map[string][]operationsNode](t, node)["nodes"]; len(nodes) != 1 || nodes[0].ID != "statistics-node" ||
		bytes.Contains(node.body, []byte("project_ids")) {
		t.Fatalf("node availability scope or projection: %s", node.body)
	}
	f.want(404, "GET", "/admin/nodes/availability?project_id=beta&workspace_id=qa", admin, "", nil)
}

func TestPostgresPW08DispatchAttempts(t *testing.T) {
	f := postgresFixture(t)
	db := adminTaskFixtureDB(t, f)
	policy := basicPolicy("qa")
	f.project("alpha", policy, policy)
	f.node("statistics-node", "managed", "alpha")
	at := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	seedAdminTask(t, db, Task{ID: "fallback", ProjectID: "alpha", CreatedAt: at, Status: "succeeded"}, "backup-binding", 1)
	first := seedStatisticsAttempt(t, db, "fallback", 1, at, routeGateway)
	second := seedStatisticsAttempt(t, db, "fallback", 2, at.Add(time.Second), routeGateway)
	ea3Exec(t, db, `INSERT INTO gateway_workbench_workspaces (id) VALUES ('team');
		INSERT INTO gateway_workbench_projects (id,workspace_id) VALUES ('project','team');
		INSERT INTO gateway_workbench_scope_mappings
			(legacy_project_id,legacy_workspace_id,workspace_id,project_id,source,confirmed_by)
			VALUES ('alpha','qa','team','project','fixture','test');
		UPDATE gateway_tasks SET agent_id='backup',agent_snapshot='{"agent_id":"backup","agent_revision":3,"model_id":"backup-binding"}'
			WHERE id='fallback';
		INSERT INTO gateway_workbench_dispatches
			(task_id,workspace_id,project_id,target_type,target_id,publication_revision,strategy,candidate_ids,candidate_index,
			provider_id,provider_model_id,model_version,initial_snapshot,skipped)
			VALUES ('fallback','team','project','group','summarizers',4,'ordered',ARRAY['primary','backup'],1,
			'boreal','backup-model',1,'{"agent_snapshot":{"agent_id":"primary","agent_revision":1,"model_id":"primary-binding","harness":"pw08-private"}}',
			'[]');`)
	ea3Exec(t, db, `INSERT INTO gateway_workbench_dispatch_attempts
		(attempt_id,task_id,candidate_index,provider_id,provider_model_id,model_version,agent_snapshot,outcome,reason_code) VALUES
		($1,'fallback',0,'atlas','primary-model',1,'{"agent_id":"primary","agent_revision":1,"model_id":"primary-binding","harness":"pw08-private"}',
			'not_sent','provider_connect_failed'),
		($2,'fallback',1,'boreal','backup-model',1,'{"agent_id":"backup","agent_revision":3,"model_id":"backup-binding"}',
			'succeeded','')`, first, second)
	ea3Exec(t, db, `INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at) VALUES ('fallback',9,'TWD',$1)`, at)
	ea3Exec(t, db, `INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status)
		VALUES ($1,'first-receipt',''::bytea,'failed')`, first)

	const path = "/admin/tasks/fallback"
	wire := f.want(200, "GET", path+"/diagnostics?workbench_project_id=project", testAdmin, "", nil)
	d := unpack[taskDiagnostic](t, wire)
	if d.Task.Target == nil || *d.Task.Target != (operationsTarget{Type: "group", ID: "summarizers"}) ||
		d.Task.EffectiveAgentID == nil || *d.Task.EffectiveAgentID != "backup" || d.Dispatch == nil ||
		len(d.Dispatch.CandidateAgentIDs) != 2 || len(d.Attempts) != 2 || d.Config.AgentRevision != 1 {
		t.Fatalf("group route projection: %s", wire.body)
	}
	prior := d.Attempts[1]
	if prior.ID != first || prior.AgentID == nil || *prior.AgentID != "primary" || prior.ProviderID == nil || *prior.ProviderID != "atlas" ||
		prior.ModelID == nil || *prior.ModelID != "primary-model" || prior.Outcome == nil || *prior.Outcome != "not_sent" ||
		prior.Snapshot == nil || prior.Snapshot.AgentRevision == nil || *prior.Snapshot.AgentRevision != 1 ||
		bytes.Contains(wire.body, []byte("pw08-private")) {
		t.Fatalf("first lease snapshot was overwritten or exposed content: %s", wire.body)
	}
	submitted := unpack[taskAgentConfiguration](t, f.want(200, "GET", path+"/agent-configuration", testAdmin, "", nil))
	if submitted.AgentID != "primary" || submitted.Snapshot == nil || submitted.Snapshot.AgentRevision != 1 {
		t.Fatalf("configuration should retain the first admitted snapshot: %+v", submitted)
	}
	window := url.Values{"from": {at.Format(time.RFC3339)}, "before": {at.Add(time.Hour).Format(time.RFC3339)}}
	cost := func(agent string) costPage {
		t.Helper()
		p := "/admin/costs?target_type=group&target_id=summarizers&effective_agent_id=" + agent + "&" + window.Encode()
		return unpack[costPage](t, f.want(200, "GET", p, testAdmin, "", nil))
	}
	if hits := cost("primary").Entries; len(hits) != 1 || hits[0].AttemptID != first || hits[0].RequestID != "first-receipt" {
		t.Fatalf("first attempt receipt attribution: %+v", hits)
	}
	if hits := cost("backup").Entries; len(hits) != 1 || hits[0].AttemptID != second || hits[0].Source != "task_fee" {
		t.Fatalf("successful fee must be attributable to the winning lease: %+v", hits)
	}
	window.Set("workbench_project_id", "project")
	window.Set("target_type", "group")
	window.Set("target_id", "summarizers")
	window.Set("agent_id", "primary")
	window.Set("effective_agent_id", "backup")
	window.Set("provider_id", "boreal")
	stats := unpack[adminStatistics](t, f.want(200, "GET", "/admin/statistics?"+window.Encode(), testAdmin, "", nil))
	if stats.Current.Tasks.TaskCount != 1 || len(stats.Current.Costs) != 1 || stats.Current.Costs[0].Source != "task_fee" ||
		len(stats.ByAgent) != 1 || stats.ByAgent[0].AgentID == nil || *stats.ByAgent[0].AgentID != "primary" {
		t.Fatalf("statistics did not preserve the submitted Agent and the successful attempt: %+v", stats)
	}
	drilldown := f.want(200, "GET", "/admin/tasks?view=statistics&"+window.Encode(), testAdmin, "", nil)
	wantAdminTaskIDs(t, unpack[adminTaskPage](t, drilldown).Tasks, "fallback")
}

func TestPostgresPW08AuditSnapshot(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy("qa")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	db := adminTaskFixtureDB(t, f)
	at := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	event := func(project, task string) {
		t.Helper()
		ea3Exec(t, db, `INSERT INTO gateway_audit
			(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version)
			VALUES ($1,'fixture.snapshot','ok',$2,'qa','',$3,'','','',1)`, at, project, task)
	}
	event("alpha", "first")
	event("beta", "other-scope")
	event("alpha", "second")
	var revoked atomic.Bool
	f, _ = ea3OpenScoped(t, f, func(r *http.Request) (AdminIdentity, error) {
		name := r.Header.Get("X-EA3-Actor")
		grant := Grant{Role: RoleAuditor, Scope: Scope{ProjectID: "alpha", WorkspaceID: "qa"}}
		if name == "exporter" && !revoked.Load() {
			grant.Permissions = []string{PermissionAuditExport}
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: name}, Grants: []Grant{grant}}, nil
	})
	const exports = "/admin/audit/exports"
	body := map[string]any{"scope": Scope{ProjectID: "alpha", WorkspaceID: "qa"},
		"query": eventFilters{Action: "fixture.snapshot"}, "snapshot": true}
	ea3Scoped(t, f, 403, "POST", exports, "reader", body)
	checkpoint := unpack[auditCheckpoint](t, ea3Scoped(t, f, 201, "POST", exports, "exporter", body))
	if !checkpoint.Snapshot {
		t.Fatalf("snapshot checkpoint was not recorded: %+v", checkpoint)
	}
	event("alpha", "inserted-later-with-same-time")
	path := exports + "/" + checkpoint.ID
	read := func(suffix string) wireResponse {
		t.Helper()
		return ea3Scoped(t, f, 200, "GET", path+suffix, "exporter", nil)
	}
	first := read("?limit=1&cursor=" + checkpoint.Cursor)
	page := unpack[auditDelivery](t, first)
	if len(page.Events) != 1 || page.Events[0].TaskID != "first" || page.DeliveryCursor == "" {
		t.Fatalf("incorrect first page: %s", first.body)
	}
	ack := map[string]string{"cursor": page.DeliveryCursor}
	revoked.Store(true)
	ea3Scoped(t, f, 403, "GET", path, "exporter", nil)
	ea3Scoped(t, f, 403, "POST", path+"/ack", "exporter", ack)
	revoked.Store(false)
	if resumed := read("?limit=200"); !bytes.Equal(resumed.body, first.body) {
		t.Fatalf("the delivered snapshot page changed after permission restored: %s", resumed.body)
	}
	ea3Scoped(t, f, 200, "POST", path+"/ack", "exporter", ack)
	ea3Scoped(t, f, 200, "POST", path+"/ack", "exporter", ack)
	second := unpack[auditDelivery](t, read(""))
	if len(second.Events) != 1 || second.Events[0].TaskID != "second" {
		t.Fatalf("snapshot included another range or post-checkpoint event: %+v", second)
	}
	ea3Scoped(t, f, 200, "POST", path+"/ack", "exporter", map[string]string{"cursor": second.DeliveryCursor})
	finished := unpack[auditDelivery](t, read(""))
	if len(finished.Events) != 0 || finished.DeliveryCursor != "" {
		t.Fatalf("snapshot did not end: %+v", finished)
	}
	f.want(200, "POST", "/admin/retention/purge", testAdmin, "", map[string]any{
		"scope": Scope{ProjectID: "alpha"}, "export_before": at.Add(time.Hour),
	})
	if afterPurge := unpack[auditDelivery](t, read("")); len(afterPurge.Events) != 0 || afterPurge.DeliveryCursor != "" {
		t.Fatalf("retention changed the completed snapshot: %+v", afterPurge)
	}
}

func TestPostgresPW08WorkflowLinks(t *testing.T) {
	f, _, consumer, _ := ea7Fixtures(t)
	first := unpack[workflowRun](t, f.want(201, "POST", "/workflow-runs", consumer, "alice", ea7StartBody("pw08-first", "qa")))
	second := unpack[workflowRun](t, f.want(201, "POST", "/workflow-runs", consumer, "alice", ea7StartBody("pw08-second", "qa")))
	f.want(201, "POST", "/workflow-runs", consumer, "alice", ea7StartBody("pw08-hidden", "ops"))
	type page struct {
		Runs       []workflowRun `json:"runs"`
		NextCursor string        `json:"next_cursor"`
	}
	const path = "/admin/workflow-runs"
	wire := ea7Admin(f, 200, "GET", path+"?limit=1", "operator", nil)
	p1 := unpack[page](t, wire)
	if len(p1.Runs) != 1 || p1.Runs[0].ID != second.ID || p1.NextCursor == "" {
		t.Fatalf("invalid workflow page: %s", wire.body)
	}
	p2 := unpack[page](t, ea7Admin(f, 200, "GET", path+"?limit=1&cursor="+url.QueryEscape(p1.NextCursor), "operator", nil))
	if len(p2.Runs) != 1 || p2.Runs[0].ID != first.ID || p2.NextCursor != "" {
		t.Fatalf("workflow cursor escaped the operator's scope: %+v", p2)
	}
	tasks := unpack[adminTask](t, ea7Admin(f, 200, "GET", "/admin/tasks/"+first.ParentTaskID, "operator", nil))
	if tasks.WorkflowRunID == nil || *tasks.WorkflowRunID != first.ID || tasks.WorkflowStep != nil {
		t.Fatalf("workflow parent task link: %+v", tasks)
	}
	related := unpack[page](t, ea7Admin(f, 200, "GET", path+"?task_id="+first.ParentTaskID, "operator", nil))
	if len(related.Runs) != 1 || related.Runs[0].ID != first.ID {
		t.Fatalf("workflow lookup by task: %+v", related)
	}
}

package gateway

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestAdminTaskQuery(t *testing.T) {
	for _, test := range []struct {
		query, status, keyword string
		limit                  int
		matchQueueReason       bool
	}{
		{query: "workspace_id=alpha&project_id=" + fixtureQA},
		{query: "limit=200&status=queued&q=%20CAPACITY%20", status: "queued", keyword: "capacity", limit: 200, matchQueueReason: true},
		{query: "status=waiting_auth", status: "waiting_auth", limit: 50},
		{query: "status=rejected", status: "rejected", limit: 50},
		{query: "status=failed&q=CAPACITY", status: "failed", keyword: "capacity", limit: 50},
		{query: "q=%EF%BB%BFWork%E2%80%83", keyword: "work", limit: 50},
		{query: "q=%C4%B0", keyword: "i\u0307", limit: 50},
		{query: "q=%25_%5C", keyword: `%_\`, limit: 50},
	} {
		t.Run(test.query, func(t *testing.T) {
			query, err := url.ParseQuery(test.query)
			if err != nil {
				t.Fatal(err)
			}
			got, err := parseAdminTaskQuery(query)
			if err != nil || got.limit != test.limit || got.status != test.status || got.keyword != test.keyword ||
				got.canMatchQueueReason != test.matchQueueReason {
				t.Fatalf("got %+v (%v) for %s", got, err, test.query)
			}
		})
	}
	for _, raw := range []string{"limit=", "limit=0", "limit=201", "limit=abc", "status=unknown", "cursor=broken!", "q=%00"} {
		t.Run(raw, func(t *testing.T) {
			query, err := url.ParseQuery(raw)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := parseAdminTaskQuery(query); err == nil {
				t.Fatalf("accepted invalid query %s", raw)
			}
		})
	}
}

func TestAdminTaskCursor(t *testing.T) {
	task := Task{ID: "task-" + strings.Repeat("x", 123), CreatedAt: time.Date(2025, 1, 2, 3, 4, 5, 123456000, time.UTC)}
	opts, err := parseAdminTaskQuery(url.Values{"cursor": {encodeTaskCursor(task)}})
	if err != nil || opts.limit != 50 || opts.position == nil || opts.position.id != task.ID || !opts.position.createdAt.Equal(task.CreatedAt) {
		t.Fatalf("cursor did not round-trip: %+v (%v)", opts, err)
	}
	for _, token := range []string{
		encodeTaskCursor(Task{ID: "task/invalid", CreatedAt: task.CreatedAt}), strings.Repeat("A", 257),
	} {
		if _, err := decodeTaskCursor(token); err == nil {
			t.Fatalf("accepted invalid cursor %q", token)
		}
	}
}

func adminTaskFixtureDB(t *testing.T, f fixture) *sql.DB {
	t.Helper()
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func seedAdminTask(t *testing.T, db *sql.DB, task Task, model string, requests int64) {
	t.Helper()
	if task.Capability == "" {
		task.Capability = "work"
	}
	if task.WorkspaceID == "" {
		task.WorkspaceID = "qa"
	}
	_, err := db.Exec(`INSERT INTO gateway_tasks (id,project_id,workspace_id,user_id,capability,tools,model_id,model_requests,
		input,resume_input,background,policy_version,status,reason_code,result_ref,prior_result_ref,idempotency_key,request_hash,created_at,updated_at,key_lineage_id)
		VALUES ($1,$2,$3,'fixture-user',$4,ARRAY[]::text[],$5,$6,$7,$7,'private-context',1,$8,$9,$10,'private-prior',$1,$7,$11,$11,'fixture-lineage')`,
		task.ID, task.ProjectID, task.WorkspaceID, task.Capability, model, requests, []byte(`"private-input"`), task.Status, task.ReasonCode, task.ResultRef, task.CreatedAt)
	if err != nil {
		t.Fatal(err)
	}
}

func wantAdminTaskIDs(t *testing.T, tasks []adminTask, ids ...string) {
	t.Helper()
	got := make([]string, 0, len(tasks))
	for _, task := range tasks {
		got = append(got, task.ID)
	}
	if !slices.Equal(got, ids) {
		t.Fatalf("got tasks %v, want %v", got, ids)
	}
}

func TestPostgresAdminTaskPagination(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA)
	f.project("beta", policy, policy, fixtureQA)
	admin := f.workspaceAdmin("alpha")
	db := adminTaskFixtureDB(t, f)
	at := time.Date(2025, 1, 2, 3, 4, 5, 123456000, time.UTC)
	for _, task := range []Task{
		{ID: "task-09", WorkspaceID: "alpha", ProjectID: fixtureQA, Status: "succeeded", CreatedAt: at.Add(time.Second)},
		{ID: "task-10", WorkspaceID: "alpha", ProjectID: fixtureQA, Status: "queued", CreatedAt: at},
		{ID: "task-11", WorkspaceID: "beta", ProjectID: fixtureQA, Status: "failed", ReasonCode: "execution_failed", CreatedAt: at},
		{ID: "task-12", WorkspaceID: "alpha", ProjectID: fixtureQA, Status: "cancelled", ReasonCode: "cancelled", CreatedAt: at},
		{ID: "task-13", WorkspaceID: "alpha", ProjectID: fixtureQA, Status: "succeeded", ResultRef: "private-result", CreatedAt: at.Add(-time.Second)},
	} {
		seedAdminTask(t, db, task, "", 0)
	}
	read := func(query, token string) adminTaskPage {
		return unpack[adminTaskPage](t, f.want(200, "GET", "/admin/tasks?"+query, token, "", nil))
	}
	first := read("limit=2", testAdmin)
	wantAdminTaskIDs(t, first.Tasks, "task-09", "task-10")
	if first.NextCursor == "" {
		t.Fatal("first page did not return a cursor")
	}
	seedAdminTask(t, db, Task{ID: "task-00", WorkspaceID: "beta", ProjectID: fixtureQA, Status: "succeeded", CreatedAt: at.Add(2 * time.Second)}, "", 0)
	second := read("limit=2&cursor="+url.QueryEscape(first.NextCursor), testAdmin)
	wantAdminTaskIDs(t, second.Tasks, "task-11", "task-12")
	if second.NextCursor == "" {
		t.Fatal("second page did not return a cursor")
	}
	last := read("limit=2&cursor="+url.QueryEscape(second.NextCursor), testAdmin)
	wantAdminTaskIDs(t, last.Tasks, "task-13")
	if last.NextCursor != "" || last.Tasks[0].ResultRef != "" {
		t.Fatalf("unexpected final page %+v", last)
	}

	const scoped = "status=succeeded&limit=1"
	filtered := read(scoped, admin)
	wantAdminTaskIDs(t, filtered.Tasks, "task-09")
	filteredLast := read(scoped+"&cursor="+url.QueryEscape(filtered.NextCursor), admin)
	wantAdminTaskIDs(t, filteredLast.Tasks, "task-13")
	if filteredLast.NextCursor != "" {
		t.Fatal("there is no next page after an exact-size final page")
	}

	scopedPage := f.want(200, "GET", "/admin/tasks?workspace_id=alpha&project_id="+fixtureQA, admin, "", nil)
	wantAdminTaskIDs(t, unpack[adminTaskPage](t, scopedPage).Tasks, "task-09", "task-10", "task-12", "task-13")
	if fields := unpack[map[string]json.RawMessage](t, scopedPage); len(fields) != 1 || fields["tasks"] == nil {
		t.Fatalf("unexpected unpaged envelope: %s", scopedPage.body)
	}
	detail := f.want(200, "GET", "/admin/tasks/task-13", admin, "", nil)
	if got := unpack[Task](t, detail); got.ID != "task-13" || got.Status != "succeeded" || got.UserID != "fixture-user" {
		t.Fatalf("wrong exact task: %+v", got)
	}
	for _, response := range []wireResponse{scopedPage, detail} {
		if strings.Contains(string(response.body), "private-") || strings.Contains(string(response.body), "result_ref") || strings.Contains(string(response.body), "workbench_scope") {
			t.Fatalf("Admin response exposed private task fields: %s", response.body)
		}
	}
	checkFault(t, f.want(404, "GET", "/admin/tasks/task-11", admin, "", nil), "not_found")
	checkFault(t, f.want(404, "GET", "/admin/tasks/task-13-other", admin, "", nil), "not_found")
	checkFault(t, f.want(404, "GET", "/admin/tasks?workspace_id=beta&project_id="+fixtureQA+"&limit=1", admin, "", nil), "not_found")
	checkFault(t, f.want(400, "GET", "/admin/tasks?limit=201", testAdmin, "", nil), "invalid_request")
	checkFault(t, f.want(400, "GET", "/admin/tasks?project_id="+fixtureQA, admin, "", nil), "invalid_request")
	checkFault(t, f.want(403, "GET", "/admin/tasks", testAdminPrefix+workbenchAudit+"|alpha", "", nil), "forbidden")
}

func TestPostgresPW09TaskListExecutionSummary(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA)
	f.project("beta", policy, policy, fixtureQA)
	admin := f.workspaceAdmin("alpha")
	stNodeWithReady(f, "statistics-node", routeGateway, nil, NodeProject{WorkspaceID: "alpha", ProjectID: fixtureQA})
	db := adminTaskFixtureDB(t, f)
	at := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	for i, task := range []struct{ id, workspace, status, model string }{
		{"fallback", "alpha", "succeeded", "backup-binding"},
		{"unclaimed", "alpha", "queued", "assist"},
		{"unreported", "alpha", "succeeded", "unreported-binding"},
		{"partial", "alpha", "succeeded", "assist"},
		{"other-scope", "beta", "succeeded", "assist"},
	} {
		seedAdminTask(t, db, Task{
			ID: task.id, WorkspaceID: task.workspace, ProjectID: fixtureQA, Status: task.status, CreatedAt: at.Add(-time.Duration(i) * time.Second),
		}, task.model, 0)
	}
	first := seedStatisticsAttempt(t, db, "fallback", 1, at.Add(time.Second), routeGateway)
	second := seedStatisticsAttempt(t, db, "fallback", 2, at.Add(10*time.Second), routeGateway)
	resumed := seedStatisticsAttempt(t, db, "fallback", 3, at.Add(time.Minute), routeGateway)
	unreported := seedStatisticsAttempt(t, db, "unreported", 1, nil, routeGateway)
	partial := seedStatisticsAttempt(t, db, "partial", 1, at, routeGateway)
	other := seedStatisticsAttempt(t, db, "other-scope", 1, at, routeGateway)
	ea3Exec(t, db, `UPDATE gateway_attempts SET reclaimed_at=claimed_at+CASE id
		WHEN $1 THEN interval '1800 milliseconds' WHEN $2 THEN interval '700 milliseconds'
		WHEN $3 THEN interval '500 milliseconds' ELSE interval '0' END
		WHERE id IN ($1,$2,$3,$4)`, first, second, resumed, partial)
	ea3Exec(t, db, `INSERT INTO gateway_dispatches
		(task_id,workspace_id,project_id,target_type,target_id,publication_revision,strategy,candidate_ids,candidate_index,
		 provider_id,provider_model_id,model_version,initial_snapshot) VALUES
		('fallback','alpha','`+fixtureQA+`','group','chain',1,'ordered',ARRAY['primary','backup'],1,
		 'boreal','backup-model',1,'{"agent_snapshot":{"agent_id":"primary","model_id":"primary-binding"}}'),
		('unclaimed','alpha','`+fixtureQA+`','agent','primary',1,'ordered',ARRAY['primary'],0,
		 'atlas','primary-model',1,'{"agent_snapshot":{"agent_id":"primary","model_id":"assist"}}')`)
	ea3Exec(t, db, `INSERT INTO gateway_dispatch_attempts
		(attempt_id,task_id,candidate_index,provider_id,provider_model_id,model_version,agent_snapshot,outcome) VALUES
		($1,'fallback',0,'atlas','primary-model',1,'{"agent_id":"primary","model_id":"primary-binding"}','not_sent'),
		($2,'fallback',1,'boreal','backup-model',1,'{"agent_id":"backup","model_id":"backup-binding"}','waiting_input'),
		($3,'fallback',1,'boreal','backup-model',1,'{"agent_id":"backup","model_id":"backup-binding"}','succeeded')`, first, second, resumed)
	ea3Exec(t, db, `INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status,response) VALUES
		($1,'shared-request',''::bytea,'failed',NULL),
		($2,'shared-request',''::bytea,'succeeded',NULL),
		($3,'shared-request',''::bytea,'succeeded',NULL),($3,'partial',''::bytea,'unknown',NULL),
		($4,'unreported-receipt',''::bytea,'succeeded','private-model-response'::bytea),
		($5,'zero',''::bytea,'succeeded',NULL),($6,'other-scope',''::bytea,'succeeded',NULL)`, first, second, resumed, unreported, partial, other)
	seedConsumerModel(t, db, "alpha", ProviderModelRef{ProviderID: "atlas", ModelID: "primary-model"})
	seedConsumerModel(t, db, "alpha", ProviderModelRef{ProviderID: "boreal", ModelID: "backup-model"})
	seedConsumerModel(t, db, "alpha", ProviderModelRef{ProviderID: "atlas", ModelID: "assist"})
	ea3Exec(t, db, `INSERT INTO gateway_model_ledger
		(attempt_id,request_id,route_attempt,route_key,workspace_id,project_id,provider_id,model_id,model_version,model_route,reserved_at,
		 period_start,period_end,state,outcome,reason_code,input_tokens,output_tokens) VALUES
		($1,'shared-request',1,'primary','alpha','`+fixtureQA+`','atlas','primary-model',1,'gateway',$6,$6,$7,'released','not_sent','provider_connect_failed',NULL,NULL),
		($2,'shared-request',1,'primary','alpha','`+fixtureQA+`','boreal','backup-model',1,'gateway',$6,$6,$7,'settled','succeeded','price_unavailable',5,2),
		($3,'shared-request',1,'primary','alpha','`+fixtureQA+`','boreal','backup-model',1,'gateway',$6,$6,$7,'released','not_sent','not_sent',NULL,NULL),
		($3,'shared-request',2,'fallback','alpha','`+fixtureQA+`','boreal','backup-model',1,'gateway',$6,$6,$7,'settled','succeeded','price_unavailable',5,0),
		($3,'partial',1,'primary','alpha','`+fixtureQA+`','boreal','backup-model',1,'gateway',$6,$6,$7,'pending','unknown','outcome_unknown',7,NULL),
		($4,'zero',1,'primary','alpha','`+fixtureQA+`','atlas','assist',1,'gateway',$6,$6,$7,'pending','succeeded','usage_unreported',NULL,0),
		($5,'other-scope',1,'primary','beta','`+fixtureQA+`','atlas','assist',1,'gateway',$6,$6,$7,'settled','succeeded','price_unavailable',900,90)`,
		first, second, resumed, partial, other, at, at.Add(time.Hour))

	checkSummary := func(task adminTask, want taskExecutionSummary) {
		t.Helper()
		if !reflect.DeepEqual(task.ExecutionSummary, &want) {
			got, _ := json.Marshal(task.ExecutionSummary)
			expected, _ := json.Marshal(want)
			t.Fatalf("%s execution summary = %s, want %s", task.ID, got, expected)
		}
	}
	page := unpack[adminTaskPage](t, f.want(200, "GET", "/admin/tasks?limit=2", admin, "", nil))
	wantAdminTaskIDs(t, page.Tasks, "fallback", "unclaimed")
	provider, model, input, output, duration := "boreal", "backup-model", "17", "2", int64(3000)
	expected := taskExecutionSummary{
		ProviderID: &provider, ModelID: &model, DurationMS: &duration, InputTokens: &input, OutputTokens: &output,
	}
	checkSummary(page.Tasks[0], expected)
	canonical := unpack[adminTaskPage](t, f.want(200, "GET",
		"/admin/tasks?workspace_id=alpha&project_id="+fixtureQA+"&limit=1", testAdmin, "", nil))
	wantAdminTaskIDs(t, canonical.Tasks, "fallback")
	checkSummary(canonical.Tasks[0], expected)
	if agent := page.Tasks[0].EffectiveAgentID; agent == nil || *agent != "backup" {
		t.Fatalf("expected the model to match the backup Agent, got %v", agent)
	}
	checkSummary(page.Tasks[1], taskExecutionSummary{})
	if page.NextCursor == "" {
		t.Fatal("missing task cursor")
	}
	wire := f.want(200, "GET", "/admin/tasks?limit=2&cursor="+url.QueryEscape(page.NextCursor), admin, "", nil)
	last := unpack[adminTaskPage](t, wire)
	wantAdminTaskIDs(t, last.Tasks, "unreported", "partial")
	unreportedModel, partialModel, zeroTokens, zeroMS := "unreported-binding", "assist", "0", int64(0)
	checkSummary(last.Tasks[0], taskExecutionSummary{ModelID: &unreportedModel})
	checkSummary(last.Tasks[1], taskExecutionSummary{ModelID: &partialModel, DurationMS: &zeroMS, OutputTokens: &zeroTokens})
	if last.NextCursor != "" || strings.Contains(string(wire.body), "private-model-response") {
		t.Fatalf("unexpected final page: %s", wire.body)
	}
	f.want(404, "GET", "/admin/tasks?workspace_id=beta&project_id="+fixtureQA+"&limit=1", admin, "", nil)
}

func TestPostgresAdminTaskSearch(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy()
	policy.ModelRequestBudget = 10
	policy.Capabilities = append(policy.Capabilities, "Review_Doc")
	f.project("alpha", policy, policy, fixtureQA)
	f.project("beta", policy, policy, fixtureQA)
	paused := policy
	paused.MaxConcurrency = 0
	f.project("paused", paused, paused, fixtureQA)
	db := adminTaskFixtureDB(t, f)
	at := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	for i := 0; i < defaultTaskPageLimit+5; i++ {
		seedAdminTask(t, db, Task{ID: fmt.Sprintf("task-new-%02d", i), WorkspaceID: "alpha", ProjectID: fixtureQA, Status: "queued", CreatedAt: at}, "", 0)
	}
	for _, id := range []string{"task-paused-1", "task-paused-2"} {
		seedAdminTask(t, db, Task{ID: id, WorkspaceID: "paused", ProjectID: fixtureQA, Status: "queued", CreatedAt: at.Add(-time.Second)}, "", 0)
	}
	read := func(query string) adminTaskPage {
		return unpack[adminTaskPage](t, f.want(200, "GET", "/admin/tasks?"+query, testAdmin, "", nil))
	}
	const reasonQuery = "status=queued&q=%20CONCURRENCY_EXHAUSTED%20&limit=1"
	first := read(reasonQuery)
	wantAdminTaskIDs(t, first.Tasks, "task-paused-1")
	if first.Tasks[0].ReasonCode != reasonProjectConcurrency || first.NextCursor == "" {
		t.Fatalf("live reason not applied before pagination: %+v", first)
	}
	last := read(reasonQuery + "&cursor=" + url.QueryEscape(first.NextCursor))
	wantAdminTaskIDs(t, last.Tasks, "task-paused-2")
	if last.NextCursor != "" {
		t.Fatalf("unexpected cursor on last matching task: %q", last.NextCursor)
	}

	seedAdminTask(t, db, Task{ID: "task-review", WorkspaceID: "beta", ProjectID: fixtureQA, Capability: "Review_Doc", Status: "failed",
		ReasonCode: "execution_failed", CreatedAt: at}, "", 0)
	for _, query := range []string{"q=REVIEW_DOC", "q=EXECUTION_FAIL&status=failed", "q=PR%4A_" + fixtureQA[4:] + "&workspace_id=beta&project_id=" + fixtureQA} {
		wantAdminTaskIDs(t, read(query).Tasks, "task-review")
	}
	for _, query := range []string{"q=%25", "q=review%25doc", "q=fixture-user", "q=private-input", "q=REVIEW_DOC&status=queued"} {
		if page := read(query); page.Tasks == nil || len(page.Tasks) != 0 || page.NextCursor != "" {
			t.Fatalf("expected a non-null empty page for %s, got %+v", query, page)
		}
	}

	stNodeWithReady(f, "statistics-node", routeGateway, nil, NodeProject{WorkspaceID: "beta", ProjectID: fixtureQA})
	attemptID := seedStatisticsAttempt(t, db, "task-review", 1, at, routeNone)
	match := read("q=STATISTICS-NODE&status=failed")
	wantAdminTaskIDs(t, match.Tasks, "task-review")
	if attempt := match.Tasks[0].Attempt; attempt == nil || attempt.ID != attemptID || attempt.LeaseVersion != 1 {
		t.Fatalf("attempt projection is incomplete: %+v", attempt)
	}
}

func adminWorkflowFixture(t *testing.T, scopes ...Scope) fixture {
	t.Helper()
	f := postgresFixture(t)
	db := f.app.db
	policy := basicPolicy()
	policy.ModelRequestBudget = 12
	projects := map[string][]string{}
	for _, scope := range scopes {
		projects[scope.WorkspaceID] = append(projects[scope.WorkspaceID], scope.ProjectID)
	}
	for workspace, ids := range projects {
		f.project(workspace, policy, policy, ids...)
		seedConsumerModel(t, db, workspace, ProviderModelRef{ProviderID: "fixture-provider", ModelID: "assist"})
	}
	for _, snapshot := range []CompanyAgentSnapshot{
		consumerFixtureSnapshot("workflow-parent", "work", 3),
		consumerFixtureSnapshot("document-summary", "work", 1),
		consumerFixtureSnapshot("handoff-draft", "work", 1),
	} {
		f.addConsumerAgent(snapshot)
		for _, scope := range scopes {
			seedConsumerAgent(t, db, scope, snapshot.AgentID)
		}
	}
	return f
}

// Only the admin projections need a run and its two step pins.
func (f fixture) seedWorkflow(scope Scope, name string) workflowRun {
	f.t.Helper()
	key := f.key(scope.WorkspaceID, scope.ProjectID)
	parent := f.seedTask(key.Token, consumerFixtureSnapshot("workflow-parent", "work", 3), name)
	db := f.app.db
	releaseExec(f.t, db, `UPDATE gateway_tasks SET status='waiting_input',reason_code='workflow_managed' WHERE id=$1`, parent)
	releaseExec(f.t, db, `INSERT INTO gateway_workflow_runs
 (id,project_id,workspace_id,user_id,parent_task_id,workflow_id,workflow_version,approver_id,
 approval_deadline,model_request_limit,start_key,start_hash,consumer_id,created_at,updated_at)
 SELECT $1,project_id,workspace_id,user_id,id,'document-handoff',7,'manager',
 created_at+interval '1 hour',3,idempotency_key,request_hash,(SELECT c.id FROM gateway_consumers c WHERE c.workspace_id=t.workspace_id AND c.project_id=t.project_id AND c.lineage_id=t.key_lineage_id),created_at,created_at
 FROM gateway_tasks t WHERE id=$2`, name, parent)
	releaseExec(f.t, db, `INSERT INTO gateway_workflow_steps(run_id,step,agent_id,agent_revision,assignment_revision,model_requests)
 VALUES ($1,1,'document-summary',1,1,1),($1,2,'handoff-draft',1,1,1)`, name)
	return workflowRun{ID: name, ParentTaskID: parent}
}

func TestPostgresAdminWorkflowScope(t *testing.T) {
	scopes := []Scope{{WorkspaceID: "alpha", ProjectID: fixtureQA}, {WorkspaceID: "beta", ProjectID: fixtureQA}}
	f := adminWorkflowFixture(t, scopes...)
	db := f.app.db
	runs := make(map[string]workflowRun)
	for _, scope := range scopes {
		runs[scope.WorkspaceID] = f.seedWorkflow(scope, "report-"+scope.WorkspaceID)
	}
	const path = "/admin/workflow-runs"
	const filter = "?workspace_id=alpha&project_id=" + fixtureQA
	admin := f.workspaceAdmin("alpha")
	for _, suffix := range []string{"", filter} {
		page := unpack[struct{ Runs []workflowRun }](t, f.want(200, "GET", path+suffix, admin, "", nil))
		if len(page.Runs) != 1 || page.Runs[0].ID != runs["alpha"].ID ||
			page.Runs[0].Scope != (Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}) {
			t.Fatalf("workflow list crossed its Workspace/Project scope: %+v", page.Runs)
		}
	}
	detail := unpack[workflowRun](t, f.want(200, "GET", path+"/"+runs["alpha"].ID+filter, admin, "", nil))
	if detail.Scope != scopes[0] {
		t.Fatalf("workflow detail returned the wrong scope: %+v", detail.Scope)
	}
	checkFault(t, f.want(404, "GET", path+"/"+runs["beta"].ID, admin, "", nil), "not_found")
	checkFault(t, f.want(400, "GET", path+"?project_id="+fixtureQA, admin, "", nil), "invalid_request")
	checkFault(t, f.want(403, "GET", path+filter, testAdminPrefix+workbenchAudit+"|alpha", "", nil), "forbidden")

	const reader = testAdminPrefix + workbenchSuperadmin + "|"
	before := unpack[struct{ Runs []workflowRun }](t, f.want(200, "GET", path, reader, "", nil))
	if len(before.Runs) != 2 {
		t.Fatalf("want two Workflow runs before revocation, got %d", len(before.Runs))
	}
	f.revokeFixtureAction(db, "test-superadmin-", workbenchSettingsRead, scopes[0])
	after := unpack[struct{ Runs []workflowRun }](t, f.want(200, "GET", path, reader, "", nil))
	if len(after.Runs) != 1 || after.Runs[0].ID != runs["beta"].ID {
		t.Fatalf("want only the other Workspace's Workflow run, got %+v", after.Runs)
	}
	checkFault(t, f.want(404, "GET", path+"/"+runs["alpha"].ID, reader, "", nil), "not_found")
}

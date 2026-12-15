package gateway

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestPostgresAdminStatistics(t *testing.T) {
	f := newPostgresFixture(t)
	g := openEnterprise(t, f.config, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		actor := Actor{Kind: "human", ID: "statistics-admin"}
		switch r.Header.Get("X-Test-Statistics-Role") {
		case "mixed":
			scope := Scope{WorkspaceID: "alpha"}
			return AdminIdentity{Actor: actor, Assignments: []RoleAssignment{
				{Role: workbenchWorkspaceAdmin, Scope: scope}, {Role: workbenchBusinessManager, Scope: scope},
				{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "beta"}},
			}}, nil
		case "revoked":
			return AdminIdentity{Actor: actor}, nil
		case "operator":
			return AdminIdentity{Actor: actor, Assignments: []RoleAssignment{{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "alpha"}}}}, nil
		case "auditor":
			return AdminIdentity{Actor: actor, Assignments: []RoleAssignment{{Role: workbenchAudit}}}, nil
		}
		return testAdminIdentity(r)
	}})
	server := httptest.NewServer(g.Handler())
	t.Cleanup(server.Close)
	f.base = server.URL
	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA, fixtureOps)
	f.project("beta", policy, policy, fixtureQA, fixtureOps)
	stNodeWithReady(f, "statistics-node", routeGateway, nil, NodeProject{WorkspaceID: "alpha", ProjectID: fixtureQA})
	projectAdmin := f.workspaceAdmin("alpha")
	consumer := f.key("alpha", fixtureQA).Token
	db := adminTaskFixtureDB(t, f)

	want := unpack[adminStatistics](t, wireResponse{body: statisticsFixtureJSON(t)})
	window := want.Current.statisticsWindow
	queuedAt := seedStatisticsFixture(t, db, window, want.Previous.From)
	periodQuery := statisticsWindowParams(window).Encode()
	statisticsPath := "/admin/statistics?" + periodQuery
	result := f.want(200, "GET", statisticsPath, testAdmin, "", nil)
	got := unpack[adminStatistics](t, result)
	want.ObservedAt = got.ObservedAt
	oldest := got.ObservedAt.Sub(queuedAt).Milliseconds()
	want.Current.Tasks.OldestQueuedMS = &oldest
	want.ByAgent[0].Tasks.OldestQueuedMS = &oldest
	want.Budgets[0].ProjectID = fixtureQA
	want.Budgets[0].PeriodStart = got.ObservedAt.Truncate(24 * time.Hour)
	want.Budgets[0].PeriodEnd = want.Budgets[0].PeriodStart.Add(24 * time.Hour)
	if !reflect.DeepEqual(got, want) {
		expected, _ := json.Marshal(want)
		t.Fatalf("statistics differed from fixture\ngot:  %s\nwant: %s", result.body, expected)
	}

	t.Run("scope and roles", func(t *testing.T) {
		f := f
		f.t = t
		readRole := func(path, role string, status int) wireResponse {
			t.Helper()
			response, err := f.exchange("GET", path, "", "", nil, func(r *http.Request) {
				r.Header.Del("X-Test-Host-Session")
				r.Header.Set("X-Test-Statistics-Role", role)
			})
			if err != nil || response.code != status {
				t.Fatalf("%s %s: got %d %s (%v), want %d", role, path, response.code, response.body, err, status)
			}
			return response
		}
		limited := unpack[adminStatistics](t, readRole(statisticsPath+"&workspace_id=alpha&project_id="+fixtureQA, "mixed", 200))
		if limited.Current.Tasks.TaskCount != 5 || limited.Current.Tasks.ActiveWorkspaces != 1 ||
			len(limited.Current.Costs) != 3 || len(limited.Budgets) != 1 {
			t.Fatalf("overlapping grants or extra roles changed the Workspace aggregate: %+v", limited)
		}
		for _, extra := range []string{"&workspace_id=beta&project_id=" + fixtureQA, "&workspace_id=alpha&project_id=" + fixtureMissing} {
			checkFault(t, readRole(statisticsPath+extra, "mixed", 404), "not_found")
		}
		for _, role := range []string{"operator", "auditor", "revoked"} {
			checkFault(t, readRole(statisticsPath, role, 403), "forbidden")
		}
		checkFault(t, readRole(statisticsPath, "", 401), "unauthenticated")
		checkFault(t, f.want(403, "GET", statisticsPath, consumer, "", nil), "forbidden")
		checkFault(t, f.want(404, "GET", statisticsPath+"&workspace_id=alpha&project_id="+fixtureMissing, testAdmin, "", nil), "not_found")
		checkFault(t, f.want(404, "GET", statisticsPath+"&workspace_id=beta", projectAdmin, "", nil), "not_found")
		checkFault(t, f.want(400, "GET", statisticsPath+"&project_id="+fixtureQA, testAdmin, "", nil), "invalid_request")
		project := unpack[adminStatistics](t, f.want(200, "GET", statisticsPath, projectAdmin, "", nil))
		if project.Current.Tasks.TaskCount != 6 || project.Current.Tasks.ActiveWorkspaces != 2 || len(project.Budgets) != 1 {
			t.Fatalf("unexpected Workspace administrator view: %+v", project)
		}
		scopedProject := unpack[adminStatistics](t, f.want(200, "GET", statisticsPath+"&workspace_id=alpha&project_id="+fixtureQA, projectAdmin, "", nil))
		if scopedProject.Current.Tasks.TaskCount != 5 || len(scopedProject.Budgets) != 1 {
			t.Fatalf("Project projection included a sibling Project: %+v", scopedProject)
		}

		day := statisticsWindowParams(got.ByDay[0].statisticsWindow).Encode()
		taskPath := "/admin/tasks?workspace_id=alpha&project_id=" + fixtureQA + "&limit=1&view=statistics&" + day
		first := unpack[adminTaskPage](t, readRole(taskPath, "mixed", 200))
		wantAdminTaskIDs(t, first.Tasks, "unattributed-succeeded")
		if first.NextCursor == "" {
			t.Fatal("expected another task in the scoped date bucket")
		}
		next := unpack[adminTaskPage](t, readRole(taskPath+"&cursor="+url.QueryEscape(first.NextCursor), "mixed", 200))
		wantAdminTaskIDs(t, next.Tasks, "review-succeeded")
		if next.NextCursor != "" {
			t.Fatalf("rewound drilldown returned unexpected tasks: %+v", next)
		}
		checkFault(t, readRole(taskPath, "operator", 403), "forbidden")
		all := unpack[adminTaskPage](t, readRole("/admin/tasks?"+day, "mixed", 200))
		wantAdminTaskIDs(t, all.Tasks, "unattributed-succeeded", "review-succeeded")
	})

	t.Run("filters, availability and pagination", func(t *testing.T) {
		f := f
		f.t = t
		read := func(query string) adminStatistics {
			t.Helper()
			return unpack[adminStatistics](t, f.want(200, "GET", statisticsPath+query, testAdmin, "", nil))
		}
		first := read("&agent_limit=2")
		expected := got.Current
		age := first.ObservedAt.Sub(queuedAt).Milliseconds()
		expected.Tasks.OldestQueuedMS = &age
		if len(first.ByAgent) != 2 || first.NextAgentOffset == nil || *first.NextAgentOffset != 2 ||
			!reflect.DeepEqual(first.Current, expected) {
			t.Fatalf("Agent pagination changed the period aggregate: %+v", first)
		}
		last := read("&agent_limit=2&agent_offset=2")
		if len(last.ByAgent) != 1 || last.ByAgent[0].AgentID != nil || last.NextAgentOffset != nil {
			t.Fatalf("incorrect last Agent page: %+v", last.ByAgent)
		}
		unattributed := read("&agent_id=")
		if unattributed.AgentID == nil || *unattributed.AgentID != "" || unattributed.Current.Tasks.TaskCount != 1 || unattributed.Current.Availability.FirstWait != "unavailable" {
			t.Fatalf("Agent filter lost the unknown wait data: %+v", unattributed)
		}
		currency := read("&currency=EUR")
		if currency.Current.Tasks.TaskCount != 7 || len(currency.Current.Costs) != 1 ||
			currency.Current.Costs[0].Currency == nil || *currency.Current.Costs[0].Currency != "EUR" || len(currency.Budgets) != 0 {
			t.Fatalf("currency filter affected the wrong aggregates: %+v", currency)
		}
		agent := read("&agent_id=writer")
		if agent.Current.Tasks.TaskCount != 2 || len(agent.Current.Costs) != 2 || len(agent.Budgets) != 1 {
			t.Fatalf("Agent filter did not preserve whole-Project budget: %+v", agent)
		}
		if defaultReport := unpack[adminStatistics](t, f.want(200, "GET", "/admin/statistics", testAdmin, "", nil)); len(defaultReport.ByDay) != 7 || !defaultReport.Current.Before.Equal(defaultReport.ObservedAt.Truncate(24*time.Hour)) {
			t.Fatalf("default report did not use seven complete UTC days: %+v", defaultReport)
		}
		partial := statisticsWindow{From: window.Before.Add(-time.Hour), Before: window.Before.Add(4 * time.Hour)}
		days := unpack[adminStatistics](t, f.want(200, "GET", "/admin/statistics?"+statisticsWindowParams(partial).Encode(), testAdmin, "", nil)).ByDay
		if len(days) != 2 || days[0].TaskCount != 0 || days[1].TaskCount != 1 ||
			!days[0].From.Equal(partial.From) || !days[1].Before.Equal(partial.Before) {
			t.Fatalf("unexpected partial UTC buckets: %+v", days)
		}
	})

	t.Run("cost drilldown matches aggregate", func(t *testing.T) {
		f := f
		f.t = t
		for _, group := range got.Current.Costs {
			params := statisticsWindowParams(window)
			params.Set("source", group.Source)
			params.Set("at_basis", group.AtBasis)
			params.Set("currency", "unknown")
			if group.Currency != nil {
				params.Set("currency", *group.Currency)
			}
			params.Set("limit", "1")
			page := unpack[costPage](t, f.want(200, "GET", "/admin/costs?"+params.Encode(), testAdmin, "", nil))
			if len(page.Entries) != 1 || len(page.Totals) != 1 || !reflect.DeepEqual(page.Totals[0], group.costTotal) ||
				(page.NextOffset != nil) != (group.EntryCount > 1) {
				t.Fatalf("%s cost details do not match aggregate: %+v vs %+v", params.Encode(), page, group)
			}
		}
		const costs = "/admin/costs?"
		scopeQuery := periodQuery + "&workspace_id=alpha&project_id=" + fixtureQA
		scoped := unpack[costPage](t, f.want(200, "GET", costs+scopeQuery, projectAdmin, "", nil))
		if len(scoped.Entries) != 3 {
			t.Fatalf("expected three cost entries in the selected Project, got %d", len(scoped.Entries))
		}
		for _, entry := range scoped.Entries {
			if entry.WorkspaceID != "alpha" || entry.ProjectID != fixtureQA {
				t.Fatalf("cost report crossed the selected Workspace/Project scope: %+v", entry)
			}
		}
		checkFault(t, f.want(404, "GET", costs+periodQuery+"&workspace_id=beta&project_id="+fixtureQA, projectAdmin, "", nil), "not_found")
		checkFault(t, f.want(403, "GET", costs+scopeQuery, testAdminPrefix+workbenchAudit+"|alpha", "", nil), "forbidden")
		unattributed := unpack[adminTaskPage](t, f.want(200, "GET", "/admin/tasks?view=statistics&agent_id=&"+periodQuery, testAdmin, "", nil))
		wantAdminTaskIDs(t, unattributed.Tasks, "unattributed-succeeded")
	})
}

func statisticsWindowParams(window statisticsWindow) url.Values {
	return url.Values{"from": {window.From.Format(time.RFC3339Nano)}, "before": {window.Before.Format(time.RFC3339Nano)}}
}

func seedStatisticsFixture(t *testing.T, db *sql.DB, w statisticsWindow, previousFrom time.Time) time.Time {
	t.Helper()
	queuedAt := w.From.Add(30 * time.Hour)
	baseTasks := []struct {
		id, workspace, project, agent, status string
		at                                    time.Time
	}{
		{"review-succeeded", "alpha", fixtureQA, "review", "succeeded", w.From},
		{"review-failed", "beta", fixtureQA, "review", "failed", w.From.Add(6 * time.Hour)},
		{"review-cancelled", "alpha", fixtureQA, "review", "cancelled", w.From.Add(24 * time.Hour)},
		{"review-queued", "alpha", fixtureQA, "review", "queued", queuedAt},
		{"writer-succeeded", "alpha", fixtureQA, "writer", "succeeded", w.From.Add(36 * time.Hour)},
		{"writer-cancelling", "alpha", fixtureOps, "writer", "cancelling", w.From.Add(37 * time.Hour)},
		{"unattributed-succeeded", "alpha", fixtureQA, "", "succeeded", w.From.Add(20 * time.Hour)},
		{"previous-cancelled", "alpha", fixtureOps, "writer", "cancelled", w.From.Add(-time.Second)},
		{"older-succeeded", "alpha", fixtureQA, "review", "succeeded", previousFrom.Add(-time.Second)},
		{"boundary-succeeded", "alpha", fixtureQA, "review", "succeeded", w.Before},
	}
	for _, task := range baseTasks {
		ea3Exec(t, db, `INSERT INTO gateway_tasks
			(id,project_id,workspace_id,agent_id,status,created_at,updated_at,user_id,capability,tools,model_id,model_requests,
			input,background,policy_version,idempotency_key,request_hash,agent_snapshot,key_lineage_id)
			VALUES ($1,$2,$3,$4,$5,$6,$6,'private-user','work','{}','',0,'null','private',1,$1,''::bytea,
				CASE WHEN $4='' THEN NULL ELSE jsonb_build_object('agent_id',$4,'model_route','none') END,'fixture-lineage')`,
			task.id, task.project, task.workspace, task.agent, task.status, task.at)
	}
	seedStatisticsAttempt(t, db, "review-succeeded", 1, w.From.Add(time.Second), "none")
	seedStatisticsAttempt(t, db, "review-succeeded", 2, w.From.Add(2*time.Minute), "none")
	managed := seedStatisticsAttempt(t, db, "review-failed", 1, w.From.Add(6*time.Hour+3*time.Second), "gateway")
	seedStatisticsAttempt(t, db, "writer-succeeded", 1, w.From.Add(36*time.Hour+2*time.Second), "none")
	seedStatisticsAttempt(t, db, "writer-cancelling", 1, w.From.Add(37*time.Hour+4*time.Second), "external")
	seedStatisticsAttempt(t, db, "unattributed-succeeded", 1, nil, routeExternal)
	seedStatisticsAttempt(t, db, "unattributed-succeeded", 2, w.From.Add(20*time.Hour+time.Minute), "none")

	ea3Exec(t, db, `INSERT INTO gateway_task_charges(task_id,amount_minor,currency,charged_at) VALUES
		('review-succeeded',125,'USD',$1),('writer-succeeded',250,'EUR',$2),
		('older-succeeded',50,'USD',$3),('boundary-succeeded',500,'USD',$4)`,
		w.From, w.From.Add(36*time.Hour+time.Minute), previousFrom, w.Before)
	ea3Exec(t, db, `INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status) VALUES
		($1,'usage',''::bytea,'pending')`, managed)
	seedConsumerModel(t, db, "alpha", ProviderModelRef{ProviderID: "statistics-provider", ModelID: "assist"})
	ea3Exec(t, db, `INSERT INTO gateway_model_ledger
		(attempt_id,request_id,route_attempt,route_key,workspace_id,project_id,provider_id,model_id,model_version,model_route,reserved_at,period_start,period_end,
		currency,price_snapshot,reserved_cost_micros,state,outcome,reason_code,input_tokens,output_tokens,estimated_cost_micros) VALUES
		($1,'usage',1,'primary','beta','`+fixtureQA+`','statistics-provider','assist',1,'gateway',$2,$3,$4,'USD','{}',100,'pending','unknown','usage_unreported',4,NULL,NULL),
		($1,'usage',2,'fallback','beta','`+fixtureQA+`','statistics-provider','assist',1,'gateway',$2,$3,$4,'USD','{}',100,'settled','succeeded','',2,1,60)`,
		managed, w.From.Add(6*time.Hour+4*time.Second), w.From, w.Before)
	ea3Exec(t, db, `INSERT INTO gateway_cost_budgets (workspace_id,project_id,currency,period,mode,warning_micros,limit_micros)
		VALUES ('alpha','`+fixtureQA+`','USD','day','shadow',1000,2000)`)
	return queuedAt
}

func seedStatisticsAttempt(t *testing.T, db *sql.DB, taskID string, version int, claimedAt any, route string) string {
	t.Helper()
	id := fmt.Sprintf("%s-attempt-%d", taskID, version)
	ea3Exec(t, db, `INSERT INTO gateway_claim_requests (node_id,request_id,requested_task_id)
		VALUES ('statistics-node',$1,$2)`, id, taskID)
	ea3Exec(t, db, `INSERT INTO gateway_attempts
		(id,task_id,node_id,claim_id,lease_version,expires_at,model_version,model_reserved,reclaimed_at,pool_id,claimed_at,model_route)
		VALUES ($1,$2,'statistics-node',$1,$3,now(),0,0,now(),'shared',$4,$5)`, id, taskID, version, claimedAt, route)
	ea3Exec(t, db, `UPDATE gateway_tasks SET attempt_id=$2 WHERE id=$1`, taskID, id)
	return id
}

func TestPostgresAdminStatisticsPlan(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy()
	f.project("alpha", policy, policy, fixtureQA, fixtureOps)
	f.project("beta", policy, policy, fixtureQA, fixtureOps)
	stNodeWithReady(f, "statistics-node", routeGateway, nil, NodeProject{WorkspaceID: "alpha", ProjectID: fixtureQA})
	db := adminTaskFixtureDB(t, f)
	end := time.Date(2025, 7, 1, 0, 0, 0, 0, time.UTC)
	ea3Exec(t, db, `INSERT INTO gateway_tasks
		(id,project_id,workspace_id,agent_id,agent_snapshot,status,created_at,updated_at,user_id,capability,tools,
		model_id,model_requests,input,background,policy_version,idempotency_key,request_hash,key_lineage_id)
		SELECT id,project_id,workspace_id,agent_id,jsonb_build_object('agent_id',agent_id),status,created_at,created_at,
			'plan-user','work','{}','',0,'null','',1,id,''::bytea,'fixture-lineage'
		FROM (SELECT 'plan-task-'||n AS id, CASE WHEN n%2=0 THEN 'alpha' ELSE 'beta' END AS workspace_id,
			CASE WHEN n%3=0 THEN '`+fixtureOps+`' ELSE '`+fixtureQA+`' END AS project_id,'agent-'||(n%32) AS agent_id,
			CASE WHEN n%9=0 THEN 'failed' ELSE 'succeeded' END AS status,
			$1::timestamptz-(n%300+1)*interval '1 day'-(n%100)*interval '1 minute' AS created_at
			FROM generate_series(1,24000) AS series(n)) AS data`, end)
	ea3Exec(t, db, `INSERT INTO gateway_claim_requests (node_id,request_id,requested_task_id)
		SELECT 'statistics-node',id,id FROM gateway_tasks WHERE right(id,1) IN ('0','5')
	`)
	ea3Exec(t, db, `INSERT INTO gateway_attempts
		(id,task_id,node_id,claim_id,lease_version,expires_at,model_version,model_reserved,reclaimed_at,pool_id,claimed_at,model_route)
		SELECT t.id||'-attempt',t.id,'statistics-node',t.id,1,t.created_at+interval '1 minute',1,0,
			t.created_at+interval '1 minute','shared',CASE WHEN right(t.id,2)<>'15' THEN t.created_at+interval '5 seconds' END,'gateway'
		FROM gateway_tasks t JOIN gateway_claim_requests c ON c.requested_task_id=t.id`)
	ea3Exec(t, db, `INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status)
		SELECT id,'plan-usage',''::bytea,'succeeded' FROM gateway_attempts`)
	seedConsumerModel(t, db, "alpha", ProviderModelRef{ProviderID: "statistics-provider", ModelID: "assist"})
	ea3Exec(t, db, `INSERT INTO gateway_model_ledger
		(attempt_id,request_id,route_attempt,route_key,workspace_id,project_id,provider_id,model_id,model_version,model_route,reserved_at,period_start,period_end,
		currency,price_snapshot,reserved_cost_micros,state,outcome,reason_code,input_tokens,output_tokens,estimated_cost_micros)
		SELECT a.id,'plan-usage',1,'primary',t.workspace_id,t.project_id,'statistics-provider','assist',1,'gateway',a.claimed_at,t.created_at,t.created_at+interval '1 day',
			'USD','{}',100,'settled','succeeded','',2,1,60
		FROM gateway_attempts a JOIN gateway_tasks t ON t.id=a.task_id WHERE a.claimed_at IS NOT NULL`)
	ea3Exec(t, db, `INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at)
		SELECT id,100,CASE WHEN workspace_id='alpha' THEN 'USD' ELSE 'EUR' END,created_at+interval '1 minute'
		FROM gateway_tasks WHERE status='succeeded' AND right(id,1) IN ('0','1')`)
	ea3Exec(t, db, `ANALYZE gateway_tasks; ANALYZE gateway_attempts; ANALYZE gateway_task_charges;
		ANALYZE gateway_model_ledger; ANALYZE gateway_model_calls;`)

	for _, tc := range []struct {
		name  string
		grant RoleAssignment
		days  int
	}{
		{"company-seven-days", RoleAssignment{Role: workbenchSuperadmin}, 7},
		{"workspace-ninety-days", RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}, 90},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := end.AddDate(0, 0, -tc.days)
			q := statisticsQuery{
				Scope: tc.grant.Scope, AgentLimit: 50,
				Current:  statisticsWindow{From: start, Before: end},
				Previous: statisticsWindow{From: start.AddDate(0, 0, -tc.days), Before: start},
			}
			op := operation{gate: workbenchCostRead, now: end, actor: principal{AdminIdentity: AdminIdentity{Assignments: []RoleAssignment{tc.grant}}}}
			for _, query := range []struct {
				name  string
				build func(statisticsQuery) (string, []any)
			}{
				{"task aggregates", op.statisticsTaskQuery}, {"cost aggregates", op.statisticsCostQuery},
			} {
				statement, args := query.build(q)
				rows, err := db.Query("EXPLAIN (ANALYZE, BUFFERS) "+statement, args...)
				if err != nil {
					t.Fatalf("%s: %v", query.name, err)
				}
				plan, err := collect(rows, func(row scanner) (string, error) {
					var line string
					err := row.Scan(&line)
					return line, err
				})
				if err != nil {
					t.Fatal(err)
				}
				t.Logf("%s\n%s", query.name, strings.Join(plan, "\n"))
			}
		})
	}
}

package gateway

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestPostgresCostLineageMigration049(t *testing.T) {
	f := newPostgresFixture(t)
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal("open isolated cost database failed")
	}
	defer db.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.Exec(query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`CREATE TABLE gateway_schema_migrations (version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`)
	files, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.Name() >= "049.sql" {
			break
		}
		version, err := strconv.Atoi(strings.TrimSuffix(file.Name(), ".sql"))
		if err != nil {
			t.Fatal(err)
		}
		body, err := migrations.ReadFile("migrations/" + file.Name())
		if err != nil {
			t.Fatal(err)
		}
		exec(string(body))
		exec("INSERT INTO gateway_schema_migrations(version) VALUES ($1)", version)
	}
	frozen, err := os.ReadFile("../../contracts/fixtures/consumer-governance/http.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		CostEntries []map[string]json.RawMessage `json:"cost_entries"`
		Errors      []struct {
			Case   string   `json:"case"`
			Status int      `json:"status"`
			Error  apiError `json:"error"`
		} `json:"errors"`
	}
	if err := json.Unmarshal(frozen, &fixture); err != nil || len(fixture.CostEntries) != 2 {
		t.Fatal("invalid cost contract fixture")
	}
	exec(`INSERT INTO gateway_projects(id,name,background,policy_version,limits,policy)
		VALUES ('sample-project','Sample','',1,'{}','{}'),('other-project','Other','',1,'{}','{}');
		INSERT INTO gateway_policy_versions(project_id,version,limits,policy)
		SELECT id,1,limits,policy FROM gateway_projects;
		INSERT INTO gateway_workspaces(project_id,id,name,enabled)
		VALUES ('sample-project','qa','QA',true),('sample-project','ops','Ops',true),('other-project','qa','QA',true);
		INSERT INTO gateway_nodes(id,name,kind,mode,pool_id,capacity,project_ids,token_hash,model_route)
		VALUES ('cost-node','Cost node','worker','self_managed','shared',1,'{sample-project}',decode('01','hex'),'none');`)
	var keyID, lineage string
	for name, dest := range map[string]*string{"key_id": &keyID, "key_lineage_id": &lineage} {
		if err := json.Unmarshal(fixture.CostEntries[0][name], dest); err != nil || *dest == "" {
			t.Fatalf("fixture requires a nonempty %s", name)
		}
	}
	exec(`INSERT INTO gateway_keys(id,project_id,name,role,workspace_ids,token_hash,created_at,lineage_id)
		VALUES ($1,'sample-project','Sample Key','project','{qa,ops}',decode('02','hex'),now(),$2)`, keyID, lineage)
	seed := func(taskID, workspaceID string) {
		t.Helper()
		const at = "2026-01-10T00:00:00Z"
		exec(`INSERT INTO gateway_tasks(id,project_id,workspace_id,user_id,key_id,key_lineage_id,capability,tools,
			model_id,model_requests,input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at)
			VALUES ($1,'sample-project',$2,'sample-user',$3,$4,'work','{}','assist',1,'{}','',1,'succeeded',$1,'',$5,$5)`,
			taskID, workspaceID, keyID, lineage, at)
		exec(`INSERT INTO gateway_task_charges(task_id,amount_minor,currency,charged_at) VALUES ($1,125,'TWD',$2)`, taskID, at)
		exec(`INSERT INTO gateway_claim_requests(node_id,request_id,requested_task_id)
			VALUES ('cost-node',$1 || '-model',$1),('cost-node',$1 || '-external',$1)`, taskID)
		exec(`INSERT INTO gateway_attempts(id,task_id,node_id,claim_id,lease_version,expires_at,model_version,model_reserved,
			pool_id,model_route,claimed_at,reclaimed_at)
			VALUES ($1 || '-model',$1,'cost-node',$1 || '-model',1,$2,1,1,'shared','gateway',$2,$2),
			       ($1 || '-external',$1,'cost-node',$1 || '-external',2,$2,0,0,'shared','external',$2,$2)`, taskID, at)
		exec(`INSERT INTO gateway_model_calls(attempt_id,request_id,request_hash,status)
			VALUES ($1,'legacy','','succeeded'),($1,'managed','','succeeded')`, taskID+"-model")
		exec(`INSERT INTO gateway_model_ledger(attempt_id,request_id,route_attempt,route_key,project_id,model_id,model_version,
			model_route,reserved_at,period_start,period_end,currency,price_snapshot,reserved_cost_micros,state,outcome,
			reason_code,input_tokens,output_tokens,estimated_cost_micros)
			VALUES ($1,'managed',1,'primary','sample-project','assist',1,'gateway',$2,'2026-01-01','2026-02-01',
				'USD','{"version":1}',100,'settled','succeeded','fixture',2,1,80)`, taskID+"-model", at)
	}
	seed("old-task", "qa")
	app, err := OpenWithMetrics(context.Background(), f.config, AdminConfig{Identity: func(*http.Request) (AdminIdentity, error) {
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "sample-finance"},
			Grants: []Grant{{Role: RoleProjectAdmin, Scope: Scope{ProjectID: "sample-project", WorkspaceID: "qa"}}}}, nil
	}})
	if err != nil {
		t.Fatal("start cost fixture failed")
	}
	t.Cleanup(func() { _ = app.Close() })
	seed("new-task", "qa")
	seed("outside-workspace", "ops")
	request := func(query string, want int) wireResponse {
		t.Helper()
		const dateRange = "from=2026-01-01T00:00:00Z&before=2026-02-01T00:00:00Z"
		rec := httptest.NewRecorder()
		app.ServeHTTP(rec, httptest.NewRequest("GET", "/v1/admin/costs?"+dateRange+"&"+query, nil))
		if rec.Code != want {
			var fault map[string]apiError
			_ = json.Unmarshal(rec.Body.Bytes(), &fault)
			t.Fatalf("cost query %s returned %d (%s), want %d", query, rec.Code, fault["error"].Code, want)
		}
		return wireResponse{code: rec.Code, body: rec.Body.Bytes()}
	}
	type rawCostPage struct {
		Entries    []map[string]json.RawMessage
		Totals     []map[string]json.RawMessage
		NextOffset *int `json:"next_offset"`
	}
	const scope = "project_id=sample-project"
	const grouped = scope + "&group_by=key_lineage"
	before := request(grouped, 200)
	report := unpack[rawCostPage](t, before)
	if len(report.Entries) != 8 || len(report.Totals) != 6 {
		t.Fatal("expected four cost sources and three currency groups for each visible task")
	}
	for _, entry := range report.Entries {
		expected := fixture.CostEntries[0]
		if string(entry["task_id"]) == `"old-task"` {
			expected = fixture.CostEntries[1]
		} else if string(entry["task_id"]) != `"new-task"` {
			t.Fatal("workspace-only grant included an outside task")
		}
		for name, value := range expected {
			if !bytes.Equal(entry[name], value) {
				t.Fatalf("cost entry %s violates the fixture field %s", entry["source"], name)
			}
		}
	}
	filtered := unpack[rawCostPage](t, request(grouped+"&key_lineage_id="+lineage+"&limit=1", 200))
	if len(filtered.Entries) != 1 || filtered.NextOffset == nil || *filtered.NextOffset != 1 || len(filtered.Totals) != 3 {
		t.Fatal("lineage filter must apply before paginating entries and aggregating all currencies")
	}
	if string(filtered.Entries[0]["task_id"]) != `"new-task"` {
		t.Fatal("lineage filter returned a historical or outside entry")
	}
	for _, total := range filtered.Totals {
		if !bytes.Equal(total["key_lineage_id"], fixture.CostEntries[0]["key_lineage_id"]) {
			t.Fatal("lineage filter included another total")
		}
	}
	ungrouped := unpack[rawCostPage](t, request(scope, 200))
	if len(ungrouped.Totals) != 3 {
		t.Fatal("expected one ungrouped total per currency, including unknown currency")
	}
	nullGroups := 0
	for _, total := range report.Totals {
		if string(total["key_lineage_id"]) == "null" {
			nullGroups++
		}
	}
	if nullGroups != 3 {
		t.Fatal("grouped totals must explicitly include null lineage for each historical currency")
	}
	for _, total := range ungrouped.Totals {
		if _, exists := total["key_lineage_id"]; exists {
			t.Fatal("default currency totals must omit the grouping dimension")
		}
	}
	var outOfScope apiError
	var outOfScopeStatus int
	for _, failure := range fixture.Errors {
		if failure.Case == "costs-outside-project" {
			outOfScope, outOfScopeStatus = failure.Error, failure.Status
			break
		}
	}
	if outOfScopeStatus != http.StatusNotFound {
		t.Fatal("missing costs-outside-project contract case")
	}
	for _, target := range []string{"project_id=other-project", scope + "&workspace_id=ops"} {
		fault := unpack[map[string]apiError](t, request(target+"&key_lineage_id="+lineage+"&group_by=key_lineage", outOfScopeStatus))
		if fault["error"] != outOfScope {
			t.Fatal("out-of-scope cost query must match the HTTP contract")
		}
	}
	request(scope+"&group_by=workspace", http.StatusBadRequest)
	request(scope+"&key_lineage_id=%20", http.StatusBadRequest)

	migration, err := migrations.ReadFile("migrations/049.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(migration))
	if after := request(grouped, 200); !bytes.Equal(before.body, after.body) {
		t.Fatal("replaying migration 049 changed a historical or newly attributed cost")
	}
	metrics := httptest.NewRecorder()
	app.MetricsHandler().ServeHTTP(metrics, httptest.NewRequest("GET", "/metrics", nil))
	if metrics.Code != 200 || metrics.Body.Len() == 0 ||
		strings.Contains(metrics.Body.String(), "key_id=") || strings.Contains(metrics.Body.String(), "lineage_id=") {
		t.Fatal("Prometheus metrics must omit individual Key and lineage labels")
	}
}

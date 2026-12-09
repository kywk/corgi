package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
	"time"
)

func TestPostgresPW09WorkbenchRehearsal(t *testing.T) {
	base := newPostgresFixture(t)
	// Keep background maintenance out of the production-state snapshot comparison.
	base.config.HeartbeatInterval, base.config.LeaseTTL = time.Hour, 3*time.Hour
	scope := Scope{ProjectID: "pw09-project", WorkspaceID: "pw09-team"}
	otherScope := Scope{ProjectID: "pw09-other", WorkspaceID: scope.WorkspaceID}
	productionScope := Scope{ProjectID: "pw09-production", WorkspaceID: scope.WorkspaceID}
	const author, reviewer, writer, reader = "rehearsal-author", "rehearsal-reviewer", "rehearsal-writer", "rehearsal-reader"
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		author: {{Role: workbenchSuperadmin}},
		reviewer: {{Role: workbenchSuperadmin}},
		writer: {{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: scope.WorkspaceID}}},
		reader: {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: scope.WorkspaceID}}},
		"rehearsal-observer": {{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: scope.WorkspaceID}}},
	})
	admin.EvaluationScopes = []Scope{scope, otherScope}
	const primary, backup = "pw09-primary", "pw09-backup"
	const primaryModel, backupModel = "assist", "assist-backup"
	bindings := map[string]ProviderModelRef{
		primaryModel: {ProviderID: primary, ModelID: primaryModel},
		backupModel: {ProviderID: backup, ModelID: backupModel},
	}
	startGateway := func() fixture {
		g := openEnterprise(t, base.config, admin)
		g.workbenchDispatch = rehearsalTestDispatch{bindings: bindings}
		server := httptest.NewServer(g.Handler())
		t.Cleanup(server.Close)
		f := base
		f.base = server.URL
		return f
	}
	f, peer := startGateway(), startGateway()
	policy := basicPolicy()
	policy.ModelIDs, policy.ModelRequestBudget = []string{primaryModel, backupModel}, 8
	createReleaseWorkspace(f, scope.WorkspaceID)
	for _, target := range []Scope{scope, otherScope, productionScope} {
		createReleaseProject(f, target, policy)
	}
	upstream := &providerTestSource{}
	provider := httptest.NewServer(upstream)
	t.Cleanup(provider.Close)
	db := f.releaseDB()
	for _, ref := range bindings {
		seedReleaseProvider(t, db, ref, providerOpenAI, provider.URL, []byte{1}, scope.WorkspaceID)
		agent := releaseFixtureAgent(ref.ProviderID)
		agent.ProviderID, agent.ModelID, agent.ModelRoute = ref.ProviderID, ref.ModelID, routeGateway
		f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", agent)
		f.want(200, "PUT", releaseProjectPath(scope)+"/agents/"+agent.ID, testAdmin, "",
			map[string]bool{"allow_project_customization": false})
	}
	releaseExec(t, db, `INSERT INTO gateway_model_prices
		(provider_id,model_id,model_version,model_route,route_key,version,effective_at,currency,
		 input_micros_per_token,output_micros_per_token,input_token_limit,output_token_limit,output_limit_field,binding_sha256)
		VALUES ($1,$2,1,'gateway',$3,1,clock_timestamp()-interval '1 hour','TWD',5,10,10,2,'max_completion_tokens','')`,
		primary, primaryModel, primaryModelRoute)
	const ordered, balanced = "pw09-ordered", "pw09-balanced"
	skill := pw07Private("pw09-group-skill")
	skill.Private.TextBody = "isolated-test-private-resource-content"
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{primary},
		Agents: map[string]workbenchAgentPin{
			primary: {CompanyRevision: 1, AssignmentRevision: 1}, backup: {CompanyRevision: 1, AssignmentRevision: 1},
		},
		Groups: map[string]workbenchGroup{
			ordered: {WorkbenchGroupRoute: WorkbenchGroupRoute{Strategy: "ordered", AgentIDs: []string{primary, backup}},
				Resources: workbenchResourceMounts{Skills: []workbenchResourceMount{skill}}},
			balanced: {WorkbenchGroupRoute: WorkbenchGroupRoute{Strategy: "round_robin", AgentIDs: []string{primary, backup}}},
		},
	}
	publicationPath := pw07PublicationPath(scope)
	publish := func(base int64) int64 {
		t.Helper()
		draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", publicationPath+"/drafts", author, releaseBody(base, "rehearsal-test", settings)))
		return pw07Publish(t, f, draft, publicationPath, author, reviewer).Revision
	}
	revision := publish(0)

	// A queued production task would be cancelled by ordinary request maintenance.
	const productionTask = "existing-production-task"
	seedReleaseTask(t, db, productionScope, productionTask, nil)
	releaseExec(t, db, "UPDATE gateway_tasks SET capability='denied' WHERE id=$1", productionTask)
	releaseExec(t, db, `INSERT INTO gateway_workbench_round_robin (workspace_id,project_id,group_id,publication_revision,next_index)
		VALUES ($1,$2,$3,$4,1)`, scope.WorkspaceID, scope.ProjectID, balanced, revision)
	before := rehearsalBusinessState(t, db)

	path := rehearsalTestPath(scope)
	readCatalog := unpack[struct {
		CanRun bool `json:"can_run"`
	}](t, f.releaseWant(200, "GET", path+"/targets", writer, nil))
	if !readCatalog.CanRun {
		t.Fatal("configured evaluation scope did not allow a named evaluator")
	}
	body := workbenchRehearsalRequest{Target: WorkbenchTarget{Type: "group", ID: ordered}, PublicationRevision: revision,
		Fault: "first_connect_timeout", IdempotencyKey: "fallback"}
	checkFault(t, f.want(403, "POST", path+"/runs", testAdmin, "", body), "forbidden")
	checkFault(t, f.releaseWant(403, "POST", path+"/runs", "rehearsal-observer", body), "forbidden")
	checkFault(t, f.releaseWant(404, "POST", rehearsalTestPath(otherScope)+"/runs", writer, body), "not_found")
	checkFault(t, f.releaseWant(404, "POST", rehearsalTestPath(productionScope)+"/runs", author, body), "not_found")
	checkFault(t, f.releaseWant(404, "POST", rehearsalTestPath(Scope{ProjectID: scope.ProjectID, WorkspaceID: otherScope.WorkspaceID})+"/runs", author, body), "not_found")
	checkFault(t, f.releaseWant(400, "POST", path+"/runs", writer, map[string]any{
		"target": body.Target, "publication_revision": revision, "fault": body.Fault, "idempotency_key": "inject-tool",
		"tool_fixtures": []string{"records.read"},
	}), "invalid_request")
	checkFault(t, f.releaseWant(400, "POST", path+"/runs", writer, workbenchRehearsalRequest{
		Target: body.Target, PublicationRevision: revision, Fault: "user_controlled", IdempotencyKey: "invalid-fault",
	}), "invalid_request")

	accepted := f.releaseWant(201, "POST", path+"/runs", writer, body)
	first := unpack[workbenchRehearsalRun](t, accepted)
	assertRehearsalOutcomes(t, first, "succeeded", "not_sent", "succeeded")
	if first.Kind != "rehearsal" || first.Scope != scope || first.RequestedBy != writer || first.PublicationRevision != revision ||
		first.Candidates[0].CostState != "released" || first.Candidates[0].InjectedFault != "connect_timeout" ||
		first.Candidates[1].Snapshot == nil || first.Candidates[1].Snapshot.ProviderID != backup ||
		first.Candidates[1].Snapshot.ModelID != backupModel || first.Candidates[1].Snapshot.CompanyRevision != 1 ||
		first.Candidates[1].Snapshot.Resources == nil || len(first.Candidates[1].Snapshot.Resources.Entries) != 1 ||
		first.Candidates[1].Snapshot.Resources.Entries[0].Source != "workbench_group_private" ||
		bytes.Contains(accepted.body, []byte(skill.Private.TextBody)) {
		t.Fatalf("run did not retain the isolated effective snapshot: %s", accepted.body)
	}
	if replay := peer.releaseWant(201, "POST", path+"/runs", writer, body); !pw06EqualReply(t, accepted.body, replay.body) {
		t.Fatal("same intent did not replay the recorded run")
	}
	body.Fault = "normal"
	checkFault(t, f.releaseWant(409, "POST", path+"/runs", writer, body), "idempotency_conflict")
	readPath := path + "/runs/" + first.ID
	if stored := peer.releaseWant(200, "GET", readPath, reader, nil); !pw06EqualReply(t, accepted.body, stored.body) {
		t.Fatal("stored detail differs from the original response")
	}
	checkFault(t, f.releaseWant(404, "GET", rehearsalTestPath(otherScope)+"/runs/"+first.ID, author, nil), "not_found")
	checkFault(t, f.releaseWant(404, "GET", "/admin/tasks/"+first.ID, author, nil), "not_found")

	start := func(target WorkbenchTarget, fault, key string) workbenchRehearsalRun {
		t.Helper()
		return unpack[workbenchRehearsalRun](t, f.releaseWant(201, "POST", path+"/runs", writer,
			workbenchRehearsalRequest{Target: target, PublicationRevision: revision, Fault: fault, IdempotencyKey: key}))
	}
	direct := WorkbenchTarget{Type: "agent", ID: primary}
	chain := WorkbenchTarget{Type: "group", ID: ordered}
	assertRehearsalOutcomes(t, start(chain, "normal", "normal"), "succeeded", "succeeded", "not_reached")
	assertRehearsalOutcomes(t, start(direct, "first_connect_timeout", "direct"), "failed", "not_sent")
	assertRehearsalOutcomes(t, start(chain, "all_connect_timeout", "all"), "failed", "not_sent", "not_sent")
	unknown := start(chain, "response_timeout", "unknown")
	assertRehearsalOutcomes(t, unknown, "unknown", "unknown", "not_reached")
	step := unknown.Candidates[0]
	if step.InjectedFault != "response_timeout" || step.CostState != "unknown" || step.PriceVersion != 1 ||
		step.PendingCostCeiling == nil || step.PendingCostCeiling.Currency != "TWD" || step.PendingCostCeiling.AmountMicros != "70" {
		t.Fatalf("uncertain delivery did not retain its simulated reservation: %+v", step)
	}
	balancedTarget := WorkbenchTarget{Type: "group", ID: balanced}
	rotation := workbenchRehearsalRequest{Target: balancedTarget, PublicationRevision: revision, Fault: "normal", IdempotencyKey: "rotation-one"}
	type submitted struct {
		wireResponse
		err error
	}
	responses := make(chan submitted, 2)
	for _, gateway := range []fixture{f, peer} {
		go func() {
			out, err := gateway.exchange("POST", path+"/runs", "", "", rotation, releaseTestActor(writer))
			responses <- submitted{out, err}
		}()
	}
	one, duplicate := <-responses, <-responses
	if one.err != nil || duplicate.err != nil || one.code != 201 || duplicate.code != 201 || !pw06EqualReply(t, one.body, duplicate.body) {
		t.Fatalf("parallel replay changed the record: %+v %+v", one, duplicate)
	}
	if unpack[workbenchRehearsalRun](t, one.wireResponse).Candidates[0].AgentID != primary ||
		start(balancedTarget, "normal", "rotation-two").Candidates[0].AgentID != backup {
		t.Fatal("rehearsal round robin did not advance once independently of production")
	}
	if after := rehearsalBusinessState(t, db); !bytes.Equal(before, after) || upstream.modelCalls.Load() != 0 {
		t.Fatalf("rehearsal changed production or evaluation state for %s or called a model", productionTask)
	}
	var auditActor, auditResult, auditReason string
	if err := db.QueryRow(`SELECT actor_id,outcome,reason_code FROM gateway_audit WHERE action='evaluation.rehearsal.run'
		AND request_id=$1 AND project_id=$2 AND workspace_id=$3 AND revision=$4 AND resource_id=$5 AND change_reason_code='response_timeout'`,
		unknown.ID, scope.ProjectID, scope.WorkspaceID, revision, ordered).Scan(&auditActor, &auditResult, &auditReason); err != nil ||
		auditActor != writer || auditResult != "unknown" || auditReason != "outcome_unknown" {
		t.Fatalf("rehearsal audit did not capture the decision: %q %q %q (%v)", auditActor, auditResult, auditReason, err)
	}
	type historyPage struct {
		Runs []workbenchRehearsalSummary `json:"runs"`
		Next string                      `json:"next_before_run_id"`
	}
	page := unpack[historyPage](t, f.releaseWant(200, "GET", path+"/runs?limit=1", reader, nil))
	if len(page.Runs) != 1 || page.Next != page.Runs[0].ID {
		t.Fatalf("history did not return a scoped cursor: %+v", page)
	}
	older := unpack[historyPage](t, f.releaseWant(200, "GET", path+"/runs?limit=1&before_run_id="+page.Next, reader, nil))
	if len(older.Runs) != 1 || older.Runs[0].ID == page.Runs[0].ID {
		t.Fatalf("history did not advance past cursor: %+v", older)
	}

	skill.Private.TextBody = "isolated-test-new-resource-content"
	secondRevision := publish(revision)
	body.IdempotencyKey = "stale-publication"
	checkFault(t, f.releaseWant(409, "POST", path+"/runs", writer, body), "version_conflict")
	revision = secondRevision
	if stored := f.releaseWant(200, "GET", readPath, reader, nil); !pw06EqualReply(t, accepted.body, stored.body) {
		t.Fatal("new publication changed history")
	}
	releaseExec(t, db, `INSERT INTO gateway_cost_budgets (workspace_id,project_id,currency,period,mode,warning_micros,limit_micros)
		VALUES ($1,$2,'TWD','month','hard',0,69)`, scope.WorkspaceID, scope.ProjectID)
	blocked := start(chain, "first_connect_timeout", "hard-cost")
	assertRehearsalOutcomes(t, blocked, "blocked", "blocked", "not_reached")
	if blocked.ReasonCode != errCostBudget.Code || blocked.Candidates[0].InjectedFault != "" {
		t.Fatalf("fault was applied to a budget-blocked candidate: %+v", blocked)
	}
	releaseExec(t, db, `UPDATE gateway_cost_budgets SET mode='shadow' WHERE workspace_id=$1 AND project_id=$2`,
		scope.WorkspaceID, scope.ProjectID)
	releaseExec(t, db, `UPDATE gateway_workbench_provider_grants SET enabled=false WHERE workspace_id=$1 AND provider_id=$2`,
		scope.WorkspaceID, primary)
	preSkipped := start(chain, "first_connect_timeout", "grant-revoked")
	assertRehearsalOutcomes(t, preSkipped, "failed", "skipped", "not_sent")
	if preSkipped.Candidates[0].ReasonCode != "policy_denied" || preSkipped.Candidates[1].InjectedFault != "connect_timeout" {
		t.Fatalf("fault was not applied to the first eligible member: %+v", preSkipped.Candidates)
	}
	unpriced := start(chain, "response_timeout", "missing-price")
	assertRehearsalOutcomes(t, unpriced, "unknown", "skipped", "unknown")
	if step := unpriced.Candidates[1]; step.PendingCostCeiling != nil || step.CostState != "unknown" {
		t.Fatalf("missing price was not represented by an unknown amount: %+v", step)
	}
}

type rehearsalTestDispatch struct {
	workbenchDispatchOwners
	bindings map[string]ProviderModelRef
}

func (s rehearsalTestDispatch) binding(op *operation, scope Scope, _, modelID string) (workbenchDispatchModel, error) {
	ref, ok := s.bindings[modelID]
	if !ok {
		return workbenchDispatchModel{}, errNotFound
	}
	if err := op.requireProviderModel(scope, ref); err != nil {
		return workbenchDispatchModel{}, err
	}
	return workbenchDispatchModel{ProviderID: ref.ProviderID, ModelID: ref.ModelID, Version: 1}, nil
}

func rehearsalTestPath(scope Scope) string {
	return releaseProjectPath(scope) + "/rehearsals"
}

func assertRehearsalOutcomes(t *testing.T, run workbenchRehearsalRun, status string, outcomes ...string) {
	t.Helper()
	got := make([]string, 0, len(run.Candidates))
	for _, candidate := range run.Candidates {
		got = append(got, candidate.Outcome)
	}
	if run.Status != status || !slices.Equal(got, outcomes) {
		t.Fatalf("got %s %v, want %s %v", run.Status, got, status, outcomes)
	}
}

func rehearsalBusinessState(t *testing.T, db *sql.DB) []byte {
	t.Helper()
	var raw []byte
	err := db.QueryRow(`SELECT jsonb_build_array(
		(SELECT jsonb_agg(p ORDER BY id) FROM gateway_projects p),
		(SELECT jsonb_agg(k ORDER BY id) FROM gateway_keys k),
		(SELECT jsonb_agg(t ORDER BY id) FROM gateway_tasks t),
		(SELECT jsonb_agg(a ORDER BY id) FROM gateway_attempts a),
		(SELECT count(*) FROM gateway_tool_grants),
		(SELECT count(*) FROM gateway_model_calls),
		(SELECT count(*) FROM gateway_model_ledger),
		(SELECT count(*) FROM gateway_task_charges),
		(SELECT count(*) FROM gateway_evaluation_runs),
		(SELECT count(*) FROM gateway_evaluation_model_calls),
		(SELECT count(*) FROM gateway_workbench_dispatches),
		(SELECT jsonb_agg(r ORDER BY workspace_id,project_id,group_id,publication_revision) FROM gateway_workbench_round_robin r))`).Scan(&raw)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

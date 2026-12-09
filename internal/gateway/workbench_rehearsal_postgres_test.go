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
	legacy := Scope{ProjectID: "pw09-legacy", WorkspaceID: "lab"}
	otherLegacy := Scope{ProjectID: "pw09-legacy", WorkspaceID: "other-lab"}
	production := Scope{ProjectID: "pw09-legacy", WorkspaceID: "production"}
	scope := Scope{ProjectID: "pw09-project", WorkspaceID: "pw09-team"}
	otherScope := Scope{ProjectID: "pw09-other", WorkspaceID: "pw09-other-team"}
	productionScope := Scope{ProjectID: "pw09-production", WorkspaceID: "pw09-team"}
	const author, reviewer, writer, reader = "rehearsal-author", "rehearsal-reviewer", "rehearsal-writer", "rehearsal-reader"
	read := []string{workbenchEvaluate}
	run := []string{workbenchEvaluate, workbenchEvaluate}
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		author:   {{Role: workbenchSuperadmin, Permissions: run}},
		reviewer: {{Role: workbenchSuperadmin}},
		writer:   {{Role: workbenchSuperadmin, Scope: legacy, Permissions: run}, {Role: workbenchSuperadmin, Scope: otherLegacy, Permissions: read}},
		reader:   {{Role: workbenchSuperadmin, Scope: legacy, Permissions: read}},
	})
	admin.EvaluationScopes = []Scope{{WorkspaceID: otherLegacy.WorkspaceID, ProjectID: legacy.ProjectID}}
	f, peer := base.withReleaseAdmin(admin), base.withReleaseAdmin(admin)
	const primary, backup = "pw09-primary", "pw09-backup"
	const primaryAlias, backupAlias = "assist", "assist-backup"
	policy := basicPolicy(legacy.WorkspaceID, otherLegacy.WorkspaceID, production.WorkspaceID)
	policy.ModelIDs, policy.ModelRequestBudget = []string{primaryAlias, backupAlias}, 8
	f.project(legacy.ProjectID, policy, policy)
	pw07Map(t, f, legacy, scope)
	pw07Map(t, f, otherLegacy, otherScope)
	pw07Map(t, f, production, productionScope)
	grantPath := "/admin/workbench/workspaces/" + scope.WorkspaceID + "/provider-grants/"
	upstream := &providerTestSource{}
	provider := httptest.NewServer(upstream)
	t.Cleanup(provider.Close)
	for _, member := range []struct{ id, alias string }{{primary, primaryAlias}, {backup, backupAlias}} {
		path := providerAdminPath + "/" + member.id
		f.want(200, "PUT", path, testAdmin, "", map[string]any{
			"kind": providerOpenAI, "name": member.id, "endpoint": provider.URL + "/v1", "enabled": true,
			"expected_version": 0, "credential": providerTestCredential,
		})
		f.want(200, "POST", path+"/sync", testAdmin, "", nil)
		f.releaseWant(200, "PUT", grantPath+member.id, author, map[string]bool{"enabled": true})
		model := unpack[Model](t, f.want(200, "PUT", "/admin/projects/"+legacy.ProjectID+"/models/"+member.alias, testAdmin, "", map[string]any{
			"name": member.alias, "enabled": true, "provider_model": ProviderModelRef{ProviderID: member.id, ModelID: "summary-v1"},
		}))
		if member.id == primary {
			ea6Price(f, model, routeGateway, primaryModelRoute, "", 5)
		}
		f.want(201, "POST", "/admin/company-agents", testAdmin, "", map[string]any{
			"id": member.id, "name": member.id, "enabled": true, "capability": "work", "model_route": routeGateway,
			"model_id": member.alias, "model_requests": 1, "tools": []string{"records.read"},
			"pricing": AgentPricing{Kind: "fixed", AmountMinor: 150, Currency: "TWD"},
		})
		f.assignAgent(legacy.ProjectID, legacy.WorkspaceID, member.id)
	}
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

	// Leave a queued production task whose revoked key would trigger ordinary request maintenance.
	f.addAgent("production-agent", "work", routeNone, 0)
	f.assignAgent(production.ProjectID, production.WorkspaceID, "production-agent")
	key := f.key(production.ProjectID, production.WorkspaceID)
	productionTask := f.submit(key.Token, WorkbenchTaskSubmission{
		Target: WorkbenchTaskTarget{Type: "agent", ID: "production-agent"},
		Input:  json.RawMessage(`{}`), IdempotencyKey: "existing-production-task",
	})
	db := f.releaseDB()
	releaseExec(t, db, `UPDATE gateway_keys SET revoked_at=clock_timestamp() WHERE id=$1`, key.Key.ID)
	releaseExec(t, db, `INSERT INTO gateway_workbench_round_robin (workspace_id,project_id,group_id,publication_revision,next_index)
		VALUES ($1,$2,$3,$4,1)`, scope.WorkspaceID, scope.ProjectID, balanced, revision)
	before := rehearsalBusinessState(t, db)

	path := rehearsalTestPath(scope)
	f.releaseWant(200, "GET", path+"/targets", writer, nil)
	readCatalog := unpack[struct {
		CanRun bool `json:"can_run"`
	}](t, f.releaseWant(200, "GET", path+"/targets", reader, nil))
	if readCatalog.CanRun {
		t.Fatal("read grant made the rehearsal executable")
	}
	body := workbenchRehearsalRequest{Target: WorkbenchTarget{Type: "group", ID: ordered}, PublicationRevision: revision,
		Fault: "first_connect_timeout", IdempotencyKey: "fallback"}
	checkFault(t, f.want(403, "POST", path+"/runs", testAdmin, "", body), "forbidden")
	checkFault(t, f.releaseWant(403, "POST", path+"/runs", reader, body), "forbidden")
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
		first.Candidates[1].Snapshot.ModelID != "summary-v1" || first.Candidates[1].Snapshot.CompanyRevision != 1 ||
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
		unknown.ID, legacy.ProjectID, legacy.WorkspaceID, revision, ordered).Scan(&auditActor, &auditResult, &auditReason); err != nil ||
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
	ea5Budget(f, legacy.ProjectID, "TWD", "month", "hard", "0", "69")
	blocked := start(chain, "first_connect_timeout", "hard-cost")
	assertRehearsalOutcomes(t, blocked, "blocked", "blocked", "not_reached")
	if blocked.ReasonCode != errCostBudget.Code || blocked.Candidates[0].InjectedFault != "" {
		t.Fatalf("fault was applied to a budget-blocked candidate: %+v", blocked)
	}
	ea5Budget(f, legacy.ProjectID, "TWD", "month", "shadow", "0", "69")
	f.releaseWant(200, "PUT", grantPath+primary, author, map[string]bool{"enabled": false})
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

func rehearsalTestPath(scope Scope) string {
	return "/admin/workbench/workspaces/" + scope.WorkspaceID + "/projects/" + scope.ProjectID + "/rehearsals"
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

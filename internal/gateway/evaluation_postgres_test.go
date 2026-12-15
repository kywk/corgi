package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const evaluationAgentID = "evaluation-fixture"
const evaluationCatalogPath = "/admin/company-agents/" + evaluationAgentID
const evaluationPublicationPath = "/admin/workspaces/alpha/projects/" + fixtureEvaluation + "/publication"
const evaluationPath = evaluationPublicationPath + "/agents/" + evaluationAgentID + "/evaluation"
const evaluationSiblingPath = "/admin/workspaces/alpha/projects/" + fixtureSibling + "/publication/agents/" + evaluationAgentID + "/evaluation"
const evaluationModelID = "shared-model"

func evaluationFixture(t *testing.T) (fixture, *Gateway, *atomic.Int64, ReleaseDraft) {
	t.Helper()
	f := newPostgresFixture(t)
	scope := Scope{WorkspaceID: "alpha", ProjectID: fixtureEvaluation}
	sibling := Scope{WorkspaceID: "alpha", ProjectID: fixtureSibling}
	grants := map[string][]RoleAssignment{
		"evaluation-writer":  {{Role: workbenchSuperadmin}},
		"evaluation-peer":    {{Role: workbenchSuperadmin}},
		"evaluation-reader":  {{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "alpha"}}},
		"evaluation-revoked": {{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: "alpha"}}},
		"evaluation-other":   {{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "beta"}}},
	}
	admin := releaseTestAdmin(grants)
	admin.EvaluationScopes = []Scope{scope, sibling}
	g := openEnterprise(t, f.config, admin)
	server := httptest.NewServer(g.Handler())
	t.Cleanup(server.Close)
	f.base = server.URL
	policy := basicPolicy()
	policy.ModelIDs = []string{evaluationModelID}
	f.project(scope.WorkspaceID, policy, policy, scope.ProjectID, sibling.ProjectID, fixtureProduction)
	db := f.releaseDB()

	calls := new(atomic.Int64)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var payload struct {
			Model    string            `json:"model"`
			Max      int               `json:"max_completion_tokens"`
			Stream   *bool             `json:"stream"`
			Store    *bool             `json:"store"`
			Messages []map[string]any  `json:"messages"`
			Tools    []json.RawMessage `json:"tools"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil || payload.Max != 80 ||
			len(payload.Messages) < 2 || len(payload.Tools) != 1 || payload.Stream == nil || *payload.Stream ||
			payload.Store == nil || *payload.Store {
			t.Error("isolated provider did not receive the bounded Chat Worker protocol")
			http.Error(w, "invalid fixture request", 400)
			return
		}
		candidate := r.URL.Path == "/candidate/chat/completions"
		system, _ := payload.Messages[0]["content"].(string)
		user, _ := payload.Messages[1]["content"].(string)
		if payload.Model != evaluationModelID || strings.Contains(user, "frozen context") || !strings.Contains(user, "synthetic input") ||
			!strings.Contains(user, "evaluation-skill") || !strings.Contains(system, "standard_resources") ||
			(candidate && !strings.Contains(user, "candidate harness")) ||
			(!candidate && (r.URL.Path != "/baseline/chat/completions" || !strings.Contains(user, "baseline harness"))) {
			t.Error("isolated provider saw the wrong Agent configuration or test input")
		}
		w.Header().Set("Content-Type", "application/json")
		if len(payload.Messages) == 2 {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"tool-1","type":"function","function":{"name":"read_record","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":11,"completion_tokens":3}}`)
			return
		}
		if len(payload.Messages) != 4 || payload.Messages[3]["role"] != "tool" ||
			payload.Messages[3]["content"] != `{"value":"fixture-only"}` {
			t.Error("the Chat Worker did not execute the saved tool substitute")
		}
		output := "original result"
		if candidate {
			output = "improved result"
		}
		if strings.Contains(user, "partial usage") && candidate {
			fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":19}}`, output)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q},"finish_reason":"stop"}],"usage":{"prompt_tokens":19,"completion_tokens":2}}`, output)
	}))
	t.Cleanup(provider.Close)
	for _, binding := range []struct{ id, endpoint, currency string }{
		{"evaluation-baseline", provider.URL + "/baseline", "TWD"},
		{"evaluation-candidate", provider.URL + "/candidate", "JPY"},
	} {
		credential, err := g.sealCredential(providerCredentialScope, binding.id, "evaluation-fixture")
		if err != nil {
			t.Fatal(err)
		}
		ref := ProviderModelRef{ProviderID: binding.id, ModelID: evaluationModelID}
		seedReleaseProvider(t, db, ref, providerOpenAI, binding.endpoint, credential, scope.WorkspaceID)
		releaseExec(t, db, `INSERT INTO gateway_model_prices
			(provider_id,model_id,model_version,model_route,route_key,version,effective_at,currency,
			 input_micros_per_token,output_micros_per_token,input_token_limit,output_token_limit,output_limit_field,binding_sha256)
			VALUES ($1,$2,1,'gateway',$3,1,clock_timestamp()-interval '1 hour',$4,2000,3000,4096,80,'max_completion_tokens','')`,
			binding.id, evaluationModelID, primaryModelRoute, binding.currency)
	}
	original := CompanyAgent{ID: evaluationAgentID, companyAgentConfig: companyAgentConfig{
		Name: "版本試跑測試 Agent", Enabled: true, Capability: "work", ModelRoute: routeGateway,
		ProviderID: "evaluation-baseline", ModelID: evaluationModelID, ModelRequests: 2,
		Tools: []string{"records.read"}, Harness: "baseline harness", Skills: []string{"evaluation-skill"},
		Pricing: AgentPricing{Kind: "fixed", Currency: "TWD", AmountMinor: 250},
	}}
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", original)
	assignment := releaseProjectPath(scope) + "/agents/" + evaluationAgentID
	f.want(200, "PUT", assignment, testAdmin, "", map[string]bool{"allow_project_customization": false})
	const author, peer = "evaluation-writer", "evaluation-peer"
	settings := workbenchPublicationSettings{
		DirectAgentIDs: []string{evaluationAgentID},
		Agents:         map[string]workbenchAgentPin{evaluationAgentID: {CompanyRevision: 1, AssignmentRevision: 1}},
		Groups: map[string]workbenchGroup{"eval-group": {
			WorkbenchGroupRoute: WorkbenchGroupRoute{Strategy: "ordered", AgentIDs: []string{evaluationAgentID}},
			Resources:           workbenchResourceMounts{Skills: []workbenchResourceMount{pw07Private("test-skill")}},
		}},
	}
	baseline := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", evaluationPublicationPath+"/drafts", author,
		releaseBody(0, "baseline", settings)))
	pw07Publish(t, f, baseline, evaluationPublicationPath, author, peer)
	candidate := original.companyAgentConfig
	candidate.ProviderID, candidate.Harness = "evaluation-candidate", "candidate harness"
	catalogDraft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", evaluationCatalogPath+"/drafts", author,
		releaseBody(1, "candidate_model", candidate)))
	pw07Publish(t, f, catalogDraft, evaluationCatalogPath, author, peer)
	settings.Agents[evaluationAgentID] = workbenchAgentPin{CompanyRevision: 2, AssignmentRevision: 2}
	draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", evaluationPublicationPath+"/drafts", author,
		releaseBody(1, "candidate", settings)))
	return f, g, calls, draft
}

func evaluationTestCase(id, input string) evaluationCase {
	var test evaluationCase
	raw := fmt.Sprintf(`{"case_id":%q,"title":"合成回歸案例","input_kind":"synthetic","input":{"text":%q},
		"match":"equals","expected":"improved result","tool_fixtures":[{"id":"records.read","name":"read_record",
		"description":"Read synthetic record","parameters":{"type":"object"},"response":{"value":"fixture-only"}}]}`, id, input)
	if err := json.Unmarshal([]byte(raw), &test); err != nil {
		panic(err)
	}
	return test
}

func waitEvaluation(t *testing.T, f fixture, id string) evaluationDetail {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		detail := unpack[evaluationDetail](t, f.releaseWant(200, "GET", evaluationPath+"/runs/"+id, "evaluation-reader", nil))
		if detail.FinishedAt != nil {
			return detail
		}
	}
	t.Fatal("evaluation did not finish")
	return evaluationDetail{}
}

func TestPostgresEvaluation(t *testing.T) {
	f, g, calls, draft := evaluationFixture(t)
	writer, reader := "evaluation-writer", "evaluation-reader"
	request := evaluationRequest{
		SuiteRevision: 1, Baseline: evaluationVersion{Revision: 1},
		Candidate:       evaluationVersion{DraftID: draft.DraftID, DraftVersion: draft.DraftVersion},
		WorkbenchTarget: WorkbenchTarget{Type: "agent", ID: evaluationAgentID},
	}
	save := func(revision int, tests ...evaluationCase) map[string]any {
		return map[string]any{"expected_suite_revision": revision, "cases": tests}
	}
	preview := func(body evaluationRequest) map[string]json.RawMessage {
		t.Helper()
		return unpack[map[string]json.RawMessage](t, f.releaseWant(200, "POST", evaluationPath+"/quotes", writer, body))
	}
	getToken := func(quote map[string]json.RawMessage) map[string]json.RawMessage {
		return map[string]json.RawMessage{"quote_token": quote["quote_token"]}
	}
	options := f.releaseWant(200, "GET", evaluationCatalogPath+"/evaluation", writer, nil)
	if !strings.Contains(string(options.body), `"project_id":"`+fixtureEvaluation+`"`) || !strings.Contains(string(options.body), `"can_run":true`) {
		t.Fatal("evaluation options did not include the configured Project")
	}
	f.want(403, "GET", evaluationCatalogPath+"/evaluation", testAdmin, "", nil)
	f.releaseWant(403, "GET", evaluationPath+"/suite", "evaluation-revoked", nil)
	f.releaseWant(404, "GET", evaluationPath+"/suite", "evaluation-other", nil)
	f.releaseWant(404, "GET", evaluationSiblingPath+"/suite", writer, nil)
	f.releaseWant(403, "PUT", evaluationPath+"/suite", "evaluation-revoked", save(0))
	f.releaseWant(403, "POST", evaluationPath+"/quotes", "evaluation-revoked", request)

	first := evaluationTestCase("known", "synthetic input")
	second := evaluationTestCase("unknown", "synthetic input with partial usage")
	suite := unpack[evaluationSuite](t, f.releaseWant(200, "PUT", evaluationPath+"/suite", writer, save(0, first, second)))
	reload := unpack[evaluationSuite](t, f.releaseWant(200, "GET", evaluationPath+"/suite", reader, nil))
	if suite.ID == "" || suite.Revision != 1 || !reflect.DeepEqual(suite, reload) {
		t.Fatal("saved suite was not preserved")
	}
	f.releaseWant(409, "PUT", evaluationPath+"/suite", writer, save(0, first))
	oldQuote := preview(request)

	db := f.releaseDB()
	const taskID = "ordinary-task"
	seedReleaseTask(t, db, Scope{WorkspaceID: "alpha", ProjectID: fixtureProduction}, taskID, nil)

	f.releaseWant(200, "PUT", evaluationPath+"/suite", writer, save(1, first, second))
	checkFault(t, f.releaseWant(409, "POST", evaluationPath+"/runs", writer, getToken(oldQuote)), "evaluation_quote_stale")
	request.SuiteRevision = 2
	quote := preview(request)
	ceilings := unpack[[]evaluationMoney](t, wireResponse{body: quote["cost_ceiling"]})
	if calls.Load() != 0 || len(ceilings) != 2 || ceilings[0].Currency != "JPY" || ceilings[1].Currency != "TWD" ||
		ceilings[0].AmountMinor != "34" || ceilings[0].AmountMicros != "33728000" {
		t.Fatal("the preview did not calculate independent currency ceilings before dispatch")
	}
	checkFault(t, f.releaseWant(409, "POST", evaluationPath+"/runs", "evaluation-peer", getToken(quote)), "evaluation_quote_stale")
	run := unpack[evaluationRun](t, f.releaseWant(202, "POST", evaluationPath+"/runs", writer, getToken(quote)))
	f.releaseWant(200, "PATCH", evaluationPublicationPath+"/drafts/"+draft.DraftID, writer, map[string]any{
		"expected_draft_version": draft.DraftVersion, "change_reason_code": "edit_after_acceptance",
	})
	replay := unpack[evaluationRun](t, f.releaseWant(202, "POST", evaluationPath+"/runs", writer, getToken(quote)))
	if run.ID == "" || run.ID != replay.ID || run.Kind != "evaluation" || run.RequestedBy != writer {
		t.Fatal("the confirmed quote did not return one attributed evaluation")
	}
	result := waitEvaluation(t, f, run.ID)
	if result.Status != "completed" || result.SuiteRevision != 2 || len(result.Cases) != 2 ||
		result.Baseline.Revision != 1 || result.Candidate.DraftVersion != draft.DraftVersion || calls.Load() != 8 ||
		result.Cases[0].Baseline.Summary != "original result" || result.Cases[0].Candidate.Summary != "improved result" ||
		result.Cases[0].Baseline.Outcome != "failed" || result.Cases[0].Candidate.Outcome != "passed" ||
		result.Impact == nil || result.Impact.Improved != 2 || result.Impact.Comparable != 2 {
		t.Fatal("the two pinned Agent versions did not produce the expected paired outcomes")
	}
	twd := result.Costs[1]
	if twd.Currency != "TWD" || twd.EstimatedCost == nil || twd.EstimatedCost.AmountMicros != "150000" ||
		result.Costs[0].Currency != "JPY" || result.Costs[0].UnknownCalls != 1 || result.Costs[0].EstimatedCost != nil ||
		result.Costs[0].KnownCost == nil || result.Costs[0].KnownCost.AmountMicros != "106000" ||
		result.Costs[0].PendingCeiling == nil || result.Costs[0].PendingCeiling.AmountMicros != "8432000" {
		t.Fatal("metered evaluation costs or unknown usage were incorrectly attributed")
	}
	if result.Baseline.ProviderID != "evaluation-baseline" || result.Candidate.ProviderID != "evaluation-candidate" ||
		result.Baseline.ModelID != evaluationModelID || result.Candidate.ModelID != evaluationModelID {
		t.Fatal("evaluation did not preserve both Provider/Model bindings")
	}
	f.releaseWant(404, "GET", evaluationSiblingPath+"/runs/"+run.ID, reader, nil)
	var tasks, charges, modelUsed, evaluationCalls, auditEvents int
	err := db.QueryRow(`SELECT (SELECT count(*) FROM gateway_tasks), (SELECT count(*) FROM gateway_model_ledger),
		(SELECT model_used FROM gateway_projects WHERE workspace_id='alpha' AND id='`+fixtureProduction+`'), (SELECT count(*) FROM gateway_evaluation_model_calls),
		(SELECT count(DISTINCT action) FROM gateway_audit WHERE request_id=$1)`, run.ID).
		Scan(&tasks, &charges, &modelUsed, &evaluationCalls, &auditEvents)
	if err != nil || tasks != 1 || charges != 0 || modelUsed != 0 || evaluationCalls != 8 || auditEvents != 4 {
		t.Fatalf("unexpected isolated records: tasks=%d, production ledger=%d, production model use=%d, evaluation calls=%d, audit actions=%d (%v)",
			tasks, charges, modelUsed, evaluationCalls, auditEvents, err)
	}

	releaseExec(t, db, "UPDATE gateway_evaluation_runs SET expires_at=now()-interval '1 hour' WHERE id=$1", run.ID)
	releaseExec(t, db, "UPDATE gateway_evaluation_suites SET expires_at=now()-interval '1 hour' WHERE revision=1")
	if err := g.maintainEvaluations(context.Background()); err != nil {
		t.Fatal(err)
	}
	expired := waitEvaluation(t, f, run.ID)
	if !expired.ContentExpired || expired.Cases[0].Candidate.Summary != "" || expired.Cases[0].Title != "" ||
		expired.Cases[0].Candidate.Outcome != "passed" || expired.Costs[1].EstimatedCost.AmountMicros != "150000" {
		t.Fatal("expiry did not redact content and preserve outcomes and cost")
	}
	var retained int
	if err := db.QueryRow(`SELECT (SELECT count(*) FROM gateway_evaluation_runs WHERE execution_ciphertext IS NOT NULL) +
		(SELECT count(*) FROM gateway_evaluation_results WHERE summary_ciphertext IS NOT NULL) +
		(SELECT count(*) FROM gateway_evaluation_suites WHERE revision=1 AND cases_ciphertext IS NOT NULL)`).Scan(&retained); err != nil || retained != 0 {
		t.Fatal("expired content remained in evaluation storage")
	}
	// Simulate an expired lease with a dispatch that may have reached the provider.
	const orphan = "interrupted-evaluation-fixture"
	releaseExec(t, db, `INSERT INTO gateway_evaluation_runs
		(id,project_id,workspace_id,agent_id,suite_revision,requested_by,quote_hash,definition,status,created_at,deadline,expires_at)
		SELECT $2,project_id,workspace_id,agent_id,suite_revision,requested_by,$3,definition,'running',
			created_at,now()-interval '1 hour',now()-interval '1 minute'
		FROM gateway_evaluation_runs WHERE id=$1`, run.ID, orphan, tokenHash(orphan))
	releaseExec(t, db, `INSERT INTO gateway_evaluation_results (run_id,case_id,case_order,side,outcome,reason_code)
		SELECT $2,case_id,case_order,side,CASE WHEN side='baseline' THEN outcome END,CASE WHEN side='baseline' THEN reason_code END
		FROM gateway_evaluation_results WHERE run_id=$1`, run.ID, orphan)
	releaseExec(t, db, `INSERT INTO gateway_evaluation_model_calls
		(run_id,case_id,side,round,currency,max_cost_micros,started_at,status,reason_code)
		VALUES ($1,'known','candidate',0,'JPY',8432000,now()-interval '1 hour','started','provider_in_flight')`, orphan)
	if err := g.maintainEvaluations(context.Background()); err != nil {
		t.Fatal(err)
	}
	interrupted := waitEvaluation(t, f, orphan)
	if interrupted.Status != "interrupted" || interrupted.Cases[0].Baseline.Outcome != "failed" ||
		interrupted.Cases[0].Candidate.Outcome != "skipped" || interrupted.Costs[0].UnknownCalls != 1 ||
		interrupted.Costs[0].PendingCeiling.AmountMicros != "8432000" || calls.Load() != 8 {
		t.Fatal("recovery lost completed evidence or replayed a possibly billed request")
	}
	t.Logf("verified two pinned versions, %d provider calls, TWD 150000 micros, JPY pending usage, isolated storage, audit, retention and interruption recovery", calls.Load())
}

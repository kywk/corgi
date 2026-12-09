package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const evaluationAgentID = "evaluation-fixture"
const evaluationCatalogPath = "/admin/company-agents/" + evaluationAgentID
const evaluationPath = "/admin/projects/alpha/workspaces/evaluation/agents/" + evaluationAgentID + "/evaluation"

func evaluationFixture(t *testing.T) (fixture, *Gateway, *atomic.Int64, ReleaseDraft) {
	t.Helper()
	f := newPostgresFixture(t)
	scope := Scope{WorkspaceID: "evaluation", ProjectID: "alpha"}
	grants := map[string][]Grant{
		"evaluation-writer":  {{Role: RolePlatformAdmin, Permissions: []string{PermissionEvaluationRead, PermissionEvaluationRun}}},
		"evaluation-peer":    {{Role: RolePlatformAdmin, Permissions: []string{PermissionEvaluationRead, PermissionEvaluationRun}}},
		"evaluation-reader":  {{Role: RolePlatformAdmin, Permissions: []string{PermissionEvaluationRead}}},
		"evaluation-revoked": {{Role: RolePlatformAdmin}},
		"evaluation-other": {{Role: RolePlatformAdmin},
			{Role: RolePlatformAdmin, Scope: Scope{WorkspaceID: "qa", ProjectID: "alpha"}, Permissions: []string{PermissionEvaluationRead, PermissionEvaluationRun}}},
	}
	admin := releaseTestAdmin(grants)
	admin.EvaluationScopes = []Scope{scope}
	g := openEnterprise(t, f.config, admin)
	static := http.NewServeMux()
	static.Handle("/v1/", g.Handler())
	static.Handle("/", http.FileServer(http.Dir("../../ui/admin/dist")))
	server := httptest.NewServer(static)
	t.Cleanup(server.Close)
	f.base = server.URL
	policy := basicPolicy("qa", scope.WorkspaceID)
	policy.ModelIDs = []string{"assist", "compare"}
	f.project("alpha", policy, policy)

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
		candidate := payload.Model == "fixture-candidate"
		system, _ := payload.Messages[0]["content"].(string)
		user, _ := payload.Messages[1]["content"].(string)
		if strings.Contains(user, "frozen context") || !strings.Contains(user, "synthetic input") ||
			!strings.Contains(user, "evaluation-skill") ||
			(candidate && !strings.Contains(system, "candidate harness")) ||
			(!candidate && (payload.Model != "fixture-baseline" || !strings.Contains(system, "baseline harness"))) {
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
	for _, binding := range []struct{ id, name, currency string }{
		{"assist", "fixture-baseline", "TWD"}, {"compare", "fixture-candidate", "JPY"},
	} {
		path := "/admin/projects/alpha/models/" + binding.id
		f.want(200, "PUT", path, testAdmin, "", map[string]any{
			"name": binding.name, "endpoint": provider.URL, "model": binding.name, "enabled": true,
			"credential": "evaluation-local-fixture",
		})
		f.want(200, "POST", path+"/prices", testAdmin, "", map[string]any{
			"model_version": 1, "model_route": routeGateway, "version": 1, "effective_at": time.Now().UTC().Add(-time.Hour),
			"currency": binding.currency, "input_micros_per_token": "2000", "output_micros_per_token": "3000",
			"input_token_limit": 4096, "output_token_limit": 80, "output_limit_field": "max_completion_tokens",
		})
	}
	original := companyAgentConfig{
		Name: "版本試跑測試 Agent", Enabled: true, Capability: "work", ModelRoute: routeGateway, ModelID: "assist", ModelRequests: 2,
		Tools: []string{"records.read"}, Harness: "baseline harness", Skills: []string{"evaluation-skill"},
		Pricing: AgentPricing{Kind: "fixed", Currency: "TWD", AmountMinor: 250},
	}
	f.want(201, "POST", "/admin/company-agents", testAdmin, "", struct {
		ID string `json:"id"`
		companyAgentConfig
	}{evaluationAgentID, original})
	f.addAgent("production-agent", "work", routeNone, 0)
	f.want(200, "PATCH", "/admin/company-agents/production-agent", testAdmin, "", map[string]any{
		"pricing": AgentPricing{Kind: "fixed", AmountMinor: 50, Currency: "TWD"},
	})
	f.assignAgent("alpha", "qa", "production-agent")
	f.releaseWant(200, "PUT", "/admin/release-governance", "evaluation-writer", map[string]bool{"enabled": true})
	candidate := original
	candidate.ModelID, candidate.Harness = "compare", "candidate harness"
	draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", evaluationCatalogPath+"/drafts", "evaluation-writer",
		releaseBody(1, "evaluation_candidate", candidate)))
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
		Candidate: evaluationVersion{DraftID: draft.DraftID, DraftVersion: draft.DraftVersion},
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
	options := f.releaseWant(200, "GET", evaluationCatalogPath+"/evaluation", reader, nil)
	if !strings.Contains(string(options.body), `"workspace_id":"evaluation"`) || !strings.Contains(string(options.body), `"can_run":false`) {
		t.Fatal("reader did not receive the expected scoped options")
	}
	f.want(403, "GET", evaluationCatalogPath+"/evaluation", testAdmin, "", nil)
	f.releaseWant(403, "GET", evaluationPath+"/suite", "evaluation-revoked", nil)
	f.releaseWant(404, "GET", evaluationPath+"/suite", "evaluation-other", nil)
	f.releaseWant(404, "GET", strings.Replace(evaluationPath, "/evaluation/agents", "/qa/agents", 1)+"/suite", writer, nil)
	f.releaseWant(403, "PUT", evaluationPath+"/suite", reader, save(0))
	f.releaseWant(403, "POST", evaluationPath+"/quotes", reader, request)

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
	ordinary := f.key("alpha", RoleProject, "qa").Token
	node := f.node("production-worker", "self_managed", "alpha")
	taskID := f.submit(ordinary, submitTask{WorkspaceID: "qa", AgentID: "production-agent", Input: first.Input, IdempotencyKey: "ordinary"})
	assignment := f.claim(200, "production-worker", node, "ordinary-claim")
	f.finish(200, "production-worker", node, assignment, "succeeded", "fixture:ordinary")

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
	f.releaseWant(200, "PATCH", evaluationCatalogPath+"/drafts/"+draft.DraftID, writer, map[string]any{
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
	// Take both bounds from PostgreSQL. Once the evaluation has finished, the
	// production Workspace is a control for the same window at Project scope.
	var window statisticsWindow
	if err := db.QueryRow("SELECT created_at, clock_timestamp() FROM gateway_tasks WHERE id=$1", taskID).
		Scan(&window.From, &window.Before); err != nil {
		t.Fatal(err)
	}
	asUTC(&window.From)
	asUTC(&window.Before)
	if result.CreatedAt.Before(window.From) || !result.FinishedAt.Before(window.Before) {
		t.Fatal("the statistics window did not include the completed evaluation")
	}
	query := "project_id=alpha&" + statisticsWindowParams(window).Encode()
	production := unpack[adminStatistics](t, f.want(200, "GET", "/admin/statistics?"+query+"&workspace_id=qa", testAdmin, "", nil))
	if production.Current.Tasks.TaskCount != 1 || production.Current.Tasks.ActiveWorkspaces != 1 ||
		production.Current.Tasks.FirstWait.SampleCount != 1 || production.Current.Tasks.Succeeded != 1 || len(production.Current.Costs) != 1 {
		t.Fatal("the statistics window did not include the ordinary task and its charge")
	}
	project := unpack[adminStatistics](t, f.want(200, "GET", "/admin/statistics?"+query, testAdmin, "", nil))
	costs := ea5Costs(t, f, query).Entries
	if !reflect.DeepEqual(production.Current, project.Current) || !reflect.DeepEqual(production.ByAgent, project.ByAgent) ||
		!reflect.DeepEqual(production.ByDay, project.ByDay) ||
		len(costs) != 1 || costs[0].TaskID != taskID {
		t.Fatal("the Project included evaluation data in production statistics, trends, or the cost drill-down")
	}
	var tasks, charges, modelUsed, evaluationCalls, auditEvents int
	err := db.QueryRow(`SELECT (SELECT count(*) FROM gateway_tasks), (SELECT count(*) FROM gateway_model_ledger),
		(SELECT model_used FROM gateway_projects WHERE id='alpha'), (SELECT count(*) FROM gateway_evaluation_model_calls),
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
	t.Logf("verified two pinned versions, %d provider calls, TWD 150000 micros, JPY pending usage, production statistics in a fixed PostgreSQL window, audit, retention and interruption recovery", calls.Load())
}

func TestPostgresEvaluationBrowser(t *testing.T) {
	python := os.Getenv("GATEWAY_EVALUATION_PLAYWRIGHT")
	if python == "" {
		t.Skip("set GATEWAY_EVALUATION_PLAYWRIGHT to a Python executable with Playwright")
	}
	if _, err := os.Stat("../../ui/admin/dist/index.html"); err != nil {
		t.Fatal("build ui before the evaluation browser test")
	}
	f, _, calls, draft := evaluationFixture(t)
	cmd := exec.Command(python, "-B", filepath.Join("testdata", "evaluation_browser.py"), f.base, draft.DraftID)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Playwright failed (%v):\n%s", err, output)
	}
	if calls.Load() != 4 {
		t.Fatal("browser confirmation did not execute exactly two versions with one tool round each")
	}
	t.Logf("%s", output)
}

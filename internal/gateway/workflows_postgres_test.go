package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/testdb"
)

const workflowFixtureSecret = "synthetic-document-body"

func ea7AdminConfig() AdminConfig {
	scope := Scope{WorkspaceID: "alpha"}
	approval := RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: scope}
	release := releaseTestAdmin(map[string][]RoleAssignment{policyTestAuthor: superadmin, policyTestReviewer: superadmin})
	return AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		actor := r.Header.Get("X-EA7-Actor")
		switch actor {
		case "manager", "alice", "other-manager":
			return AdminIdentity{Actor: Actor{Kind: "human", ID: actor}, Assignments: []RoleAssignment{approval}}, nil
		case "wrong-scope":
			outside := approval
			outside.Scope.WorkspaceID = "beta"
			return AdminIdentity{Actor: Actor{Kind: "human", ID: "manager"}, Assignments: []RoleAssignment{outside}}, nil
		case "no-permission":
			return AdminIdentity{Actor: Actor{Kind: "human", ID: "manager"}, Assignments: []RoleAssignment{{Role: workbenchBusinessManager, Scope: scope}}}, nil
		case "operator":
			return AdminIdentity{Actor: Actor{Kind: "human", ID: actor}, Assignments: []RoleAssignment{{Role: workbenchBusinessManager, Scope: scope}}}, nil
		case "auditor":
			return AdminIdentity{Actor: Actor{Kind: "human", ID: actor}, Assignments: []RoleAssignment{{Role: workbenchAudit, Scope: scope}}}, nil
		default:
			return release.Identity(r)
		}
	}}
}

func startEA7(f *fixture) func() {
	f.t.Helper()
	admin := ea7AdminConfig()
	admin.AgentResourcePolicyHostApprovals = f.resourceHosts
	app, err := OpenWithAdmin(context.Background(), f.config, admin)
	if err != nil {
		f.t.Fatal(err)
	}
	server := httptest.NewServer(app.Handler())
	close := sync.OnceFunc(func() {
		server.Close()
		if err := app.Close(); err != nil {
			f.t.Error(err)
		}
	})
	f.t.Cleanup(close)
	f.base, f.app = server.URL, app
	return close
}

func approveWorkflowAgents(f fixture, scope Scope, key issuedKey, agents ...CompanyAgentSnapshot) {
	f.t.Helper()
	for _, agent := range agents {
		approvedBinding(f.t, f.app, testdb.BindingTarget{
			WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID,
			LineageID: key.Key.LineageID, Alias: agent.AgentID, RequiredTools: agent.Tools,
		})
	}
}

func ea7Agents() []CompanyAgentSnapshot {
	parent := consumerFixtureSnapshot("workflow-parent", "work", 3)
	draft := consumerFixtureSnapshot("handoff-draft", "work", 1)
	parent.Tools, draft.Tools = []string{"records.read"}, []string{"records.read"}
	return []CompanyAgentSnapshot{parent, consumerFixtureSnapshot("document-summary", "work", 1), draft}
}

func publishEA7(f fixture, scope Scope, agents []CompanyAgentSnapshot) string {
	f.t.Helper()
	ids := make([]string, len(agents))
	for i, a := range agents {
		ids[i] = a.AgentID
	}
	publishResourceTestAgents(f.t, f, scope, 0, ids...)
	key := f.key(scope.WorkspaceID, scope.ProjectID)
	approveWorkflowAgents(f, scope, key, agents...)
	return key.Token
}

func ea7Fixtures(t *testing.T) (fixture, func(), string, string) {
	t.Helper()
	return setupEA7(t, "")
}

func setupEA7(t *testing.T, endpoint string, extra ...CompanyAgentSnapshot) (fixture, func(), string, string) {
	t.Helper()
	f := newPostgresFixture(t).withResourceHosts(routeGateway, []Scope{{WorkspaceID: "alpha", ProjectID: fixtureQA}}, "workflow-fixture-node")
	f.config.LeaseTTL = time.Minute
	close := startEA7(&f)
	policy := basicPolicy()
	policy.ModelRequestBudget = 12
	f.project("alpha", policy, policy, fixtureQA, fixtureOps)
	f.project("beta", policy, policy, fixtureQA)
	db := f.releaseDB()
	ref := ProviderModelRef{ProviderID: "fixture-provider", ModelID: "assist"}
	if endpoint != "" {
		model := ea5SetupOpenAIModel(t, f, ref.ProviderID, endpoint, "fixture-ea7-key", ref.ModelID, []string{routeGateway}, nil)
		ea5Price(t, f, model, routeGateway, primaryModelRoute, "TWD", "", 1, time.Now().UTC().Add(-time.Hour), "10", "10", 5)
	}
	for _, workspace := range []string{"alpha", "beta"} {
		seedConsumerModel(t, db, workspace, ref)
	}
	agents := append(ea7Agents(), extra...)
	for _, snapshot := range agents {
		f.addConsumerAgent(snapshot)
		for _, scope := range []Scope{{WorkspaceID: "alpha", ProjectID: fixtureQA}, {WorkspaceID: "alpha", ProjectID: fixtureOps}, {WorkspaceID: "beta", ProjectID: fixtureQA}} {
			seedConsumerAgent(t, db, scope, snapshot.AgentID)
		}
	}
	consumer := publishEA7(f, Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}, agents)
	node := f.node("workflow-fixture-node", "managed", "alpha")
	return f, close, consumer, node
}

func ea7StartBody(key string) startWorkflow {
	limit := int64(3)
	return startWorkflow{WorkflowID: "document-handoff", WorkflowVersion: 7,
		ParentAgentID: "workflow-parent", SummaryAgentID: "document-summary", DraftAgentID: "handoff-draft",
		ApproverID: "manager", ApprovalDeadline: time.Now().UTC().Add(time.Hour),
		ModelRequestLimit: &limit, IdempotencyKey: key}
}

func ea7Dispatch(key string, summary bool) workflowDispatch {
	body := workflowDispatch{WorkflowVersion: 7, IdempotencyKey: key}
	if summary {
		body.Input = json.RawMessage(`{"doc":"` + workflowFixtureSecret + `"}`)
	}
	return body
}

func ea7Read(f fixture, consumer, path string) workflowRun {
	f.t.Helper()
	return unpack[workflowRun](f.t, f.want(200, "GET", path, consumer, "", nil))
}

func ea7Admin(f fixture, code int, method, path, actor string, body any) wireResponse {
	f.t.Helper()
	res, err := f.exchange(method, path, "", "", body, func(r *http.Request) {
		r.Header.Del("X-Test-Host-Session")
		r.Header.Set("X-EA7-Actor", actor)
	})
	if err != nil || res.code != code {
		f.t.Fatalf("%s %s as %s: got %d %s, want %d (%v)", method, path, actor, res.code, res.body, code, err)
	}
	return res
}

func ea7Claim(f fixture, code int, node, key, task string) assignment {
	f.t.Helper()
	out := f.want(code, "POST", "/nodes/workflow-fixture-node/claim", node, "", map[string]string{"request_id": key, "task_id": task})
	if code != 200 {
		return assignment{}
	}
	a := unpack[map[string]assignment](f.t, out)["assignment"]
	f.loadTaskResources("workflow-fixture-node", node, a)
	return a
}

func TestPostgresConsumerLineageWorkflow(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(ea7AdminConfig())
	scope := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
	policy := basicPolicy()
	policy.ModelRequestBudget = 12
	f.project(scope.WorkspaceID, policy, policy, scope.ProjectID, fixtureOps)
	db := f.releaseDB()
	seedConsumerModel(t, db, scope.WorkspaceID, ProviderModelRef{ProviderID: "fixture-provider", ModelID: "assist"})
	agents := []CompanyAgentSnapshot{
		consumerFixtureSnapshot("workflow-parent", "work", 3),
		consumerFixtureSnapshot("document-summary", "work", 1),
		consumerFixtureSnapshot("handoff-draft", "work", 1),
	}
	for _, snapshot := range agents {
		f.addConsumerAgent(snapshot)
		seedConsumerAgent(t, db, scope, snapshot.AgentID)
	}
	owner := seedConsumerKey(t, db, scope, "")
	publishResourceTestAgents(t, f, scope, 0, "workflow-parent", "document-summary", "handoff-draft")
	approveWorkflowAgents(f, scope, owner, agents...)
	original := owner.Token
	const path = "/projects/" + fixtureQA + "/workflow-runs"
	body := ea7StartBody("lineage-workflow")
	invalidBody := struct {
		startWorkflow
		WorkspaceID string `json:"workspace_id"`
	}{body, "ops"}
	checkFault(t, f.want(400, "POST", path, original, "", invalidBody), "invalid_request")
	run := unpack[workflowRun](t, f.want(201, "POST", path, original, "", body))
	runPath := path + "/" + run.ID
	other := seedConsumerKey(t, db, scope, "")
	approveWorkflowAgents(f, scope, other, agents...)
	otherProject := seedConsumerKey(t, db, Scope{WorkspaceID: scope.WorkspaceID, ProjectID: fixtureOps}, "")
	f.want(404, "GET", runPath, other.Token, "", nil)
	f.want(404, "GET", "/projects/"+fixtureOps+"/workflow-runs/"+run.ID, otherProject.Token, "", nil)
	if another := unpack[workflowRun](t, f.want(201, "POST", path, other.Token, "", body)); another.ID == run.ID {
		t.Fatal("workflow replay crossed Key lineages")
	}
	f.want(404, "POST", runPath+"/steps/1/dispatch", other.Token, "", ea7Dispatch("lineage-step", true))
	f.want(401, "GET", runPath, "", "", nil)
	replacement := seedConsumerKey(t, db, scope, owner.Key.LineageID)
	f.want(200, "GET", runPath, replacement.Token, "", nil)
	releaseExec(t, db, "UPDATE gateway_consumers SET actions='{invoke}' WHERE lineage_id=$1 AND workspace_id=$2 AND project_id=$3", owner.Key.LineageID, scope.WorkspaceID, scope.ProjectID)
	t.Run("without_read", func(t *testing.T) {
		scoped := f
		scoped.t = t
		scoped.want(403, "GET", runPath, replacement.Token, "", nil)
	})
	releaseExec(t, db, "UPDATE gateway_consumers SET actions='{invoke,read}' WHERE lineage_id=$1 AND workspace_id=$2 AND project_id=$3", owner.Key.LineageID, scope.WorkspaceID, scope.ProjectID)
	if replay := unpack[workflowRun](t, f.want(200, "POST", path, replacement.Token, "", body)); replay.ID != run.ID {
		t.Fatalf("rotated Key returned workflow %s, want %s", replay.ID, run.ID)
	}
	step := unpack[workflowRun](t, f.want(202, "POST", runPath+"/steps/1/dispatch", replacement.Token, "", ea7Dispatch("lineage-step", true)))
	if step.Steps[0].TaskID == "" {
		t.Fatal("missing summary task")
	}
	t.Run("without_cancel", func(t *testing.T) {
		scoped := f
		scoped.t = t
		scoped.want(403, "POST", runPath+"/cancel", replacement.Token, "", struct{}{})
	})
	f.want(404, "POST", runPath+"/cancel", other.Token, "", struct{}{})
}

func TestPostgresEA7WorkflowReplayRestartAndReconciliation(t *testing.T) {
	f, shutdown, consumer, node := ea7Fixtures(t)
	secondInstance := f
	shutdownSecond := startEA7(&secondInstance)
	body := ea7StartBody("handoff-start")
	run := unpack[workflowRun](t, f.want(201, "POST", "/projects/"+fixtureQA+"/workflow-runs", consumer, "", body))
	replay := unpack[workflowRun](t, secondInstance.want(200, "POST", "/projects/"+fixtureQA+"/workflow-runs", consumer, "", body))
	if replay.ID != run.ID || replay.ParentTaskID != run.ParentTaskID || run.Status != "ready" {
		t.Fatalf("unexpected workflow admission or replay: %+v %+v", run, replay)
	}
	path := "/projects/" + fixtureQA + "/workflow-runs/" + run.ID
	admin := "/admin/workflow-runs/" + run.ID
	summaryPath, draftPath := path+"/steps/1/dispatch", path+"/steps/2/dispatch"
	checkFault(t, f.want(409, "POST", draftPath, consumer, "", ea7Dispatch("early", false)), "invalid_state")
	f.want(404, "POST", path+"/steps/3/dispatch", consumer, "", ea7Dispatch("nested", false))
	f.want(409, "POST", path+"/steps/1/resume", consumer, "",
		map[string]any{"idempotency_key": "parent-resume", "input": nil})
	ea7Claim(f, 204, node, "parent-claim", run.ParentTaskID)

	type dispatchResult struct {
		res wireResponse
		err error
	}
	results := make(chan dispatchResult, 2)
	summary := ea7Dispatch("summary-request", true)
	for _, instance := range []fixture{f, secondInstance} {
		go func() {
			res, err := instance.exchange("POST", summaryPath, consumer, "", summary)
			results <- dispatchResult{res, err}
		}()
	}
	var taskID string
	for range 2 {
		result := <-results
		if result.err != nil || result.res.code != 202 {
			t.Fatalf("duplicate dispatch failed: %+v", result)
		}
		got := unpack[workflowRun](t, result.res).Steps[0].TaskID
		if got == "" || taskID != "" && taskID != got {
			t.Fatalf("workflow replay dispatched two tasks: %q and %q", taskID, got)
		}
		taskID = got
	}
	tasks := unpack[map[string][]Task](t, f.want(200, "GET", "/admin/tasks", testAdmin, "", nil))
	if len(tasks["tasks"]) != 2 {
		t.Fatalf("expected only the parent and one summary task: %+v", tasks)
	}
	changed := summary
	changed.Input = json.RawMessage(`{"doc":"changed"}`)
	checkFault(t, f.want(409, "POST", summaryPath, consumer, "", changed), "idempotency_conflict")
	f.want(409, "POST", summaryPath, consumer, "", ea7Dispatch("second-summary", true))

	a := ea7Claim(f, 200, node, "summary-claim", taskID)
	if !strings.HasPrefix(a.UserID, "principal-") || a.WorkspaceID != "alpha" || a.ProjectID != fixtureQA || len(a.Tools) != 0 || a.ModelRequests != 1 {
		t.Fatalf("summary did not inherit/narrow the parent lease scope: %+v", a)
	}
	p := unpack[Project](t, f.want(200, "GET", "/admin/workspaces/alpha/projects/"+fixtureQA, testAdmin, "", nil))
	if p.ModelRequestsReserved != 1 {
		t.Fatalf("summary bypassed the project reservation: %+v", p)
	}
	f.finish(200, "workflow-fixture-node", node, a, "waiting_input", "fixture:request-for-details")
	approval := map[string]int64{"workflow_version": 7, "approval_version": 2}
	ea7Admin(f, 409, "POST", admin+"/approval", "manager", approval)
	resume := map[string]any{"idempotency_key": "supplement", "input": "synthetic supplement"}
	other := f.key("alpha", fixtureQA).Token
	f.want(404, "POST", path+"/steps/1/resume", other, "", resume)
	ea7Admin(f, 401, "POST", path+"/steps/1/resume", "manager", resume)
	f.want(202, "POST", path+"/steps/1/resume", consumer, "", resume)
	f.want(202, "POST", path+"/steps/1/resume", consumer, "", resume)
	a = ea7Claim(f, 200, node, "summary-after-supplement", taskID)
	f.finish(200, "workflow-fixture-node", node, a, "succeeded", "fixture:summary")

	shutdown()
	shutdownSecond()
	shutdown = startEA7(&f)
	run = ea7Read(f, consumer, path)
	if run.Status != "waiting_approval" || run.Approval.Version != 2 || run.Steps[0].TaskID != taskID {
		t.Fatalf("workflow state did not survive restart: %+v", run)
	}
	var cutoff time.Time
	if err := f.releaseDB().QueryRow("SELECT clock_timestamp()").Scan(&cutoff); err != nil {
		t.Fatal(err)
	}
	f.want(200, "POST", "/admin/retention/purge", testAdmin, "",
		map[string]any{"scope": Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}, "task_payload_before": cutoff, "task_replay_before": cutoff})
	if ea7Read(f, consumer, path).Steps[0].ResultRef != "fixture:summary" {
		t.Fatal("E3 retention removed the summary needed for an open run")
	}
	ea7Admin(f, 403, "POST", admin+"/approval", "alice", approval)
	ea7Admin(f, 403, "POST", admin+"/approval", "other-manager", approval)
	ea7Admin(f, 403, "POST", admin+"/approval", "no-permission", approval)
	ea7Admin(f, 404, "POST", admin+"/approval", "wrong-scope", approval)
	f.want(403, "POST", admin+"/approval", testAdmin, "", approval)
	checkFault(t, ea7Admin(f, 409, "POST", admin+"/approval", "manager",
		map[string]int64{"workflow_version": 7, "approval_version": 1}), "version_conflict")
	for range 2 {
		confirmed := unpack[workflowRun](t, ea7Admin(f, 200, "POST", admin+"/approval", "manager", approval))
		if confirmed.Approval.Status != "approved" || confirmed.Status != "approved" {
			t.Fatalf("approval not saved: %+v", confirmed)
		}
	}
	f.want(400, "POST", draftPath, consumer, "", ea7Dispatch("injected-draft", true))
	draft := ea7Dispatch("draft-request", false)
	run = unpack[workflowRun](t, f.want(202, "POST", draftPath, consumer, "", draft))
	draftID := run.Steps[1].TaskID
	if run.Reconciliation != "not_dispatched" {
		t.Fatalf("queued draft entered reconciliation: %+v", run)
	}
	b := ea7Claim(f, 200, node, "draft-claim", draftID)
	input := unpack[map[string]string](t, wireResponse{body: b.Input})
	if b.UserID != a.UserID || b.WorkspaceID != "alpha" || b.ProjectID != fixtureQA || b.ModelRequests != 1 ||
		input["prior_task_id"] != taskID || input["prior_result_ref"] != "fixture:summary" {
		t.Fatalf("draft was not bound to the approved summary/identity: %+v", b)
	}

	// Cancel after committing the worker lease. Cancellation can't establish the domain outcome.
	f.want(200, "POST", path+"/cancel", consumer, "", struct{}{})
	run = ea7Read(f, consumer, path)
	if run.Status != "cancelled" || run.Reconciliation != "pending_host" || run.Steps[1].Status != "cancelling" {
		t.Fatalf("cancel lost the potentially sent draft: %+v", run)
	}
	f.finish(200, "workflow-fixture-node", node, b, "cancelled", "")
	report := workflowReport{7, "draft-unknown", draftID, b.AttemptID, "unknown"}
	f.want(404, "POST", path+"/reports", other, "", report)
	bad := report
	bad.AttemptID = a.AttemptID
	checkFault(t, f.want(409, "POST", path+"/reports", consumer, "", bad), "invalid_state")
	f.want(200, "POST", path+"/reports", consumer, "", report)
	f.want(200, "POST", path+"/reports", consumer, "", report)
	shutdown()
	startEA7(&f)
	run = ea7Read(f, consumer, path)
	if run.Reconciliation != "unknown" {
		t.Fatalf("host's unresolved report was lost on restart: %+v", run)
	}
	report.Outcome = "applied"
	checkFault(t, f.want(409, "POST", path+"/reports", consumer, "", report), "idempotency_conflict")
	report.EventID = "draft-reconciled"
	run = unpack[workflowRun](t, f.want(200, "POST", path+"/reports", consumer, "", report))
	if run.Status != "cancelled" || run.Reconciliation != "applied" {
		t.Fatalf("host reconciliation changed execution state or didn't persist: %+v", run)
	}
	replay = unpack[workflowRun](t, f.want(202, "POST", draftPath, consumer, "", draft))
	if replay.Steps[1].TaskID != draftID {
		t.Fatalf("draft was reissued after cancellation: %+v", replay)
	}
	f.want(409, "POST", draftPath, consumer, "", ea7Dispatch("new-draft", false))

	visible := ea7Admin(f, 200, "GET", admin, "operator", nil)
	for _, sensitive := range []string{workflowFixtureSecret, "fixture:summary", "manager", "alice", "summary-request", "draft-reconciled"} {
		if strings.Contains(string(visible.body), sensitive) {
			t.Fatalf("unsafe run projection exposed %q", sensitive)
		}
	}
	ea7Admin(f, 403, "GET", admin, "auditor", nil)
	ea7Admin(f, 404, "GET", admin+"?project_id="+fixtureQA+"&workspace_id=beta", "operator", nil)
	otherConsumer := publishEA7(f, Scope{WorkspaceID: "beta", ProjectID: fixtureQA}, ea7Agents())
	f.want(201, "POST", "/projects/"+fixtureQA+"/workflow-runs", otherConsumer, "", ea7StartBody("other-run"))
	page := unpack[map[string][]workflowRun](t, ea7Admin(f, 200, "GET", "/admin/workflow-runs", "operator", nil))
	if len(page["runs"]) != 1 || page["runs"][0].ID != run.ID {
		t.Fatalf("scoped run list exposed another workspace: %+v", page)
	}
	events := ea7Admin(f, 200, "GET", "/admin/audit/events?action=workflow.approve&outcome=ok", "auditor", nil)
	audit := unpack[auditEventPage](t, events)
	if len(audit.Events) != 1 || !strings.Contains(string(events.body), `"id":"manager"`) ||
		!strings.Contains(string(events.body), run.ParentTaskID) || strings.Contains(string(events.body), workflowFixtureSecret) {
		t.Fatalf("expected one scoped named approval audit event: %s", events.body)
	}
}

func TestPostgresEA7WorkflowStopsAndLimits(t *testing.T) {
	outOfBounds := consumerFixtureSnapshot("other-harness", "work", 1)
	outOfBounds.Harness = "Independent instructions"
	f, _, consumer, node := setupEA7(t, "", outOfBounds)
	noExpansion := ea7StartBody("widened")
	noExpansion.DraftAgentID = outOfBounds.AgentID
	checkFault(t, f.want(403, "POST", "/projects/"+fixtureQA+"/workflow-runs", consumer, "", noExpansion), "policy_denied")
	over := ea7StartBody("cap")
	*over.ModelRequestLimit = 1
	checkFault(t, f.want(409, "POST", "/projects/"+fixtureQA+"/workflow-runs", consumer, "", over), "model_budget_exhausted")
	start := func(key string) workflowRun {
		t.Helper()
		return unpack[workflowRun](t, f.want(201, "POST", "/projects/"+fixtureQA+"/workflow-runs", consumer, "", ea7StartBody(key)))
	}
	dispatch := func(run workflowRun, step string, key string) workflowRun {
		return unpack[workflowRun](t, f.want(202, "POST", "/projects/"+fixtureQA+"/workflow-runs/"+run.ID+"/steps/"+step+"/dispatch",
			consumer, "", ea7Dispatch(key, step == "1")))
	}
	cancelled := dispatch(start("queued-cancel"), "1", "summary")
	self := ea7StartBody("self")
	if err := f.releaseDB().QueryRow("SELECT user_id FROM gateway_workflow_runs WHERE id=$1", cancelled.ID).Scan(&self.ApproverID); err != nil {
		t.Fatal(err)
	}
	f.want(403, "POST", "/projects/"+fixtureQA+"/workflow-runs", consumer, "", self)
	f.want(200, "POST", "/projects/"+fixtureQA+"/workflow-runs/"+cancelled.ID+"/cancel", consumer, "", struct{}{})
	ea7Claim(f, 204, node, "cancelled-claim", cancelled.Steps[0].TaskID)
	state := ea7Read(f, consumer, "/projects/"+fixtureQA+"/workflow-runs/"+cancelled.ID)
	if state.Status != "cancelled" || state.Steps[0].Status != "cancelled" || state.Reconciliation != "not_dispatched" {
		t.Fatalf("queued summary was not stopped by parent cancellation: %+v", state)
	}
	checkFault(t, f.want(409, "POST", "/projects/"+fixtureQA+"/workflow-runs/"+state.ID+"/steps/2/dispatch", consumer, "",
		ea7Dispatch("blocked-draft", false)), "invalid_state")

	expiring := dispatch(start("approval-expiry"), "1", "summary")
	a := ea7Claim(f, 200, node, "expiry-claim", expiring.Steps[0].TaskID)
	f.finish(200, "workflow-fixture-node", node, a, "succeeded", "fixture:expired-summary")
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE gateway_workflow_runs SET approval_deadline=clock_timestamp()-interval '1 second'
		WHERE id=$1`, expiring.ID); err != nil {
		t.Fatal(err)
	}
	checkFault(t, ea7Admin(f, 409, "POST", "/admin/workflow-runs/"+expiring.ID+"/approval", "manager",
		map[string]int64{"workflow_version": 7, "approval_version": 1}), "workflow_expired")
	state = ea7Read(f, consumer, "/projects/"+fixtureQA+"/workflow-runs/"+expiring.ID)
	if state.Status != "expired" || state.Approval.Status != "expired" {
		t.Fatalf("expiry not preserved: %+v", state)
	}

	budget := ea7StartBody("no-extra-resumes")
	*budget.ModelRequestLimit = 2
	lowered := unpack[workflowRun](t, f.want(201, "POST", "/projects/"+fixtureQA+"/workflow-runs", consumer, "", budget))
	lowered = dispatch(lowered, "1", "summary")
	a = ea7Claim(f, 200, node, "budget-claim", lowered.Steps[0].TaskID)
	f.finish(200, "workflow-fixture-node", node, a, "waiting_input", "fixture:budget")
	checkFault(t, f.want(409, "POST", "/projects/"+fixtureQA+"/workflow-runs/"+lowered.ID+"/steps/1/resume", consumer, "",
		map[string]any{"idempotency_key": "over-budget", "input": "extra"}), "model_budget_exhausted")

	offline := dispatch(start("worker-offline"), "1", "summary")
	a = ea7Claim(f, 200, node, "offline-summary-claim", offline.Steps[0].TaskID)
	f.finish(200, "workflow-fixture-node", node, a, "succeeded", "fixture:offline-summary")
	path := "/projects/" + fixtureQA + "/workflow-runs/" + offline.ID
	ea7Admin(f, 200, "POST", "/admin/workflow-runs/"+offline.ID+"/approval", "manager",
		map[string]int64{"workflow_version": 7, "approval_version": 1})
	offline = dispatch(offline, "2", "draft")
	draft := ea7Claim(f, 200, node, "offline-draft-claim", offline.Steps[1].TaskID)
	if _, err := db.Exec(`UPDATE gateway_attempts SET expires_at=clock_timestamp()-interval '1 second'
		WHERE id=$1`, draft.AttemptID); err != nil {
		t.Fatal(err)
	}
	state = ea7Read(f, consumer, path)
	if state.Status != "cancelled" || state.ReasonCode != "lease_expired" || state.Reconciliation != "pending_host" {
		t.Fatalf("lost draft lease did not preserve reconciliation evidence: %+v", state)
	}
	state = unpack[workflowRun](t, f.want(200, "POST", path+"/reports", consumer, "",
		workflowReport{7, "fenced-draft", draft.TaskID, draft.AttemptID, "not_applied"}))
	if state.Reconciliation != "not_applied" {
		t.Fatalf("host could not confirm the missing draft: %+v", state)
	}
	ea7Claim(f, 204, node, "offline-draft-retry", draft.TaskID)

	// Changing the published agent invalidates the binding for subsequent starts.
	stale := dispatch(start("changed-release"), "1", "summary")
	f.want(200, "PATCH", "/admin/company-agents/handoff-draft", testAdmin, "", map[string]string{"name": "Draft revision 2"})
	ea7Claim(f, 204, node, "stale-child", stale.Steps[0].TaskID)
	checkFault(t, f.want(409, "POST", "/projects/"+fixtureQA+"/workflow-runs/"+stale.ID+"/steps/2/dispatch", consumer, "",
		ea7Dispatch("stale-draft", false)), "version_conflict")
}

func TestPostgresEA7WorkflowCompletesWithE5(t *testing.T) {
	var providerCalls int
	var providerMu sync.Mutex
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			fmt.Fprint(w, `{"data":[{"id":"assist"}]}`)
			return
		}
		providerMu.Lock()
		providerCalls++
		providerMu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"choices":[],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)
	}))
	defer provider.Close()
	f, _, consumer, node := setupEA7(t, provider.URL)
	ea5Budget(f, "alpha", fixtureQA, "TWD", "month", "hard", "100", "100")
	run := unpack[workflowRun](t, f.want(201, "POST", "/projects/"+fixtureQA+"/workflow-runs", consumer, "", ea7StartBody("success")))
	path := "/projects/" + fixtureQA + "/workflow-runs/" + run.ID
	run = unpack[workflowRun](t, f.want(202, "POST", path+"/steps/1/dispatch", consumer, "", ea7Dispatch("summary", true)))
	summary := ea7Claim(f, 200, node, "successful-summary", run.Steps[0].TaskID)
	call := func(code int, a assignment, callID string) wireResponse {
		return f.want(code, "POST", "/nodes/workflow-fixture-node/attempts/"+a.AttemptID+"/model", node, "",
			modelCall{Version: a.LeaseVersion, RequestID: callID,
				Request: json.RawMessage(`{"messages":[{"role":"user","content":"synthetic local input"}]}`)})
	}
	checkFault(t, call(409, summary, "blocked-summary-cost"), errCostBudget.Code)
	ea5Budget(f, "alpha", fixtureQA, "TWD", "month", "hard", "100", "150")
	call(200, summary, "summary-cost")
	f.finish(200, "workflow-fixture-node", node, summary, "succeeded", "fixture:document-summary")
	ea7Admin(f, 200, "POST", "/admin/workflow-runs/"+run.ID+"/approval", "manager",
		map[string]int64{"workflow_version": 7, "approval_version": 1})
	run = unpack[workflowRun](t, f.want(202, "POST", path+"/steps/2/dispatch", consumer, "", ea7Dispatch("draft", false)))
	draft := ea7Claim(f, 200, node, "successful-draft", run.Steps[1].TaskID)
	checkFault(t, call(409, draft, "blocked-draft-cost"), errCostBudget.Code)
	ea5Budget(f, "alpha", fixtureQA, "TWD", "month", "hard", "100", "180")
	call(200, draft, "draft-cost")
	f.finish(200, "workflow-fixture-node", node, draft, "succeeded", "fixture:handoff-draft")
	run = ea7Read(f, consumer, path)
	if run.Status != "succeeded" || run.Reconciliation != "pending_host" ||
		run.Steps[1].ResultRef != "fixture:handoff-draft" {
		t.Fatalf("draft did not finish or incorrectly implied the domain outcome: %+v", run)
	}
	run = unpack[workflowRun](t, f.want(200, "POST", path+"/reports", consumer, "",
		workflowReport{7, "confirmed-draft", draft.TaskID, draft.AttemptID, "applied"}))
	if run.Status != "succeeded" || run.Reconciliation != "applied" {
		t.Fatalf("unexpected successful run after reconciliation: %+v", run)
	}
	providerMu.Lock()
	defer providerMu.Unlock()
	if providerCalls != 2 {
		t.Fatalf("E5 cost budget should allow only two accounted calls, got %d", providerCalls)
	}
}

func TestPostgresEA7WorkflowBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_EA7_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_EA7_ADMIN_DIR to the built admin app and GATEWAY_TEST_BROWSER_PYTHON to Playwright Python")
	}
	if _, err := os.Stat(filepath.Join(adminDir, "index.html")); err != nil {
		t.Fatal(err)
	}
	f, _, consumer, node := ea7Fixtures(t)
	run := unpack[workflowRun](t, f.want(201, "POST", "/projects/"+fixtureQA+"/workflow-runs", consumer, "", ea7StartBody("browser-run")))
	path := "/projects/" + fixtureQA + "/workflow-runs/" + run.ID
	run = unpack[workflowRun](t, f.want(202, "POST", path+"/steps/1/dispatch", consumer, "", ea7Dispatch("browser-summary", true)))
	summary := ea7Claim(f, 200, node, "browser-summary-claim", run.Steps[0].TaskID)
	f.finish(200, "workflow-fixture-node", node, summary, "succeeded", "fixture:browser-summary")
	ea7Admin(f, 200, "POST", "/admin/workflow-runs/"+run.ID+"/approval", "manager",
		map[string]int64{"workflow_version": 7, "approval_version": 1})
	run = unpack[workflowRun](t, f.want(202, "POST", path+"/steps/2/dispatch", consumer, "", ea7Dispatch("browser-draft", false)))
	ea7Claim(f, 200, node, "browser-draft-claim", run.Steps[1].TaskID)
	opsConsumer := publishEA7(f, Scope{WorkspaceID: "alpha", ProjectID: fixtureOps}, ea7Agents())
	outside := unpack[workflowRun](t, f.want(201, "POST", "/projects/"+fixtureOps+"/workflow-runs", opsConsumer, "", ea7StartBody("browser-other")))

	cfg := ea7AdminConfig()
	cfg.BasePath = "/corgi"
	app, err := OpenWithAdmin(context.Background(), f.config, cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	mux := http.NewServeMux()
	mux.Handle("/corgi/v1/", http.StripPrefix("/corgi", app.Handler()))
	mux.Handle("/corgi/", http.StripPrefix("/corgi", http.FileServer(http.Dir(adminDir))))
	server := httptest.NewServer(mux)
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "testdata/enterprise_ea7_browser.py", server.URL+"/corgi/", run.ID, outside.ID, fixtureQA)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("EA7 Playwright: %v\n%s", err, output)
	} else {
		t.Logf("%s", output)
	}
}

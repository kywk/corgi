package gateway

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

const (
	ea3Input       = "EA3-SYNTH-INPUT"
	ea3Prompt      = "EA3-SYNTH-PROMPT"
	ea3Response    = "EA3-SYNTH-RESPONSE"
	ea3ToolArgs    = "EA3-SYNTH-TOOL-ARGUMENT"
	ea3Result      = "ref:EA3-SYNTH-RESULT"
	ea3Credential  = "EA3-SYNTH-CREDENTIAL"
	ea3Instruction = "EA3-SYNTH-INSTRUCTIONS"
	ea3LoginReason = "EA3-SYNTH-LOGIN-REASON"
)

func ea3NoSensitive(t *testing.T, res wireResponse, extra ...string) {
	t.Helper()
	secrets := []string{ea3Input, ea3Prompt, ea3Response, ea3ToolArgs, ea3Result, ea3Credential, ea3Instruction, ea3LoginReason}
	secrets = append(secrets, extra...)
	for _, secret := range secrets {
		if bytes.Contains(res.body, []byte(secret)) {
			t.Errorf("sensitive fixture value in diagnostics: %s", res.body)
		}
	}
}

func ea3Scoped(t *testing.T, f fixture, status int, method, path, actor string, body any) wireResponse {
	t.Helper()
	res, err := f.exchange(method, path, "", "", body, func(r *http.Request) {
		r.Header.Set("X-EA3-Actor", actor)
	})
	if err != nil || res.code != status {
		t.Fatalf("%s %s as %s: got %d %s (%v), want %d", method, path, actor, res.code, res.body, err, status)
	}
	return res
}

func ea3OpenScoped(t *testing.T, f fixture, identity AdminIdentityProvider) (fixture, func()) {
	t.Helper()
	g := openEnterprise(t, f.config, AdminConfig{Identity: identity})
	server := httptest.NewServer(g.Handler())
	t.Cleanup(server.Close)
	f.base = server.URL
	return f, func() {
		server.Close()
		_ = g.Close()
	}
}

func ea3Exec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// Use a fixed catalog while resolving the selected Agent through the same
// resource policy and Project settings as a published target.
type ea3DispatchPublication struct{ consumerFixturePublication }

func (p ea3DispatchPublication) resolve(op *operation, scope Scope, target WorkbenchTaskTarget, agent string,
	revision int64, admitted time.Time) (WorkbenchAttemptConfiguration, error) {
	config, err := p.consumerFixturePublication.resolve(op, scope, target, agent, revision, admitted)
	if err != nil {
		return config, err
	}
	project, err := op.project(scope.WorkspaceID, scope.ProjectID)
	if err != nil {
		return config, err
	}
	config.Snapshot, err = op.resolveCompanyAgent(project, scope.WorkspaceID, agent)
	return config, err
}

func ea3Readiness(f fixture, node, token string, models []string) {
	f.t.Helper()
	caps := resourceCapabilities(agentresources.MaxResolveBytes)
	f.beat("/nodes/"+node, token, map[string]any{"ready_model_ids": models, "agent_resource_capabilities": &caps})
}

func ea3ReportLoaded(f fixture, node, token string, a assignment) {
	f.t.Helper()
	if a.AssignmentWork == nil || a.PolicyAgentResources == nil {
		f.t.Fatal("attempt did not receive its resource policy")
	}
	f.want(200, "POST", "/nodes/"+node+"/attempts/"+a.AttemptID+"/agent-resources/loaded", token, "", map[string]any{
		"lease_version": a.LeaseVersion, "event_id": "loaded", "status": "loaded",
		"manifest_sha256": a.PolicyAgentResources.ManifestSHA256, "policy_snapshot_digest": a.PolicyAgentResources.PolicySnapshotDigest,
	})
}

// Compare diagnostics and targeted claims while all scheduling facts are fixed.
func TestPostgresSchedulingEligibility(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = time.Minute, 3*time.Minute
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	f, app := startConsumerLineageFixture(f, resourceNodeAdmin("first", "second"), nil)
	app.workbenchDispatch = ea3DispatchPublication{consumerFixturePublication{scope: {consumerFixtureSnapshot(testAgent, "work", 1)}}}
	policy := basicPolicy()
	policy.MaxConcurrency, policy.ModelRequestBudget = 2, 10
	f.project("alpha", policy, policy, "qa")
	seedConsumerModel(t, app.db, scope.WorkspaceID, ProviderModelRef{ProviderID: "fixture-provider", ModelID: "assist"})
	f.addConsumerAgent(consumerFixtureSnapshot(testAgent, "work", 1))
	seedConsumerAgent(t, app.db, scope, testAgent)
	key := f.key("alpha", "qa").Token
	first := stNodeWithReady(f, "first", routeGateway, nil, NodeProject{WorkspaceID: "alpha", ProjectID: "qa"})
	checkQueue := func(task, wantReason string) {
		t.Helper()
		response := f.want(200, "GET", "/admin/tasks/"+task+"/diagnostics", testAdmin, "", nil)
		got := unpack[taskDiagnostic](t, response)
		if got.Queue == nil || got.Queue.ReasonCode != wantReason {
			t.Fatalf("queue for %s: got %+v, want reason %q", task, got.Queue, wantReason)
		}
	}
	target := func(code int, node, token, requestID, task string) wireResponse {
		t.Helper()
		return f.want(code, "POST", "/nodes/"+node+"/claim", token, "",
			map[string]string{"request_id": requestID, "task_id": task})
	}

	task := f.submit(key, taskInput("eligibility"))
	ea3Readiness(f, "first", first, []string{})
	checkQueue(task, reasonModelNotReady)
	target(204, "first", first, "not-ready", task)

	ea3Readiness(f, "first", first, []string{"assist"})
	checkQueue(task, "")
	claimed := unpack[map[string]assignment](t, target(200, "first", first, "ready", task))["assignment"]
	if claimed.TaskID != task {
		t.Fatalf("claimed %s, want %s", claimed.TaskID, task)
	}

	// The first node has no free slot and the second has no ready model.
	// Capacity takes precedence even though the project still has a slot.
	second := stNodeWithReady(f, "second", routeGateway, nil, NodeProject{WorkspaceID: "alpha", ProjectID: "qa"})
	ea3Readiness(f, "second", second, []string{})
	queued := f.submit(key, taskInput("mixed-blockers"))
	checkQueue(queued, reasonCapacity)
	target(204, "first", first, "full", queued)
	target(204, "second", second, "still-not-ready", queued)
}

func TestPostgresEA3TaskDiagnosticsAndRetention(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = time.Minute, 3*time.Minute
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	other := Scope{WorkspaceID: "beta", ProjectID: "qa"}
	identity := func(r *http.Request) (AdminIdentity, error) {
		id := r.Header.Get("X-EA3-Actor")
		assignment := RoleAssignment{Scope: Scope{WorkspaceID: scope.WorkspaceID}}
		switch id {
		case "operator":
			assignment.Role = workbenchBusinessManager
		case "exporter":
			assignment.Role = workbenchAudit
			assignment.Permissions = []string{PermissionAuditExport}
		default:
			return AdminIdentity{}, nil
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Assignments: []RoleAssignment{assignment}}, nil
	}
	const node = "alpha-node"
	admin := resourceNodeAdmin(node, "alpha-extra")
	admin.Identity = identity
	f, app := startConsumerLineageFixture(f, admin, nil)
	snapshot := consumerFixtureSnapshot(testAgent, "work", 2)
	snapshot.AgentRevision = 2
	snapshot.Tools = []string{"records.read"}
	snapshot.Harness = ea3Instruction
	snapshot.Pricing = AgentPricing{Kind: "fixed", AmountMinor: 125, Currency: "TWD"}
	app.workbenchDispatch = ea3DispatchPublication{consumerFixturePublication{scope: {snapshot}, other: {snapshot}}}
	policy := basicPolicy()
	policy.ModelRequestBudget, policy.MaxConcurrency = 12, 3
	f.project(scope.WorkspaceID, policy, policy, scope.ProjectID)
	f.project(other.WorkspaceID, policy, policy, other.ProjectID)
	alpha := f.key(scope.WorkspaceID, scope.ProjectID).Token
	beta := f.key(other.WorkspaceID, other.ProjectID).Token
	db := app.db

	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+ea3Credential {
			t.Error("model fixture did not receive the synthetic credential")
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/models" {
			fmt.Fprint(w, `{"data":[{"id":"assist"}]}`)
			return
		}
		fmt.Fprintf(w, `{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":2,"completion_tokens":1}}`, ea3Response)
	}))
	defer model.Close()
	configured := ea5SetupOpenAIModel(t, f, snapshot.ProviderID, model.URL, ea3Credential, snapshot.ModelID, []string{routeGateway}, nil)
	ea5Price(t, f, configured, routeGateway, primaryModelRoute, "TWD", "", 1, time.Now().Add(-time.Hour), "1", "1", 20)
	for _, target := range []Scope{scope, other} {
		f.want(200, "PUT", "/admin/workspaces/"+target.WorkspaceID+"/provider-grants/"+snapshot.ProviderID,
			testAdmin, "", map[string]bool{"enabled": true})
	}
	f.addConsumerAgent(snapshot)
	f.want(200, "PATCH", companyAgentCatalogPath+"/"+testAgent, testAdmin, "", map[string]any{"harness": ea3Instruction + " v2"})
	for _, target := range []Scope{scope, other} {
		seedConsumerAgent(t, db, target, testAgent)
	}

	const nodePath = "/nodes/" + node
	token := stNodeWithReady(f, node, routeGateway, nil, NodeProject{WorkspaceID: "alpha", ProjectID: "qa"})
	ea3Readiness(f, node, token, []string{})
	input := taskInput("diagnose-task")
	input.Input = json.RawMessage(`{"text":"` + ea3Input + `"}`)
	taskID := f.submit(alpha, input)
	betaID := f.submit(beta, input)
	diagPath := "/admin/tasks/" + taskID + "/diagnostics"
	diagnose := func() taskDiagnostic {
		t.Helper()
		res := ea3Scoped(t, f, 200, "GET", diagPath+"?workspace_id=alpha&project_id=qa", "operator", nil)
		ea3NoSensitive(t, res, token, alpha, beta)
		return unpack[taskDiagnostic](t, res)
	}
	diagnostic := diagnose()
	if diagnostic.Queue == nil || diagnostic.Queue.ReasonCode != reasonModelNotReady ||
		diagnostic.Queue.Readiness == nil || diagnostic.Queue.Readiness.NodeID != node ||
		diagnostic.Queue.Readiness.ReasonCode != "node_model_not_reported" || diagnostic.Config.ModelVersion != configured.Version ||
		diagnostic.Config.AgentRevision != 2 || diagnostic.Config.AssignmentRevision != 1 ||
		diagnostic.Config.PolicyVersion != 1 || diagnostic.Task.Attempt != nil || diagnostic.Task.UserID != "" ||
		len(diagnostic.Attempts) != 0 ||
		!slices.ContainsFunc(diagnostic.Events, func(e telemetryEvent) bool {
			return e.Action == "task.queue" && e.ReasonCode == reasonModelNotReady && e.NodeID == node && e.AttemptID == ""
		}) {
		t.Fatalf("missing queued model and node diagnosis: %+v", diagnostic)
	}
	list := ea3Scoped(t, f, 200, "GET", "/admin/tasks?workspace_id=alpha&project_id=qa&status=queued&reason_code=model_not_ready",
		"operator", nil)
	wantAdminTaskIDs(t, unpack[adminTaskPage](t, list).Tasks, taskID)
	ea3Scoped(t, f, 404, "GET", "/admin/tasks/"+betaID+"/diagnostics", "operator", nil)
	ea3Scoped(t, f, 403, "GET", diagPath, "exporter", nil)
	checkFault(t, f.want(404, "GET", diagPath+"?workspace_id=beta&project_id=qa", testAdmin, "", nil), "not_found")
	otherNode := stNodeWithReady(f, "alpha-extra", routeGateway, nil, NodeProject{WorkspaceID: "alpha", ProjectID: "qa"})
	ea3Readiness(f, "alpha-extra", otherNode, []string{})
	diagnostic = diagnose()
	if diagnostic.Queue == nil || diagnostic.Queue.Readiness == nil || diagnostic.Queue.Readiness.NodeID != "" ||
		diagnostic.Queue.Readiness.ReasonCode != "no_candidate_reported_model_ready" {
		t.Fatalf("queued diagnosis attributed an ambiguous node: %+v", diagnostic.Queue)
	}

	ea3Readiness(f, node, token, []string{"assist"})
	attempt := f.claim(200, node, token, "diagnose-claim")
	if attempt.TaskID != taskID {
		t.Fatalf("claimed %s, want %s", attempt.TaskID, taskID)
	}
	ea3ReportLoaded(f, node, token, attempt)
	f.want(200, "PUT", releaseProjectPath(scope)+"/policy", testAdmin, "", map[string]any{"expected_version": 1, "policy": policy})
	attemptPath := nodePath + "/attempts/" + attempt.AttemptID
	f.want(200, "POST", attemptPath+"/model", token, "", modelCall{
		Version: attempt.LeaseVersion, RequestID: "model-1",
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"` + ea3Prompt + `"}]}`),
	})
	toolBody := map[string]any{
		"lease_version": attempt.LeaseVersion, "call_id": "tool-1", "tool_id": "records.read",
		"arguments": map[string]string{"record": ea3ToolArgs},
	}
	grant := unpack[ToolGrant](t, f.want(200, "POST", attemptPath+"/tool-grants", token, "", toolBody))
	toolBody["call_id"], toolBody["tool_id"] = "tool-2", "records.write"
	checkFault(t, f.want(403, "POST", attemptPath+"/tool-grants", token, "", toolBody), "policy_denied")
	f.want(200, "PATCH", "/admin/company-agents/"+testAgent, testAdmin, "", map[string]any{"tools": []string{}})
	checkFault(t, f.want(403, "POST", "/tool-grants/"+grant.ID+"/consume", alpha, "alice",
		map[string]any{"arguments": toolBody["arguments"]}), "policy_denied")
	f.finish(200, node, token, attempt, "succeeded", ea3Result)
	diagnostic = diagnose()
	if len(diagnostic.Attempts) != 1 || diagnostic.Attempts[0].ID != attempt.AttemptID ||
		diagnostic.Attempts[0].ModelVersion != configured.Version || diagnostic.Attempts[0].ClaimedAt == nil ||
		diagnostic.Attempts[0].Readiness == nil || diagnostic.Attempts[0].Readiness.NodeID != node ||
		!slices.Equal(diagnostic.Attempts[0].ModelReceipts, []diagnosticReceipt{{"model-1", modelSucceeded}}) {
		t.Fatalf("missing attempt or model receipt: %+v", diagnostic.Attempts)
	}
	for action, reason := range map[string]string{
		"tool.grant": "policy_denied", "tool.consume": "policy_revoked", "policy.evaluate": "policy_allowed", "model.result": "succeeded",
	} {
		if !slices.ContainsFunc(diagnostic.Events, func(e telemetryEvent) bool {
			return e.Action == action && e.ReasonCode == reason && e.AttemptID == attempt.AttemptID &&
				e.PolicyVersion == 1 && e.DecisionPolicyVersion == 2 && e.AgentRevision == 2 && e.AssignmentRevision == 1
		}) {
			t.Fatalf("missing %s/%s event correlation: %+v", action, reason, diagnostic.Events)
		}
	}
	auditPath := "/admin/audit/events?task_id=" + taskID
	audit := f.want(200, "GET", auditPath, testAdmin, "", nil)
	ea3NoSensitive(t, audit, token, alpha, beta)
	ea3NoSensitive(t, f.want(200, "GET", "/admin/audit?workspace_id=alpha&project_id=qa&limit=200", testAdmin, "", nil), token, alpha, beta)
	checkpoint := unpack[auditCheckpoint](t, ea3Scoped(t, f, 201, "POST", "/admin/audit/exports", "exporter",
		map[string]any{"scope": Scope{WorkspaceID: "alpha", ProjectID: "qa"}, "query": eventFilters{TaskID: taskID}}))
	delivery := ea3Scoped(t, f, 200, "GET", "/admin/audit/exports/"+checkpoint.ID, "exporter", nil)
	ea3NoSensitive(t, delivery, token, alpha, beta)
	if len(unpack[auditDelivery](t, delivery).Events) == 0 {
		t.Fatal("export omitted task events")
	}
	for _, secret := range []string{ea3Input, ea3Prompt, ea3Response, ea3ToolArgs, ea3Result, ea3Credential, ea3Instruction} {
		got := unpack[auditEventPage](t, f.want(200, "GET", "/admin/audit/events?q="+url.QueryEscape(secret), testAdmin, "", nil))
		if len(got.Events) != 0 {
			t.Fatalf("search matched a sensitive fixture value: %+v", got)
		}
	}

	unknown := f.submit(alpha, taskInput("unknown-task"))
	unknownAttempt := f.claim(200, node, token, "unknown-claim")
	if unknownAttempt.TaskID != unknown {
		t.Fatalf("claimed %s, want %s", unknownAttempt.TaskID, unknown)
	}
	ea3ReportLoaded(f, node, token, unknownAttempt)
	ea3Exec(t, db, `INSERT INTO gateway_model_calls (attempt_id,request_id,request_hash,status,response)
		VALUES ($1,'unreconciled',$2,'unknown',$2)`, unknownAttempt.AttemptID, []byte(ea3Response))
	f.finish(200, node, token, unknownAttempt, "failed", "")
	active := f.submit(alpha, taskInput("active-task"))
	activeAttempt := f.claim(200, node, token, "active-claim")
	if activeAttempt.TaskID != active {
		t.Fatalf("claimed %s, want active task %s", activeAttempt.TaskID, active)
	}
	old := time.Now().UTC().Add(-48 * time.Hour)
	ea3Exec(t, db, `UPDATE gateway_tasks SET updated_at=$1 WHERE id IN ($2,$3,$4,$5)`, old, taskID, unknown, active, betaID)
	ea3Exec(t, db, `UPDATE gateway_attempts SET reclaimed_at=$1 WHERE id IN ($2,$3)`, old, attempt.AttemptID, unknownAttempt.AttemptID)
	f.want(200, "POST", "/admin/retention/purge", testAdmin, "", map[string]any{
		"scope": Scope{WorkspaceID: "alpha", ProjectID: "qa"}, "audit_before": old.Add(time.Hour),
	})
	var originalInput string
	if err := db.QueryRow(`SELECT convert_from(input,'UTF8') FROM gateway_tasks WHERE id=$1`, taskID).Scan(&originalInput); err != nil ||
		!strings.Contains(originalInput, ea3Input) {
		t.Fatalf("audit cleanup changed an expired task payload (%v)", err)
	}

	// Force the audit UPDATE to fail after the task class has been processed.
	// The request must retain both classes and still record the failed batch.
	ea3Exec(t, db, `INSERT INTO gateway_audit (at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version)
		VALUES ($1,'fixture.expired','ok','qa','alpha','','','','','',1)`, old)
	ea3Exec(t, db, `ALTER TABLE gateway_audit ADD CONSTRAINT ea3_audit_purge_failure CHECK (audit_retained) NOT VALID`)
	checkFault(t, f.want(500, "POST", "/admin/retention/purge", testAdmin, "", map[string]any{
		"scope": Scope{WorkspaceID: "alpha", ProjectID: "qa"}, "task_payload_before": old.Add(time.Hour),
		"task_replay_before": old.Add(time.Hour), "audit_before": old.Add(time.Hour),
	}), "internal_error")
	ea3Exec(t, db, `ALTER TABLE gateway_audit DROP CONSTRAINT ea3_audit_purge_failure`)
	var retained bool
	if err := db.QueryRow(`SELECT payload_purged_at IS NULL FROM gateway_tasks WHERE id=$1`, taskID).Scan(&retained); err != nil || !retained {
		t.Fatalf("partial retention transaction removed task content (%v)", err)
	}
	failed := unpack[auditEventPage](t, f.want(200, "GET", "/admin/audit/events?action=retention.purge&outcome=failed", testAdmin, "", nil))
	if len(failed.Events) != 2 || failed.Events[0].BatchID != failed.Events[1].BatchID {
		t.Fatalf("retention failure lost its audit record: %+v", failed.Events)
	}
	purge := func(replayCutoff time.Time, count int64) retentionReport {
		t.Helper()
		res := f.want(200, "POST", "/admin/retention/purge", testAdmin, "", map[string]any{
			"scope": Scope{WorkspaceID: "alpha", ProjectID: "qa"}, "task_payload_before": old.Add(time.Hour), "task_replay_before": replayCutoff,
		})
		report := unpack[retentionReport](t, res)
		if len(report.Results) != 1 || report.Results[0].Class != "task_payload" || report.Results[0].Count != count {
			t.Fatalf("unexpected task-only retention report: %+v", report)
		}
		return report
	}
	purge(old.Add(-time.Hour), 0)
	purged := purge(old.Add(time.Hour), 1)
	purge(old.Add(time.Hour), 0)
	for _, id := range []string{taskID, unknown, active, betaID} {
		var wasPurged bool
		if err := db.QueryRow("SELECT payload_purged_at IS NOT NULL FROM gateway_tasks WHERE id=$1", id).Scan(&wasPurged); err != nil ||
			wasPurged != (id == taskID) {
			t.Fatalf("task payload retention for %s: %v (%v)", id, wasPurged, err)
		}
	}
	var inputJSON, background, retainedSnapshot, reference string
	var emptyResponse bool
	if err := db.QueryRow(`SELECT convert_from(t.input,'UTF8'),t.background,t.agent_snapshot::text,t.result_ref,m.response IS NULL
		FROM gateway_tasks t JOIN gateway_attempts a ON a.task_id=t.id JOIN gateway_model_calls m ON m.attempt_id=a.id
		WHERE t.id=$1 AND m.request_id='model-1'`, taskID).Scan(&inputJSON, &background, &retainedSnapshot, &reference, &emptyResponse); err != nil ||
		inputJSON != "null" || background != "" || reference != "" || !emptyResponse || strings.Contains(retainedSnapshot, ea3Instruction) {
		t.Fatalf("expired content remained in the task or model cache (%v)", err)
	}
	var amount int64
	var currency string
	if err := db.QueryRow("SELECT amount_minor,currency FROM gateway_task_charges WHERE task_id=$1", taskID).Scan(&amount, &currency); err != nil ||
		amount != 125 || currency != "TWD" || !strings.Contains(retainedSnapshot, `"amount_minor": 125`) {
		t.Fatalf("charge or price snapshot changed: %d %s, %s (%v)", amount, currency, retainedSnapshot, err)
	}
	archived := unpack[CompanyAgentSnapshot](t, wireResponse{body: []byte(retainedSnapshot)})
	if archived.AgentRevision != 2 || archived.AssignmentRevision != 1 || archived.PolicyVersion != 1 {
		t.Fatalf("task retention changed the frozen release or policy versions: %+v", archived)
	}
	if replayed := f.submit(alpha, input); replayed != taskID {
		t.Fatalf("retention changed task idempotency to %s", replayed)
	}
	finishReplay := f.finish(200, node, token, attempt, "succeeded", ea3Result)
	ea3NoSensitive(t, finishReplay)
	if unpack[Task](t, finishReplay).ID != taskID {
		t.Fatalf("retention changed finish idempotency: %s", finishReplay.body)
	}
	if current := f.task(alpha, active); current.Status != "running" || current.Attempt == nil || current.Attempt.ID != activeAttempt.AttemptID {
		t.Fatalf("retention changed the active lease: %+v", current)
	}
	audit = f.want(200, "GET", "/admin/audit/events?workspace_id=alpha&project_id=qa&q="+purged.BatchID, testAdmin, "", nil)
	purgeEvents := unpack[auditEventPage](t, audit).Events
	if len(purgeEvents) != 1 || purgeEvents[0].Action != "retention.purge" || purgeEvents[0].PurgedCount == nil ||
		*purgeEvents[0].PurgedCount != 1 || purgeEvents[0].ReasonCode != "expired" {
		t.Fatalf("missing persisted cleanup event: %s", audit.body)
	}
	if e := unpack[auditEventPage](t, f.want(200, "GET", auditPath, testAdmin, "", nil)); len(e.Events) == 0 {
		t.Fatal("task cleanup pruned audit events")
	}
}

func TestPostgresEA3AuditSearchExportAndExpiry(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy()
	f.project("alpha", policy, policy, "qa", "ops")
	f.project("beta", policy, policy, "qa", "ops")
	db := adminTaskFixtureDB(t, f)
	at := time.Date(2026, time.January, 2, 3, 4, 5, 0, time.UTC)
	targetAt := at.Add(-time.Minute)
	for i := 0; i < 54; i++ {
		label := fmt.Sprintf("seed-%02d", i)
		eventAt := at
		if i <= 1 {
			label = fmt.Sprintf("target-%02d", i)
			eventAt = targetAt
		}
		ea3Exec(t, db, `INSERT INTO gateway_audit
			(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version,reason)
			VALUES ($1,'fixture.seed','ok','qa','alpha','fixture-user',$2,'','','',1,$3),
			      ($1,'fixture.seed','ok','ops','alpha','fixture-user','target-hidden-ops','','','',1,''),
			      ($1,'fixture.seed','ok','qa','beta','fixture-user','target-hidden-beta','','','',1,'')`, eventAt, label, ea3LoginReason)
	}

	var revoked atomic.Bool
	identity := func(r *http.Request) (AdminIdentity, error) {
		var grant RoleAssignment
		switch r.Header.Get("X-EA3-Actor") {
		case "auditor":
			grant = RoleAssignment{Role: workbenchAudit, Scope: Scope{WorkspaceID: "alpha"}}
		case "exporter":
			grant = RoleAssignment{Role: workbenchAudit, Scope: Scope{WorkspaceID: "alpha"}, Permissions: []string{PermissionAuditExport}}
			if revoked.Load() {
				grant.Scope.WorkspaceID = "beta"
			}
		case "operator":
			grant = RoleAssignment{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "alpha"}}
		default:
			return AdminIdentity{}, nil
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "actor-" + r.Header.Get("X-EA3-Actor")}, Assignments: []RoleAssignment{grant}}, nil
	}
	f, stop := ea3OpenScoped(t, f, identity)

	const audit = "/admin/audit/events"
	ea3Scoped(t, f, 403, "GET", audit, "operator", nil)
	ea3Scoped(t, f, 404, "GET", audit+"?workspace_id=beta&project_id=qa", "auditor", nil)
	ea3Scoped(t, f, 404, "GET", audit+"?workspace_id=unknown&project_id=qa", "auditor", nil)
	firstWire := ea3Scoped(t, f, 200, "GET", audit+"?workspace_id=alpha&project_id=qa&action=fixture.seed&q=TARGET&limit=1", "auditor", nil)
	ea3NoSensitive(t, firstWire)
	first := unpack[auditEventPage](t, firstWire)
	if len(first.Events) != 1 || first.NextCursor == "" || first.Events[0].Actor != nil ||
		first.Events[0].Scope != (Scope{WorkspaceID: "alpha", ProjectID: "qa"}) || !first.Events[0].At.Equal(targetAt) {
		t.Fatalf("missing authorized keyword match after over 50 unfiltered rows: %s", firstWire.body)
	}
	secondWire := ea3Scoped(t, f, 200, "GET", audit+"?workspace_id=alpha&project_id=qa&action=fixture.seed&q=TARGET&limit=1&cursor="+first.NextCursor, "auditor", nil)
	second := unpack[auditEventPage](t, secondWire)
	if len(second.Events) != 1 || second.NextCursor != "" || first.Events[0].EventID <= second.Events[0].EventID ||
		first.Events[0].TaskID == second.Events[0].TaskID || second.Events[0].Scope != first.Events[0].Scope {
		t.Fatalf("unstable authorized equal-time page: %s → %s", firstWire.body, secondWire.body)
	}
	numbered := unpack[map[string][]AuditEvent](t, f.want(200, "GET", "/admin/audit?workspace_id=alpha&project_id=qa&limit=1", testAdmin, "", nil))["events"]
	if len(numbered) != 1 || numbered[0].ID <= 0 {
		t.Fatalf("invalid audit ID: %+v", numbered)
	}
	more := unpack[map[string][]AuditEvent](t, f.want(200, "GET",
		fmt.Sprintf("/admin/audit?workspace_id=alpha&project_id=qa&limit=1&after_id=%d", numbered[0].ID), testAdmin, "", nil))["events"]
	if len(more) != 1 || more[0].ID <= numbered[0].ID {
		t.Fatalf("audit cursor order changed: %+v then %+v", numbered, more)
	}

	const exports = "/admin/audit/exports"
	t.Run("workspace snapshot and action revocation", func(t *testing.T) {
		workspace := Scope{WorkspaceID: "alpha"}
		add := func(scope Scope, taskID string) {
			t.Helper()
			ea3Exec(t, db, `INSERT INTO gateway_audit
				(at,action,outcome,project_id,workspace_id,user_id,task_id,attempt_id,node_id,tool_id,policy_version)
				VALUES ($1,'fixture.scope','ok',$2,$3,'',$4,'','','',1)`, at.Add(2*time.Hour), scope.ProjectID, scope.WorkspaceID, taskID)
		}
		add(workspace, "workspace-event")
		add(Scope{WorkspaceID: "alpha", ProjectID: "ops"}, "project-event")
		add(Scope{WorkspaceID: "beta", ProjectID: "ops"}, "foreign-event")
		add(Scope{}, "global-event")
		list := audit + "?workspace_id=alpha&action=fixture.scope"
		visible := unpack[auditEventPage](t, ea3Scoped(t, f, 200, "GET", list, "exporter", nil))
		if len(visible.Events) != 2 || !slices.ContainsFunc(visible.Events, func(e enterpriseEvent) bool {
			return e.TaskID == "workspace-event" && e.Scope == workspace
		}) {
			t.Fatalf("unexpected audit events at Workspace scope: %+v", visible.Events)
		}
		checkpoint := unpack[auditCheckpoint](t, ea3Scoped(t, f, 201, "POST", exports, "exporter", map[string]any{
			"scope": workspace, "query": eventFilters{Action: "fixture.scope"}, "snapshot": true,
		}))
		if checkpoint.Scope != workspace || !checkpoint.Snapshot {
			t.Fatalf("unexpected snapshot checkpoint: %+v", checkpoint)
		}
		add(workspace, "post-snapshot")
		path := exports + "/" + checkpoint.ID
		page := unpack[auditDelivery](t, ea3Scoped(t, f, 200, "GET", path, "exporter", nil))
		if len(page.Events) != 2 || page.Events[0].TaskID != "workspace-event" || page.Events[1].TaskID != "project-event" {
			t.Fatalf("unexpected Workspace snapshot: %+v", page.Events)
		}
		ea3Exec(t, db, `INSERT INTO gateway_admin_actors (id,issuer,subject) VALUES ('actor-exporter','fixture','exporter')`)
		ea3Exec(t, db, `INSERT INTO gateway_admin_grant_revocations (actor_id,permission,workspace_id,project_id)
			VALUES ('actor-exporter','audit.read','alpha','ops')`)
		visible = unpack[auditEventPage](t, ea3Scoped(t, f, 200, "GET", list, "exporter", nil))
		if len(visible.Events) != 2 || slices.ContainsFunc(visible.Events, func(e enterpriseEvent) bool { return e.Scope.ProjectID != "" }) {
			t.Fatalf("audit returned an event after Project action revocation: %+v", visible.Events)
		}
		ea3Scoped(t, f, 403, "GET", path, "exporter", nil)
		ea3Scoped(t, f, 403, "POST", path+"/ack", "exporter", map[string]string{"cursor": page.DeliveryCursor})
	})
	create := func(source fixture, query eventFilters) auditCheckpoint {
		t.Helper()
		return unpack[auditCheckpoint](t, ea3Scoped(t, source, 201, "POST", exports, "exporter",
			map[string]any{"scope": Scope{WorkspaceID: "alpha", ProjectID: "qa"}, "query": query}))
	}
	ea3Scoped(t, f, 403, "POST", exports, "auditor", map[string]any{"scope": Scope{WorkspaceID: "alpha", ProjectID: "qa"}})
	ea3Scoped(t, f, 400, "POST", exports, "exporter", map[string]any{"scope": Scope{ProjectID: "qa"}})
	ea3Scoped(t, f, 404, "POST", exports, "exporter", map[string]any{"scope": Scope{WorkspaceID: "beta", ProjectID: "qa"}})
	ea3Scoped(t, f, 400, "POST", exports, "exporter", map[string]any{"scope": Scope{WorkspaceID: "alpha", ProjectID: "qa"}, "query": map[string]string{"q": ea3Input}})
	c := create(f, eventFilters{Action: "fixture.seed"})
	otherQuery := create(f, eventFilters{TaskID: "no-matching-events"})
	acked := create(f, eventFilters{TaskID: "target-00", From: &targetAt, Before: &at})
	ackedPath := exports + "/" + acked.ID
	exact := unpack[auditDelivery](t, ea3Scoped(t, f, 200, "GET", ackedPath, "exporter", nil))
	if len(exact.Events) != 1 {
		t.Fatalf("checkpoint ignored its structured time window: %+v", exact)
	}
	ea3Scoped(t, f, 200, "POST", ackedPath+"/ack", "exporter", map[string]string{"cursor": exact.DeliveryCursor})
	path := exports + "/" + c.ID
	pageWire := ea3Scoped(t, f, 200, "GET", path+"?limit=1&cursor="+c.Cursor, "exporter", nil)
	ea3NoSensitive(t, pageWire)
	page := unpack[auditDelivery](t, pageWire)
	if len(page.Events) != 1 || page.Events[0].TaskID != "target-00" || page.DeliveryCursor == "" || page.Cursor != c.Cursor {
		t.Fatalf("export did not start in write order: %s", pageWire.body)
	}
	ea3Scoped(t, f, 400, "GET", path+"?task_id=changed", "exporter", nil)
	ea3Scoped(t, f, 400, "GET", exports+"/"+otherQuery.ID+"?cursor="+c.Cursor, "exporter", nil)
	stop()
	restarted, _ := ea3OpenScoped(t, f, identity)
	f = restarted
	again := ea3Scoped(t, restarted, 200, "GET", path+"?limit=200", "exporter", nil)
	if !bytes.Equal(pageWire.body, again.body) {
		t.Fatalf("unacknowledged page changed after restart: %s / %s", pageWire.body, again.body)
	}
	revoked.Store(true)
	ea3Scoped(t, restarted, 404, "GET", path, "exporter", nil)
	ea3Scoped(t, restarted, 404, "POST", path+"/ack", "exporter", map[string]string{"cursor": page.DeliveryCursor})
	revoked.Store(false)
	for range 2 {
		ack := unpack[auditCheckpoint](t, ea3Scoped(t, restarted, 200, "POST", path+"/ack", "exporter",
			map[string]string{"cursor": page.DeliveryCursor}))
		if ack.Cursor != page.DeliveryCursor {
			t.Fatalf("ACK returned the wrong checkpoint: %+v", ack)
		}
	}
	ea3Scoped(t, restarted, 400, "GET", path+"?cursor="+c.Cursor, "exporter", nil)
	nextWire := ea3Scoped(t, restarted, 200, "GET", path+"?limit=1", "exporter", nil)
	next := unpack[auditDelivery](t, nextWire)
	if len(next.Events) != 1 || next.Events[0].TaskID != "target-01" ||
		next.Events[0].EventID == page.Events[0].EventID ||
		!slices.Contains([]string{first.Events[0].EventID, second.Events[0].EventID}, next.Events[0].EventID) {
		t.Fatalf("ACK lost ordering or stable event identity: %s", nextWire.body)
	}

	retention := "/admin/retention/purge"
	ea3Scoped(t, f, 403, "POST", retention, "auditor", map[string]any{"scope": Scope{}, "audit_before": at.Add(time.Hour)})
	auditOnly := unpack[retentionReport](t, f.want(200, "POST", retention, testAdmin, "", map[string]any{
		"scope": Scope{WorkspaceID: "alpha", ProjectID: "qa"}, "audit_before": at.Add(time.Hour),
	}))
	if len(auditOnly.Results) != 1 || auditOnly.Results[0].Count != 54 {
		t.Fatalf("audit cleanup did not honor its independent scope and cutoff: %+v", auditOnly)
	}
	if gone := unpack[auditEventPage](t, ea3Scoped(t, f, 200, "GET", audit+"?workspace_id=alpha&project_id=qa&action=fixture.seed", "auditor", nil)); len(gone.Events) != 0 {
		t.Fatalf("expired events remain visible in audit: %+v", gone)
	}
	if resent := ea3Scoped(t, f, 200, "GET", path, "exporter", nil); !bytes.Equal(resent.body, nextWire.body) {
		t.Fatalf("audit-only cleanup changed pending delivery: %s", resent.body)
	}
	purgeExport := func(scope Scope) {
		t.Helper()
		f.want(200, "POST", retention, testAdmin, "", map[string]any{"scope": scope, "export_before": at.Add(time.Hour)})
	}
	purgeExport(Scope{WorkspaceID: "beta", ProjectID: "qa"})
	ea3Scoped(t, f, 200, "GET", path, "exporter", nil)
	purgeExport(Scope{WorkspaceID: "alpha", ProjectID: "qa"})
	checkFault(t, ea3Scoped(t, f, 410, "GET", path, "exporter", nil), "cursor_expired")
	checkFault(t, ea3Scoped(t, f, 410, "POST", path+"/ack", "exporter", map[string]string{"cursor": next.DeliveryCursor}), "cursor_expired")
	ea3Scoped(t, f, 200, "GET", exports+"/"+otherQuery.ID, "exporter", nil)
	ea3Scoped(t, f, 200, "GET", ackedPath, "exporter", nil)
	rebuilt := create(f, eventFilters{Action: "fixture.seed"})
	if remaining := unpack[auditDelivery](t, ea3Scoped(t, f, 200, "GET", exports+"/"+rebuilt.ID, "exporter", nil)); len(remaining.Events) != 0 {
		t.Fatalf("new checkpoint read beyond retained boundary: %+v", remaining)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE project_id='qa' AND workspace_id='alpha' AND action='fixture.seed'`).
		Scan(&count); err != nil || count != 0 {
		t.Fatalf("events beyond both retention windows remain on disk: %d (%v)", count, err)
	}
}

func TestPostgresEA3PublishedReleaseProjection(t *testing.T) {
	const author, reviewer, auditor, otherAuditor, operator = "author", "reviewer", "auditor-alpha", "auditor-beta", "operator"
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	f := postgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		author:       {{Role: workbenchSuperadmin}},
		reviewer:     {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: scope.WorkspaceID}}},
		auditor:      {{Role: workbenchAudit, Scope: Scope{WorkspaceID: scope.WorkspaceID}, Permissions: []string{PermissionAuditExport}}},
		otherAuditor: {{Role: workbenchAudit, Scope: Scope{WorkspaceID: "beta"}}},
		operator:     {{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: scope.WorkspaceID}}},
	}))
	policy := basicPolicy()
	policy.ModelRequestBudget = 10
	f.project("alpha", policy, policy, "qa")
	f.project("beta", policy, policy, "qa")
	seedResourceGatewayModel(t, f, "alpha", "beta")
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", resourceGatewayAgent(testAgent))
	target := releaseProjectPath(scope) + "/agents/" + testAgent
	for _, workspace := range []string{"alpha", "beta"} {
		path := releaseProjectPath(Scope{WorkspaceID: workspace, ProjectID: "qa"}) + "/agents/" + testAgent
		f.want(200, "PUT", path, testAdmin, "", map[string]any{
			"allow_project_customization": true,
			"agent_resource_delegation":   agentresources.Delegation{WriteDomainInstructions: workspace == scope.WorkspaceID},
		})
	}
	token := f.key("alpha", "qa").Token
	const sensitive = "EA3-SYNTH-RELEASE-INSTRUCTIONS"
	settings := releaseAssignmentSettings{AllowProjectCustomization: true, Customization: AgentCustomization{DomainInstructions: sensitive}}
	draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", target+"/drafts", author, releaseBody(1, "proposal", settings)))
	path := target + "/drafts/" + draft.DraftID
	f.releaseWant(200, "POST", path+"/preflight", author, releaseExpected(1))
	f.releaseWant(200, "POST", path+"/reject", reviewer, releaseExpected(1))
	f.releaseWant(200, "PATCH", path, author, map[string]any{"expected_draft_version": 1, "change_reason_code": "instruction_update"})
	checkFault(t, f.releaseWant(409, "POST", path+"/approve", reviewer, releaseExpected(1)), "version_conflict")
	f.releaseWant(200, "POST", path+"/preflight", author, releaseExpected(2))
	f.releaseWant(200, "POST", path+"/approve", reviewer, releaseExpected(2))
	published := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", path+"/publish", author, releaseExpected(2)))
	publicationPath := pw07PublicationPath(scope)
	publication := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", publicationPath+"/drafts", author,
		releaseBody(0, "proposal", workbenchPublicationSettings{
			DirectAgentIDs: []string{testAgent},
			Groups:         map[string]workbenchGroup{},
			Agents:         map[string]workbenchAgentPin{testAgent: {CompanyRevision: 1, AssignmentRevision: published.Revision}},
		})))
	pw07Publish(t, f, publication, publicationPath, author, reviewer)
	taskID := f.submit(token, taskInput("published-config"))

	restore := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", target+"/revisions/1/restore", author, createReleaseRequest{
		BaseRevision: &published.Revision, ChangeReasonCode: "restore_previous_configuration",
	}))
	path = target + "/drafts/" + restore.DraftID
	f.releaseWant(200, "POST", path+"/preflight", author, releaseExpected(1))
	f.releaseWant(200, "POST", path+"/approve", reviewer, releaseExpected(1))
	restored := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", path+"/publish", author, releaseExpected(1)))
	if published.Revision != 2 || restored.Revision != 3 {
		t.Fatalf("unexpected revision sequence %d → %d", published.Revision, restored.Revision)
	}

	const audit = "/admin/audit/events"
	type expectedEvent struct {
		action, outcome, reason, change, actor string
		draftID                                string
		draftVersion, revision, previous, from int64
	}
	var restoredEvent enterpriseEvent
	for _, want := range []expectedEvent{
		{"revision.reject", "ok", "rejected", "proposal", reviewer, draft.DraftID, 1, 0, 0, 0},
		{"revision.approve", "blocked", "version_conflict", "instruction_update", reviewer, draft.DraftID, 2, 0, 0, 0},
		{"revision.approve", "ok", "approved", "instruction_update", reviewer, draft.DraftID, 2, 0, 0, 0},
		{"revision.publish", "ok", "published", "instruction_update", author, draft.DraftID, 2, 2, 1, 0},
		{"revision.rollback", "ok", "restored", "restore_previous_configuration", author, restore.DraftID, 1, 3, 2, 1},
	} {
		query := url.Values{"action": {want.action}, "outcome": {want.outcome}, "q": {want.draftID}}
		res := f.releaseWant(200, "GET", audit+"?"+query.Encode(), auditor, nil)
		ea3NoSensitive(t, res, sensitive, token)
		events := unpack[auditEventPage](t, res).Events
		if len(events) != 1 {
			t.Fatalf("wanted one %s/%s event, got %s", want.action, want.outcome, res.body)
		}
		e := events[0]
		role := workbenchSuperadmin
		if want.actor == reviewer {
			role = workbenchWorkspaceAdmin
		}
		if e.Scope != scope || e.AgentID != testAgent || e.Actor == nil || e.Actor.ID != want.actor || e.Actor.Role != string(role) ||
			e.ReasonCode != want.reason || e.ChangeReasonCode != want.change || e.DraftID != want.draftID ||
			e.DraftVersion != want.draftVersion || e.Revision != want.revision || e.PreviousRevision != want.previous ||
			e.RestoredFromRevision != want.from {
			t.Fatalf("release event metadata does not match committed operation: %+v", e)
		}
		if want.action == "revision.rollback" {
			restoredEvent = e
		}
	}
	if !restoredEvent.At.Equal(restored.PublishedAt) {
		t.Fatalf("rollback event time %s does not match publication %s", restoredEvent.At, restored.PublishedAt)
	}
	invisible := f.releaseWant(200, "GET", audit+"?q="+url.QueryEscape(restore.DraftID), otherAuditor, nil)
	if got := unpack[auditEventPage](t, invisible); len(got.Events) != 0 {
		t.Fatalf("same-name Workspace saw another Project's release: %s", invisible.body)
	}
	f.releaseWant(404, "GET", audit+"?workspace_id=alpha&project_id=qa", otherAuditor, nil)

	checkpoint := unpack[auditCheckpoint](t, f.releaseWant(201, "POST", "/admin/audit/exports", auditor, map[string]any{
		"scope": scope, "query": eventFilters{Action: "revision.rollback"},
	}))
	delivery := f.releaseWant(200, "GET", "/admin/audit/exports/"+checkpoint.ID, auditor, nil)
	ea3NoSensitive(t, delivery, sensitive, token)
	events := unpack[auditDelivery](t, delivery).Events
	if len(events) != 1 || events[0].EventID != restoredEvent.EventID || events[0].RestoredFromRevision != 1 {
		t.Fatalf("rollback export lost the persisted event or its version: %s", delivery.body)
	}

	details := f.releaseWant(200, "GET", "/admin/tasks/"+taskID+"/diagnostics", operator, nil)
	ea3NoSensitive(t, details, sensitive, token)
	diagnostic := unpack[taskDiagnostic](t, details)
	if diagnostic.Config.AgentRevision != 1 || diagnostic.Config.AssignmentRevision != 2 ||
		diagnostic.Config.PolicyVersion != 1 || !slices.ContainsFunc(diagnostic.Events, func(e telemetryEvent) bool {
		return e.Action == "task.create" && e.AgentRevision == 1 && e.AssignmentRevision == 2 && e.PolicyVersion == 1
	}) {
		t.Fatalf("rollback changed the task's original release snapshot: %s", details.body)
	}
}

package gateway

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
)

func TestPostgresNodeDirectModelAccounting(t *testing.T) {
	f := postgresFixture(t)
	other := f
	other.base = other.start()
	policy := basicPolicy("qa")
	policy.ModelRequestBudget = 4
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	alpha := f.key("alpha", "qa").Token

	const alphaModel = "/admin/projects/alpha/models/assist"
	const providerCredential = "synthetic-provider-credential"
	gatewayModel := unpack[Model](t, f.want(200, "PUT", alphaModel, testAdmin, "", map[string]any{
		"name": "Assist", "enabled": true, "endpoint": "https://example.invalid/v1/chat/completions",
		"model": "provider-assistant", "credential": providerCredential,
	}))
	if !gatewayModel.CredentialConfigured || !slices.Equal(gatewayModel.Routes, []string{routeGateway}) {
		t.Fatalf("legacy model configuration: %+v", gatewayModel)
	}
	directModel := map[string]any{"name": "Assist", "enabled": true, "routes": []string{routeNodeDirect}}
	badModel := map[string]any{
		"name": "Assist", "enabled": true, "routes": []string{routeNodeDirect}, "credential": providerCredential,
	}
	checkFault(t, f.want(400, "PUT", alphaModel, testAdmin, "", badModel), "invalid_request")
	f.want(200, "PUT", alphaModel, testAdmin, "", directModel)
	f.want(200, "PUT", "/admin/projects/beta/models/assist", testAdmin, "", directModel)
	model := unpack[Model](t, f.want(200, "PUT", alphaModel, testAdmin, "", map[string]any{
		"name": "Assist", "enabled": true,
	}))
	if model.CredentialConfigured || model.Endpoint != "" || model.Model != "" ||
		!slices.Equal(model.Routes, []string{routeNodeDirect}) || model.Version != gatewayModel.Version+2 {
		t.Fatalf("direct model did not clear the Gateway binding or preserve its routes: %+v", model)
	}
	const directAgent = "direct-agent"
	f.addAgent(directAgent, "work", routeNodeDirect, 3)
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", directAgent)
	f.assignAgent("alpha", "qa", testAgent)

	const node = "direct"
	const nodePath = "/nodes/" + node
	issued := unpack[struct {
		Node  Node   `json:"node"`
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": node, "name": node, "kind": "worker", "mode": "managed", "model_route": routeNodeDirect,
		"pool_id": "shared", "capacity": 1, "project_ids": []string{"alpha", "beta"},
	}))
	token := issued.Token
	if issued.Node.ModelRoute != routeNodeDirect || issued.Node.ReadyModels == nil || len(*issued.Node.ReadyModels) != 0 {
		t.Fatalf("direct node metadata: %+v", issued.Node)
	}
	legacy := f.node("legacy", "managed", "alpha")
	report := map[string]any{
		"kind": "worker", "model_route": routeNodeDirect, "capabilities": []string{"work"},
		"ready_models": map[string][]string{"beta": {"assist"}},
	}
	checkFault(t, f.want(409, "POST", nodePath+"/register", token, "", map[string]any{}), "invalid_state")
	checkFault(t, f.want(404, "POST", nodePath+"/register", legacy, "", report), "not_found")
	beat := unpack[nodeHeartbeat](t, f.want(200, "POST", nodePath+"/register", token, "", report))
	if beat.Agent.ModelRoute != routeNodeDirect {
		t.Fatalf("registration returned route %q", beat.Agent.ModelRoute)
	}
	checkFault(t, f.want(400, "POST", nodePath+"/heartbeat", token, "", map[string]any{
		"ready_models": map[string][]string{"other": {"assist"}},
	}), "invalid_request")
	f.want(200, "POST", nodePath+"/heartbeat", token, "", nil)

	ready := func(project string) []string {
		t.Helper()
		for _, n := range unpack[map[string][]Node](t, f.want(200, "GET", "/admin/nodes", testAdmin, "", nil))["nodes"] {
			if n.ID == node && n.ReadyModels != nil {
				return (*n.ReadyModels)[project]
			}
		}
		t.Fatal("direct node readiness was not returned")
		return nil
	}
	if len(ready("alpha")) != 0 || !slices.Equal(ready("beta"), []string{"assist"}) {
		t.Fatal("model readiness was not isolated by project")
	}
	modeled := taskInput("direct-model-task")
	modeled.Target.ID = directAgent
	taskID := f.submit(alpha, modeled)
	f.submit(alpha, taskInput("unmodeled"))
	if task := f.task(alpha, taskID); task.ReasonCode != reasonModelNotReady {
		t.Fatalf("missing direct model readiness: %+v", task)
	}
	f.claim(204, node, token, "poll")
	f.want(204, "POST", "/nodes/legacy/claim", legacy, "", map[string]string{"request_id": "wrong-route", "task_id": taskID})
	f.want(200, "POST", nodePath+"/heartbeat", token, "", map[string]any{"ready_models": map[string][]string{}})
	if len(ready("beta")) != 0 {
		t.Fatal("empty readiness report did not clear project models")
	}
	f.want(200, "POST", nodePath+"/heartbeat", token, "", map[string]any{
		"ready_models": map[string][]string{"alpha": {"assist"}},
	})
	a := other.claim(200, node, token, "poll")
	if a.TaskID != taskID || a.ModelRoute != routeNodeDirect || a.ModelRequests != 3 {
		t.Fatalf("direct work assignment: %+v", a)
	}
	modelPath := nodePath + "/attempts/" + a.AttemptID + "/model"
	checkFault(t, f.want(403, "POST", modelPath, token, "", modelCall{
		Version: a.LeaseVersion, RequestID: "wrong-route", Request: json.RawMessage(`{"messages":[{}]}`),
	}), "policy_denied")

	digest := strings.Repeat("a", 64)
	reserveBody := func(id, sha string) map[string]any {
		return map[string]any{"lease_version": a.LeaseVersion, "request_id": id, "request_sha256": sha}
	}
	settle := func(code int, id, status string) wireResponse {
		t.Helper()
		return f.want(code, "POST", modelPath+"/settle", token, "", map[string]any{
			"lease_version": a.LeaseVersion, "request_id": id, "status": status,
		})
	}
	checkFault(t, settle(404, "missing", modelSucceeded), "not_found")
	checkFault(t, f.want(400, "POST", modelPath+"/reserve", token, "", reserveBody("one", strings.ToUpper(digest))), "invalid_request")

	var replies [2]wireResponse
	var errs [2]error
	var concurrent sync.WaitGroup
	for i, instance := range []fixture{f, other} {
		concurrent.Add(1)
		go func() {
			defer concurrent.Done()
			replies[i], errs[i] = instance.exchange("POST", modelPath+"/reserve", token, "", reserveBody("one", digest))
		}()
	}
	concurrent.Wait()
	dispatches := 0
	for i, wire := range replies {
		if errs[i] != nil || wire.code != 200 {
			t.Fatalf("reserve retry failed: %v, %d %s", errs[i], wire.code, wire.body)
		}
		r := unpack[modelReserveReply](t, wire)
		if r.RequestID != "one" || r.Status != modelReserved {
			t.Fatalf("unexpected reserve response: %+v", r)
		}
		if r.Dispatch {
			dispatches++
			if r.DispatchBefore == nil || !r.DispatchBefore.Equal(a.ExpiresAt) || r.DispatchBefore.Location().String() != "UTC" {
				t.Fatalf("dispatch did not use the UTC lease expiry: %+v", r)
			}
		} else if r.DispatchBefore != nil {
			t.Fatalf("replay exposed a dispatch deadline: %+v", r)
		}
	}
	if dispatches != 1 {
		t.Fatalf("reserve allowed %d provider dispatches", dispatches)
	}
	checkFault(t, f.want(409, "POST", modelPath+"/reserve", token, "", reserveBody("one", strings.Repeat("b", 64))), "idempotency_conflict")
	settle(200, "one", modelSucceeded)

	policy.ModelRequestBudget = 1
	f.want(200, "PUT", "/admin/projects/alpha/policy", testAdmin, "", map[string]any{"expected_version": 1, "policy": policy})
	checkFault(t, f.want(409, "POST", modelPath+"/reserve", token, "", reserveBody("two", digest)), "model_budget_exhausted")
	policy.ModelRequestBudget = 4
	f.want(200, "PUT", "/admin/projects/alpha/policy", testAdmin, "", map[string]any{"expected_version": 2, "policy": policy})
	for _, id := range []string{"two", "three"} {
		r := unpack[modelReserveReply](t, f.want(200, "POST", modelPath+"/reserve", token, "", reserveBody(id, digest)))
		if !r.Dispatch {
			t.Fatalf("first reserve of %s did not dispatch: %+v", id, r)
		}
	}
	checkFault(t, f.want(409, "POST", modelPath+"/reserve", token, "", reserveBody("four", digest)), "model_budget_exhausted")

	f.want(200, "POST", "/tasks/"+a.TaskID+"/cancel", alpha, "alice", nil)
	checkFault(t, f.want(409, "POST", modelPath+"/reserve", token, "", reserveBody("four", digest)), "stale_lease")
	settle(200, "two", modelFailed)
	settle(200, "two", modelFailed)
	checkFault(t, settle(409, "two", modelSucceeded), "idempotency_conflict")
	checkFault(t, f.finish(409, node, token, a, "succeeded", "ref:old-result"), "stale_lease")
	f.finish(200, node, token, a, "cancelled", "")
	other.finish(200, node, token, a, "cancelled", "")

	restarted := f
	restarted.base = restarted.start()
	r := unpack[modelReserveReply](t, restarted.want(200, "POST", modelPath+"/reserve", token, "", reserveBody("three", digest)))
	if r.Dispatch || r.DispatchBefore != nil || r.Status != modelUnknown {
		t.Fatalf("reclaim did not persist an unknown receipt: %+v", r)
	}
	project := unpack[Project](t, restarted.want(200, "GET", "/admin/projects/alpha", testAdmin, "", nil))
	if project.ModelRequestsUsed != 3 || project.ModelRequestsReserved != 0 {
		t.Fatalf("incorrect durable model accounting: %+v", project)
	}
	audit := restarted.want(200, "GET", "/admin/audit?project_id=alpha&limit=200", testAdmin, "", nil)
	if bytes.Contains(audit.body, []byte(providerCredential)) || bytes.Contains(audit.body, []byte(digest)) {
		t.Fatal("model audit exposed binding or request data")
	}
	events := unpack[map[string][]AuditEvent](t, audit)["events"]
	for action, outcome := range map[string]string{"model.reserve": modelReserved, "model.settle": modelUnknown} {
		if !slices.ContainsFunc(events, func(e AuditEvent) bool {
			return e.NodeID == node && e.AttemptID == a.AttemptID && e.ModelRoute == routeNodeDirect &&
				e.RequestID == "three" && e.Action == action && e.Outcome == outcome
		}) {
			t.Fatalf("missing audit correlation for %s/%s", action, outcome)
		}
	}
	settle(200, "three", modelUnknown)
	checkFault(t, settle(409, "three", modelSucceeded), "idempotency_conflict")

	f.want(200, "POST", nodePath+"/heartbeat", token, "", nil)
	f.want(200, "PATCH", "/admin/company-agents/"+directAgent, testAdmin, "", map[string]int{"model_requests": 1})
	modeled.IdempotencyKey = "version-fenced"
	f.submit(alpha, modeled)
	a = f.claim(200, node, token, "next-model")
	modelPath = nodePath + "/attempts/" + a.AttemptID + "/model"
	f.want(200, "PUT", alphaModel, testAdmin, "", directModel)
	checkFault(t, f.want(403, "POST", modelPath+"/reserve", token, "", reserveBody("old-version", digest)), "policy_denied")
	f.finish(200, node, token, a, "cancelled", "")
}

func TestPostgresExternalNodeScope(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy("qa", "ops", "other")
	policy.MaxConcurrency, policy.ModelRequestBudget = 2, 1
	f.project("alpha", policy, policy)
	f.gatewayModel("alpha", true)
	f.addAgent("managed-agent", "work", routeGateway, 1)
	f.addAgent(testAgent, "work", routeExternal, 0, "records.read")
	f.assignAgent("alpha", "qa", "managed-agent")
	f.assignAgent("alpha", "qa", testAgent)
	f.assignAgent("alpha", "ops", testAgent)
	token := f.key("alpha", "qa", "ops", "other").Token
	form := map[string]any{
		"id": "external", "name": "External", "kind": "worker", "mode": "self_managed", "model_route": routeExternal,
		"pool_id": "shared", "capacity": 1, "project_ids": []string{"alpha"}, "workspace_ids": []string{"qa", "ops"},
	}
	form["capacity"] = 2
	checkFault(t, f.want(400, "POST", "/admin/nodes", testAdmin, "", form), "invalid_request")
	form["capacity"], form["workspace_ids"] = 1, []string{"foreign"}
	checkFault(t, f.want(400, "POST", "/admin/nodes", testAdmin, "", form), "invalid_request")
	form["workspace_ids"] = []string{"qa", "ops"}
	issued := unpack[struct {
		Node  Node   `json:"node"`
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", form))
	const nodePath = "/nodes/external"
	const adminPath = "/admin/nodes/external"
	nodeToken := issued.Token
	if !slices.Equal(issued.Node.WorkspaceIDs, []string{"ops", "qa"}) {
		t.Fatalf("external workspace scope: %+v", issued.Node)
	}
	checkFault(t, f.want(409, "POST", nodePath+"/register", nodeToken, "", map[string]any{
		"kind": "manager", "model_route": routeExternal,
	}), "invalid_state")
	f.want(200, "POST", nodePath+"/register", nodeToken, "", map[string]any{
		"kind": "worker", "model_route": routeExternal, "capabilities": []string{"work"},
	})
	checkFault(t, f.want(400, "POST", nodePath+"/heartbeat", nodeToken, "", map[string]any{
		"ready_models": map[string][]string{"alpha": {"assist"}},
	}), "invalid_request")
	form["model_route"] = routeNone
	checkFault(t, f.want(409, "PUT", adminPath, testAdmin, "", form), "invalid_state")
	delete(form, "model_route")
	delete(form, "workspace_ids")
	n := unpack[Node](t, f.want(200, "PUT", adminPath, testAdmin, "", form))
	if n.ModelRoute != routeExternal || !slices.Equal(n.WorkspaceIDs, []string{"ops", "qa"}) {
		t.Fatalf("node update lost its issued scope: %+v", n)
	}

	agents := unpack[map[string][]CompanyAgentSummary](t, f.want(200, "GET", "/agents?workspace_id=other", token, "alice", nil))
	if len(agents["agents"]) != 0 {
		t.Fatalf("unassigned workspace saw the business agent: %+v", agents)
	}
	f.want(404, "POST", "/resources/leases", token, "alice", map[string]string{
		"node_id": "external", "workspace_id": "other", "idempotency_key": "out-of-scope",
	})
	modeled, outside := taskInput("managed"), taskInput("outside")
	modeled.Target.ID = "managed-agent"
	f.assignAgent("alpha", "other", testAgent)
	otherKey := f.key("alpha", "other").Token
	for _, id := range []string{f.submit(token, modeled), f.submit(otherKey, outside)} {
		f.want(204, "POST", nodePath+"/claim", nodeToken, "", map[string]string{"request_id": id, "task_id": id})
	}
	f.claim(204, "external", nodeToken, "external-poll")
	allowed := taskInput("allowed")
	opsKey := f.key("alpha", "ops").Token
	id := f.submit(opsKey, allowed)
	a := f.claim(200, "external", nodeToken, "external-poll")
	if a.TaskID != id || a.UserID != "alice" || a.WorkspaceID != "ops" || a.ModelRoute != routeExternal {
		t.Fatalf("external assignment lost its route or original user scope: %+v", a)
	}
	grantPath := nodePath + "/attempts/" + a.AttemptID + "/tool-grants"
	arguments := map[string]string{"record": "fixture"}
	grantBody := map[string]any{
		"lease_version": a.LeaseVersion, "tool_id": "records.read", "call_id": "read", "arguments": arguments,
	}
	grant := unpack[ToolGrant](t, f.want(200, "POST", grantPath, nodeToken, "", grantBody))
	form["workspace_ids"] = []string{"qa"}
	f.want(200, "PUT", adminPath, testAdmin, "", form)

	beatWire := f.want(200, "POST", nodePath+"/heartbeat", nodeToken, "", map[string]any{
		"leases": []leaseReference{{AttemptID: a.AttemptID, LeaseVersion: a.LeaseVersion}},
	})
	beat := unpack[nodeHeartbeat](t, beatWire)
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested || beat.Assignments[0].ReasonCode != "policy_revoked" ||
		beat.Assignments[0].AssignmentWork != nil || !beat.Assignments[0].ExpiresAt.Equal(a.ExpiresAt) {
		t.Fatalf("scope revocation did not fence renewal or clear work: %s", beatWire.body)
	}
	checkFault(t, f.want(403, "POST", grantPath, nodeToken, "", grantBody), "policy_denied")
	checkFault(t, f.want(403, "POST", "/tool-grants/"+grant.ID+"/consume", token, "alice", map[string]any{
		"arguments": arguments,
	}), "policy_denied")
	checkFault(t, f.finish(409, "external", nodeToken, a, "succeeded", "ref:outside"), "stale_lease")
	nextID := f.submit(token, taskInput("next"))
	f.claim(204, "external", nodeToken, "after-scope-update")
	f.finish(200, "external", nodeToken, a, "cancelled", "")
	next := f.claim(200, "external", nodeToken, "after-scope-update")
	if next.TaskID != nextID {
		t.Fatalf("reclaim did not release the external node seat: %+v", next)
	}
	f.finish(200, "external", nodeToken, next, "succeeded", "ref:done")
	if task := f.task(token, nextID); task.ResultRef != "ref:done" {
		t.Fatalf("owner could not retrieve external result: %+v", task)
	}
}

package gateway

import (
	"bytes"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
)

func TestPostgresNodeDirectModelAccounting(t *testing.T) {
	f := newPostgresFixture(t).withResourceHosts(routeNodeDirect, []Scope{{WorkspaceID: "alpha", ProjectID: "qa"}}, "direct")
	f.base = f.start()
	other := f
	other.base = other.start()
	policy := basicPolicy()
	policy.ModelRequestBudget = 4
	f.project("alpha", policy, policy, "qa")
	f.project("beta", policy, policy, "qa")
	alphaKey := f.key("alpha", "qa")
	alpha := alphaKey.Token
	app := openEnterprise(t, f.config, f.adminConfig())
	const projectPath = "/admin/workspaces/alpha/projects/qa"
	alphaProject := NodeProject{WorkspaceID: "alpha", ProjectID: "qa"}
	betaProject := NodeProject{WorkspaceID: "beta", ProjectID: "qa"}

	const providerCredential = "synthetic-provider-credential"
	model := ea5SetupOpenAIModel(t, f, "fixture-direct", "https://example.invalid/v1", providerCredential, "assist", []string{routeNodeDirect}, nil)
	f.grantProvider("alpha", model.ProviderID)
	binding := strings.Repeat("b", 64)
	ea5Price(t, f, model, routeNodeDirect, primaryModelRoute, "TWD", binding, 1, time.Now().Add(-time.Hour), "10", "20", 5)
	accounting := func(r *http.Request) {
		r.Header.Set(modelmeter.AccountingHeader, "1")
		r.Header.Set(modelmeter.BindingHeader, binding)
	}
	directRequest := func(instance fixture, code int, path, credential string, body any) wireResponse {
		t.Helper()
		got, err := instance.exchange("POST", path, credential, "", body, accounting)
		if err != nil || got.code != code {
			t.Fatalf("%s returned %d, want %d: %v %s", path, got.code, code, err, got.body)
		}
		return got
	}
	const directAgent = "direct-agent"
	direct := consumerFixtureSnapshot(directAgent, "work", 3)
	direct.ProviderID, direct.ModelID, direct.ModelRoute = model.ProviderID, model.ModelID, routeNodeDirect
	f.addConsumerAgent(direct)
	f.assignAgent("alpha", "qa", directAgent)

	const node = "direct"
	const nodePath = "/nodes/" + node
	issued := unpack[struct {
		Node  Node   `json:"node"`
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": node, "name": node, "kind": "worker", "mode": "managed", "model_route": routeNodeDirect,
		"pool_id": "shared", "capacity": 1, "projects": []NodeProject{alphaProject, betaProject},
	}))
	token := issued.Token
	if issued.Node.ModelRoute != routeNodeDirect || issued.Node.ReadyModels == nil || len(*issued.Node.ReadyModels) != 0 {
		t.Fatalf("direct node metadata: %+v", issued.Node)
	}
	gatewayNode := f.node("gateway-worker", "managed", "alpha")
	report := map[string]any{
		"kind": "worker", "model_route": routeNodeDirect, "capabilities": []string{"work"},
		"ready_models":                []ProjectReadyModels{{NodeProject: betaProject, ModelIDs: []string{testModel}}},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	}
	checkFault(t, f.want(409, "POST", nodePath+"/register", token, "", map[string]any{}), "invalid_state")
	checkFault(t, f.want(404, "POST", nodePath+"/register", gatewayNode, "", report), "not_found")
	beat := unpack[nodeHeartbeat](t, directRequest(f, 200, nodePath+"/register", token, report))
	if beat.Agent.ModelRoute != routeNodeDirect {
		t.Fatalf("registration returned route %q", beat.Agent.ModelRoute)
	}
	checkFault(t, f.beatWant(400, nodePath, token, map[string]any{
		"ready_models": []ProjectReadyModels{{NodeProject: NodeProject{WorkspaceID: "alpha", ProjectID: "other"}, ModelIDs: []string{testModel}}},
	}, accounting), "invalid_request")
	f.beatWant(200, nodePath, token, nil, accounting)

	ready := func(workspace string) []string {
		t.Helper()
		for _, n := range unpack[map[string][]Node](t, f.want(200, "GET", "/admin/nodes", testAdmin, "", nil))["nodes"] {
			if n.ID == node && n.ReadyModels != nil {
				return n.reportedModels(workspace, "qa")
			}
		}
		t.Fatal("direct node readiness was not returned")
		return nil
	}
	if len(ready("alpha")) != 0 || !slices.Equal(ready("beta"), []string{"assist"}) {
		t.Fatal("model readiness was not isolated by project")
	}
	taskID, err := seedAgentTask(t, app, alphaKey.Key, direct, "direct-model-task")
	if err != nil {
		t.Fatal(err)
	}
	if task := f.task(alpha, taskID); task.ReasonCode != reasonModelNotReady {
		t.Fatalf("missing direct model readiness: %+v", task)
	}
	claim := func(code int, id string) assignment {
		t.Helper()
		got := directRequest(other, code, nodePath+"/claim", token, map[string]string{"request_id": id})
		if code != 200 {
			return assignment{}
		}
		a := unpack[map[string]assignment](t, got)["assignment"]
		other.loadTaskResources(node, token, a)
		return a
	}
	claim(204, "poll")
	f.want(204, "POST", "/nodes/gateway-worker/claim", gatewayNode, "", map[string]string{"request_id": "wrong-route", "task_id": taskID})
	f.beatWant(200, nodePath, token, map[string]any{"ready_models": []ProjectReadyModels{}}, accounting)
	if len(ready("beta")) != 0 {
		t.Fatal("empty readiness report did not clear project models")
	}
	f.beatWant(200, nodePath, token, map[string]any{
		"ready_models": []ProjectReadyModels{{NodeProject: alphaProject, ModelIDs: []string{testModel}}},
	}, accounting)
	// A transport without its own accounting declaration must preserve registration readiness.
	f.beatWant(200, nodePath, token, nil)
	a := claim(200, "poll")
	if a.TaskID != taskID || a.ModelRoute != routeNodeDirect || a.ModelRequests != 3 {
		t.Fatalf("direct work assignment: %+v", a)
	}
	modelPath := nodePath + "/attempts/" + a.AttemptID + "/model"
	checkFault(t, f.want(403, "POST", modelPath, token, "", modelCall{
		Version: a.LeaseVersion, RequestID: "wrong-route", Request: json.RawMessage(`{"messages":[{}]}`),
	}), "policy_denied")

	digest := strings.Repeat("a", 64)
	reserve := map[string]any{"lease_version": a.LeaseVersion, "request_id": "one", "request_sha256": digest}
	bad := maps.Clone(reserve)
	bad["request_sha256"] = strings.ToUpper(digest)
	checkFault(t, directRequest(f, 400, modelPath+"/reserve", token, bad), "invalid_request")

	for _, instance := range []fixture{f, other} {
		held := unpack[modelReserveReply](t, directRequest(instance, 200, modelPath+"/reserve", token, reserve))
		if held.Dispatch || held.LedgerState != ledgerReserved || held.Accounting != 1 {
			t.Fatalf("reserve must hold the request before authorizing dispatch: %+v", held)
		}
	}
	bad["request_sha256"] = strings.Repeat("c", 64)
	checkFault(t, directRequest(f, 409, modelPath+"/reserve", token, bad), "idempotency_conflict")
	start := maps.Clone(reserve)
	start["route_attempt"] = 1
	first := unpack[modelReserveReply](t, directRequest(other, 200, modelPath+"/start", token, start))
	replay := unpack[modelReserveReply](t, directRequest(f, 200, modelPath+"/start", token, start))
	if !first.Dispatch || first.DispatchToken == "" || replay.Dispatch || replay.DispatchToken != "" {
		t.Fatal("start replay must preserve the single dispatch authorization")
	}
	settle := map[string]any{
		"lease_version": a.LeaseVersion, "request_id": "one", "route_attempt": 1, "status": modelSucceeded,
		"usage": map[string]int{"input_tokens": 2, "output_tokens": 1},
	}
	directRequest(f, 200, modelPath+"/settle", token, settle)
	directRequest(other, 200, modelPath+"/settle", token, settle)
	f.finish(200, node, token, a, "succeeded", "ref:done")
	project := unpack[Project](t, f.want(200, "GET", projectPath, testAdmin, "", nil))
	if project.ModelRequestsUsed != 1 || project.ModelRequestsReserved != 0 {
		t.Fatalf("incorrect durable model accounting: %+v", project)
	}
	audit := f.want(200, "GET", "/admin/audit?workspace_id=alpha&project_id=qa&limit=200", testAdmin, "", nil)
	if bytes.Contains(audit.body, []byte(providerCredential)) || bytes.Contains(audit.body, []byte(digest)) {
		t.Fatal("model audit exposed binding or request data")
	}

	direct.ModelRequests = 1
	f.want(200, "PATCH", "/admin/company-agents/"+directAgent, testAdmin, "", map[string]int64{"model_requests": direct.ModelRequests})
	if _, err := seedAgentTask(t, app, alphaKey.Key, direct, "version-fenced"); err != nil {
		t.Fatal(err)
	}
	a = claim(200, "next-model")
	modelPath = nodePath + "/attempts/" + a.AttemptID + "/model"
	f.want(200, "PUT", providerAdminPath+"/"+model.ProviderID+"/models/"+model.ModelID,
		testAdmin, "", map[string]bool{"enabled": false})
	reserve["lease_version"], reserve["request_id"] = a.LeaseVersion, "old-version"
	checkFault(t, directRequest(f, 403, modelPath+"/reserve", token, reserve), "policy_denied")
	f.finish(200, node, token, a, "cancelled", "")

}

func TestPostgresExternalNodeScope(t *testing.T) {
	f := newPostgresFixture(t).withResourceHosts(routeExternal, []Scope{
		{WorkspaceID: "alpha", ProjectID: "qa"}, {WorkspaceID: "alpha", ProjectID: "ops"},
	}, "external")
	f.base = f.start()
	policy := basicPolicy()
	policy.MaxConcurrency, policy.ModelRequestBudget = 2, 1
	f.project("alpha", policy, policy, "qa", "ops", "other")
	f.gatewayModel("alpha", true)
	f.addAgent("managed-agent", "work", routeGateway, 1)
	const externalProvider = "fixture-manager"
	f.externalProvider("alpha", externalProvider, testModel)
	external := consumerFixtureSnapshot(testAgent, "work", 0)
	external.ProviderID, external.ModelRoute, external.Tools = externalProvider, routeExternal, []string{"records.read"}
	f.addConsumerAgent(external)
	f.assignAgent("alpha", "qa", "managed-agent")
	f.assignAgent("alpha", "qa", testAgent)
	f.assignAgent("alpha", "ops", testAgent)
	qaKey := f.key("alpha", "qa")
	opsKey := f.key("alpha", "ops")
	otherKey := f.key("alpha", "other")
	qa := NodeProject{WorkspaceID: "alpha", ProjectID: "qa"}
	ops := NodeProject{WorkspaceID: "alpha", ProjectID: "ops"}
	form := map[string]any{
		"id": "external", "name": "External", "kind": "worker", "mode": "self_managed", "model_route": routeExternal,
		"pool_id": "shared", "capacity": 1, "projects": []NodeProject{ops},
	}
	form["capacity"] = 2
	checkFault(t, f.want(400, "POST", "/admin/nodes", testAdmin, "", form), "invalid_request")
	form["capacity"], form["projects"] = 1, []NodeProject{qa, ops}
	checkFault(t, f.want(400, "POST", "/admin/nodes", testAdmin, "", form), "invalid_request")
	form["projects"] = []NodeProject{{WorkspaceID: "alpha", ProjectID: "foreign"}}
	checkFault(t, f.want(404, "POST", "/admin/nodes", testAdmin, "", form), "not_found")
	form["projects"] = []NodeProject{ops}
	issued := unpack[struct {
		Node  Node   `json:"node"`
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", form))
	const nodePath = "/nodes/external"
	const adminPath = "/admin/nodes/external"
	nodeToken := issued.Token
	if len(issued.Node.Projects) != 1 {
		t.Fatalf("external workspace scope: %+v", issued.Node)
	}
	checkFault(t, f.want(409, "POST", nodePath+"/register", nodeToken, "", map[string]any{
		"kind": "manager", "model_route": routeExternal,
	}), "invalid_state")
	f.want(200, "POST", nodePath+"/register", nodeToken, "", map[string]any{
		"kind": "worker", "model_route": routeExternal, "capabilities": []string{"work"},
		"worker_pools":                []workerPool{{PoolID: "main", ProviderID: externalProvider, Model: testModel, Capacity: 1}},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	})
	checkFault(t, f.beatWant(400, nodePath, nodeToken, map[string]any{
		"ready_models": []ProjectReadyModels{{NodeProject: ops, ModelIDs: []string{testModel}}},
	}), "invalid_request")
	form["model_route"] = routeNone
	checkFault(t, f.want(409, "PUT", adminPath, testAdmin, "", form), "invalid_state")
	delete(form, "model_route")
	n := unpack[Node](t, f.want(200, "PUT", adminPath, testAdmin, "", form))
	if n.ModelRoute != routeExternal || len(n.Projects) != 1 {
		t.Fatalf("node update lost its issued scope: %+v", n)
	}

	targets := unpack[struct {
		Targets []workbenchTargetRoute `json:"targets"`
	}](t, f.want(200, "GET", "/targets", otherKey.Token, "alice", nil))
	if len(targets.Targets) != 0 {
		t.Fatal("unpublished Project saw a business target")
	}
	f.want(404, "POST", "/resources/leases", qaKey.Token, "alice", map[string]string{
		"node_id": "external", "idempotency_key": "out-of-scope",
	})
	app := openEnterprise(t, f.config, f.adminConfig())
	submit := func(key ProjectKey, snapshot CompanyAgentSnapshot, requestID string) string {
		t.Helper()
		id, err := seedAgentTask(t, app, key, snapshot, requestID)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	f.assignAgent("alpha", "other", testAgent)
	for _, id := range []string{
		submit(opsKey.Key, consumerFixtureSnapshot("managed-agent", "work", 1), "managed"),
		submit(otherKey.Key, external, "outside"),
	} {
		f.want(204, "POST", nodePath+"/claim", nodeToken, "", map[string]string{"request_id": id, "task_id": id})
	}
	f.claim(204, "external", nodeToken, "external-poll")
	id := submit(opsKey.Key, external, "allowed")
	a := f.claimLoaded("external", nodeToken, "external-poll")
	if a.TaskID != id || a.UserID != "alice" || a.WorkspaceID != "alpha" || a.ProjectID != "ops" || a.ModelRoute != routeExternal {
		t.Fatalf("external assignment lost its route or original user scope: %+v", a)
	}
	grantPath := nodePath + "/attempts/" + a.AttemptID + "/tool-grants"
	arguments := map[string]string{"record": "fixture"}
	grantBody := map[string]any{
		"lease_version": a.LeaseVersion, "tool_id": "records.read", "call_id": "read", "arguments": arguments,
	}
	grant := unpack[ToolGrant](t, f.want(200, "POST", grantPath, nodeToken, "", grantBody))
	form["projects"] = []NodeProject{qa}
	f.want(200, "PUT", adminPath, testAdmin, "", form)

	beatWire := f.beatWant(200, nodePath, nodeToken, map[string]any{
		"leases": []leaseReference{{AttemptID: a.AttemptID, LeaseVersion: a.LeaseVersion}},
	})
	beat := unpack[nodeHeartbeat](t, beatWire)
	if len(beat.Assignments) != 1 || !beat.Assignments[0].CancelRequested || beat.Assignments[0].ReasonCode != "policy_revoked" ||
		beat.Assignments[0].AssignmentWork != nil || !beat.Assignments[0].ExpiresAt.Equal(a.ExpiresAt) {
		t.Fatalf("scope revocation did not fence renewal or clear work: %s", beatWire.body)
	}
	checkFault(t, f.want(403, "POST", grantPath, nodeToken, "", grantBody), "policy_denied")
	checkFault(t, f.want(403, "POST", "/tool-grants/"+grant.ID+"/consume", opsKey.Token, "alice", map[string]any{
		"arguments": arguments,
	}), "policy_denied")
	checkFault(t, f.finish(409, "external", nodeToken, a, "succeeded", "ref:outside"), "stale_lease")
	nextID := submit(qaKey.Key, external, "next")
	f.claim(204, "external", nodeToken, "after-scope-update")
	f.finish(200, "external", nodeToken, a, "cancelled", "")
	next := f.claimLoaded("external", nodeToken, "after-scope-update")
	if next.TaskID != nextID {
		t.Fatalf("reclaim did not release the external node seat: %+v", next)
	}
	f.finish(200, "external", nodeToken, next, "succeeded", "ref:done")
	if task := f.task(qaKey.Token, nextID); task.ResultRef != "ref:done" {
		t.Fatalf("owner could not retrieve external result: %+v", task)
	}
}

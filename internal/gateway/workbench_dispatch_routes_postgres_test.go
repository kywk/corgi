package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
	"github.com/whippet/corgi/internal/testdb"
	"github.com/whippet/corgi/runtime"
)

func TestPostgresPW06bModelRoutes(t *testing.T) {
	const (
		gatewayNode, directNode, externalNode = "route-gateway", "route-direct", "route-external"
		openAI, manager, externalModel        = "route-provider", "route-manager", "host-model"
	)
	scope := Scope{WorkspaceID: "route-workspace", ProjectID: fixtureRouteProject}
	projectNode := NodeProject{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID}
	f := newPostgresFixture(t).
		withResourceHosts(routeGateway, []Scope{scope}, gatewayNode).
		withResourceHosts(routeNodeDirect, []Scope{scope}, directNode).
		withResourceHosts(routeExternal, []Scope{scope}, externalNode)
	f.config.PublicBaseURL = "https://example.invalid"
	f.config.Artifacts = &ArtifactConfig{Backend: "local", LocalDir: t.TempDir()}
	f.config.LeaseTTL = 30 * time.Second
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}},
	})
	admin.AgentResourcePolicyHostApprovals = f.resourceHosts
	f = f.withReleaseAdmin(admin)
	policy := basicPolicy()
	policy.ModelIDs = []string{testModel, externalModel}
	policy.ModelRequestBudget = 4
	f.project(scope.WorkspaceID, policy, policy, scope.ProjectID, fixtureSiblingProject)
	key := f.key(scope.WorkspaceID, scope.ProjectID).Token
	siblingKey := f.key(scope.WorkspaceID, fixtureSiblingProject).Token

	var gatewayCalls, directCalls atomic.Int64
	var rejectGatewayBackup atomic.Bool
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model string `json:"model"`
			Max   int    `json:"max_completion_tokens"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Max != 3 {
			t.Error("backup did not receive the priced output limit")
		}
		switch r.URL.Path {
		case "/gateway":
			gatewayCalls.Add(1)
			if body.Model != "gateway-backup" {
				t.Error("wrong Gateway backup binding")
			}
			if rejectGatewayBackup.Load() {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
		case "/direct":
			directCalls.Add(1)
			if body.Model != "direct-backup" {
				t.Error("wrong direct backup binding")
			}
		default:
			t.Error("unexpected backup endpoint")
		}
		_, _ = io.WriteString(w, ea6Completion)
	}))
	defer backup.Close()
	primary := ea6UnavailableEndpoint(t)
	primaryBinding := modelmeter.BindingDigest(primary+"/direct", "direct-primary")
	backupBinding := modelmeter.BindingDigest(backup.URL+"/direct", "direct-backup")
	fallback := ea6Fallback(5000, ea6GatewayTarget("gateway-backup", backup.URL+"/gateway", "gateway-backup", "fixture-backup"),
		ea6DirectTarget("direct-backup", backupBinding))
	fallback["node_direct_primary_binding_sha256"] = primaryBinding
	model := ea5SetupOpenAIModel(t, f, openAI, primary, "fixture-primary", testModel, []string{routeGateway, routeNodeDirect}, fallback)
	f.grantProvider(scope.WorkspaceID, openAI)
	ea6Price(f, model, routeGateway, primaryModelRoute, "", 5)
	ea6Price(f, model, routeGateway, "gateway-backup", "", 3)
	ea6Price(f, model, routeNodeDirect, primaryModelRoute, primaryBinding, 5)
	ea6Price(f, model, routeNodeDirect, "direct-backup", backupBinding, 3)
	f.externalProvider(scope.WorkspaceID, manager, externalModel)
	external := unpack[workbenchProviderModel](t, f.want(200, "PUT", providerAdminPath+"/"+manager+"/models/"+externalModel,
		testAdmin, "", map[string]any{"enabled": true, "routes": []string{routeNodeDirect}}))

	routes := []string{routeGateway, routeNodeDirect, routeExternal}
	settings := workbenchPublicationSettings{
		DirectAgentIDs: routes, Agents: make(map[string]workbenchAgentPin),
		Groups: map[string]workbenchGroup{"mixed-routes": {WorkbenchGroupRoute: WorkbenchGroupRoute{"ordered", []string{routeGateway, routeExternal}}}},
	}
	contract := aliasTestContract()
	settings.Aliases = []publicationBinding{{WorkbenchTarget{"group", "mixed-routes"}, "mixed", "mixed", contract}}
	for _, route := range routes {
		settings.Aliases = append(settings.Aliases, publicationBinding{WorkbenchTarget{"agent", route}, route, route, contract})
		snapshot := consumerFixtureSnapshot(route, "work", 1)
		snapshot.ModelRoute, snapshot.ProviderID = route, openAI
		if route == routeExternal {
			snapshot.ProviderID, snapshot.ModelID, snapshot.ModelRequests = manager, externalModel, 0
			snapshot.Pricing = AgentPricing{Kind: "fixed", AmountMinor: 125, Currency: "TWD"}
		}
		f.addConsumerAgent(snapshot)
		f.assignAgent(scope.WorkspaceID, scope.ProjectID, route)
		settings.Agents[route] = workbenchAgentPin{CompanyRevision: 1, AssignmentRevision: 1, Contract: &contract}
	}
	path := pw07PublicationPath(scope)
	draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(0, "routes", settings)))
	revision := pw07Publish(t, f, draft, path, policyTestAuthor, policyTestReviewer).Revision
	queue := pw06Gateway(f, workbenchDispatchOwners{})
	request := func(kind, name, id string) WorkbenchTaskSubmission {
		return WorkbenchTaskSubmission{Target: WorkbenchTaskTarget{Type: kind, ID: name}, Input: json.RawMessage(`{"text":"fixture"}`), IdempotencyKey: id}
	}
	pw06Denied(t, queue, siblingKey, request("agent", routeNodeDirect, "sibling"), "not_found")

	checkManagedCosts := func(taskID, attemptID, route, backupKey string) {
		t.Helper()
		view := pw06Trace(t, queue, taskID)
		if view.Task.Status != "succeeded" || view.Dispatch.PendingReconciliation || len(view.Dispatch.Attempts) != 1 ||
			view.Dispatch.Attempts[0].ProviderID != openAI || view.Dispatch.Attempts[0].ModelVersion != model.Version {
			t.Fatalf("managed dispatch: %+v", view.Dispatch)
		}
		page := ea5Costs(t, f, "task_id="+taskID)
		first := ea6Attempt(t, page, attemptID, "model-0", 1, 2)
		second := ea6Attempt(t, page, attemptID, "model-0", 2, 2)
		if first.ModelRoute != route || first.RouteKey != primaryModelRoute || first.State != ledgerReleased ||
			first.Outcome != modelNotSent || first.ReasonCode != modelmeter.ProviderConnectFailed ||
			second.ModelRoute != route || second.RouteKey != backupKey || second.State != ledgerSettled ||
			second.Outcome != modelSucceeded || second.PriceVersion == nil || *second.PriceVersion != 1 ||
			second.EstimatedCost == nil || *second.EstimatedCost != "14" || second.ModelVersion == nil || *second.ModelVersion != model.Version {
			t.Fatalf("managed fallback accounting: %+v", page.Entries)
		}
	}

	gatewayToken := stNodeWithReady(f, gatewayNode, routeGateway, []string{testModel}, projectNode)
	invoke := func(actor principal, alias, message string) string {
		t.Helper()
		var id string
		if err := queue.evaluationTx(t.Context(), func(op *operation) error {
			var err error
			if actor.consumerID == "" {
				actor, err = fixtureConsumer(op, key)
				if err != nil {
					return err
				}
			}
			op.actor = actor
			id, err = op.invokePublished(invocationMessage{Alias: alias, Action: "send", MessageID: message, Input: json.RawMessage(`{"text":"fixture"}`)})
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	approvedBinding(t, queue, testdb.BindingTarget{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, LineageID: f.service(key).keyLineageID, Alias: routeGateway})
	gatewayTask := invoke(principal{}, routeGateway, "gateway-route")
	gatewayAttempt := f.claimLoaded(gatewayNode, gatewayToken, "gateway-route")
	call := modelCall{Version: gatewayAttempt.LeaseVersion, RequestID: "model-0",
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"fixture"}],"max_completion_tokens":5}`)}
	f.want(200, "POST", "/nodes/"+gatewayNode+"/attempts/"+gatewayAttempt.AttemptID+"/model", gatewayToken, "", call)
	f.finishPublished(gatewayNode, gatewayToken, gatewayAttempt, "succeeded", `{"result":"fixture-summary"}`)
	checkManagedCosts(gatewayTask, gatewayAttempt.AttemptID, routeGateway, "gateway-backup")

	// Reopen the primary probe to observe a connection failure before a backup HTTP response.
	releaseExec(t, f.releaseDB(), `UPDATE gateway_model_circuits SET retry_after=clock_timestamp()
		WHERE workspace_id=$1 AND project_id=$2 AND provider_id=$3 AND model_route='gateway' AND route_key='primary'`,
		scope.WorkspaceID, scope.ProjectID, openAI)
	rejectGatewayBackup.Store(true)
	failedTask := pw06Submit(t, queue, key, request("agent", routeGateway, "backup-http-failure"))
	failedAttempt := f.claimLoaded(gatewayNode, gatewayToken, "backup-http-failure")
	call.Version = failedAttempt.LeaseVersion
	failedPath := "/nodes/" + gatewayNode + "/attempts/" + failedAttempt.AttemptID + "/model"
	checkFault(t, f.want(502, "POST", failedPath, gatewayToken, "", call), errModelProvider.Code)
	checkFault(t, f.want(502, "POST", failedPath, gatewayToken, "", call), errModelProvider.Code)
	f.finish(200, gatewayNode, gatewayToken, failedAttempt, "failed", "")
	if view := pw06Trace(t, queue, failedTask); view.Task.Status != "failed" {
		t.Fatalf("backup HTTP failure: status=%s", view.Task.Status)
	}

	directToken := unpack[issuedKey](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": directNode, "name": directNode, "kind": "worker", "mode": "managed", "model_route": routeNodeDirect,
		"pool_id": "shared", "capacity": 1, "projects": []NodeProject{projectNode},
	})).Token
	t.Setenv("PW06B_DIRECT_MODEL_CREDENTIAL", "fixture-direct")
	localBinding := runtime.DirectModelBinding{Endpoint: primary + "/direct", Model: "direct-primary", CredentialEnv: "PW06B_DIRECT_MODEL_CREDENTIAL"}
	localBackup := runtime.DirectModelBinding{Endpoint: backup.URL + "/direct", Model: "direct-backup", CredentialEnv: "PW06B_DIRECT_MODEL_CREDENTIAL"}
	models, err := runtime.NewConfiguredDirectModels(map[runtime.ProjectKey]map[string]runtime.DirectModelConfig{
		{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID}: {testModel: {
			DirectModelBinding: localBinding, Fallbacks: map[string]runtime.DirectModelBinding{"direct-backup": localBackup},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := runtime.NewNodeClient(f.base, directNode, directToken, nil)
	if err != nil {
		t.Fatal(err)
	}
	directWorker, err := runtime.NewDirectChatWorker(client, nil, nil, func(context.Context, runtime.Assignment, string) (string, error) {
		return "fixture-summary", nil
	}, nil, models)
	if err != nil {
		t.Fatal(err)
	}
	directTask := pw06Submit(t, queue, key, request("agent", routeNodeDirect, "direct-route"))
	f.want(204, "POST", "/nodes/"+gatewayNode+"/claim", gatewayToken, "", map[string]string{"request_id": "wrong-route", "task_id": directTask})
	work := f.awaitRuntimeWork(startFixtureRuntime(t, client, runtime.ManagerConfig{
		Kind: "worker", ModelRoute: runtime.ModelRouteNodeDirect, ReadyModels: models.ReadyModels(),
	}), directTask)
	if work.assignment.ModelRoute != routeNodeDirect || work.assignment.ModelID != testModel {
		t.Fatal("the direct worker did not receive the pinned route and model")
	}
	outcome, err := directWorker(work.ctx, work.assignment)
	if err != nil {
		t.Fatal(err)
	}
	work.finish <- outcome
	f.awaitTaskStatus(directTask, "succeeded")
	checkManagedCosts(directTask, work.assignment.AttemptID, routeNodeDirect, "direct-backup")
	if gatewayCalls.Load() != 2 || directCalls.Load() != 1 {
		t.Fatalf("wrong backup requests: Gateway=%d direct=%d", gatewayCalls.Load(), directCalls.Load())
	}

	externalToken := unpack[issuedKey](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": externalNode, "name": externalNode, "kind": "manager", "mode": "self_managed", "model_route": routeExternal,
		"pool_id": "shared", "capacity": 2, "projects": []NodeProject{projectNode},
	})).Token
	f.want(200, "POST", "/nodes/"+externalNode+"/register", externalToken, "", map[string]any{
		"kind": "manager", "model_route": routeExternal, "capabilities": []string{"work"},
		"worker_pools": []workerPool{
			{PoolID: "wrong", ProviderID: manager, Model: testModel, Capacity: 1},
			{PoolID: "host", ProviderID: manager, Model: externalModel, Capacity: 1},
		},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	})
	claimExternal := func(code int, taskID, pool string) assignment {
		t.Helper()
		wire := f.want(code, "POST", "/nodes/"+externalNode+"/claim", externalToken, "", map[string]any{
			"request_id": taskID + "-" + pool, "task_id": taskID, "worker_pool": pool, "worker_slot": 0,
		})
		if code == 204 {
			return assignment{}
		}
		a := unpack[map[string]assignment](t, wire)["assignment"]
		f.loadTaskResources(externalNode, externalToken, a)
		if a.TaskID != taskID || a.ModelRoute != routeExternal || a.ModelRequests != 0 || a.WorkerModel == nil || *a.WorkerModel != externalModel {
			t.Fatal("external assignment did not use the configured host model")
		}
		return a
	}
	externalTask := pw06Submit(t, queue, key, request("agent", routeExternal, "external-route"))
	claimExternal(204, externalTask, "wrong")
	hostAttempt := claimExternal(200, externalTask, "host")
	f.finish(200, externalNode, externalToken, hostAttempt, "succeeded", "fixture-external-summary")
	externalView := pw06Trace(t, queue, externalTask)
	if externalView.Task.Status != "succeeded" || len(externalView.Dispatch.Attempts) != 1 {
		t.Fatalf("external dispatch: %+v", externalView)
	}
	record := externalView.Dispatch.Attempts[0]
	if record.ProviderID != manager || record.ProviderModelID != externalModel || record.ModelVersion != external.Version {
		t.Fatalf("external attempt lost its binding: %+v", record)
	}
	page := ea5Costs(t, f, "task_id="+externalTask)
	hostIndex := slices.IndexFunc(page.Entries, func(entry costEntry) bool { return entry.Source == "external" })
	feeIndex := slices.IndexFunc(page.Entries, func(entry costEntry) bool { return entry.Source == "task_fee" })
	if len(page.Entries) != 2 || hostIndex < 0 || feeIndex < 0 {
		t.Fatalf("missing external cost record or task fee: %+v", page.Entries)
	}
	hostCost, fee := page.Entries[hostIndex], page.Entries[feeIndex]
	if hostCost.AttemptID != hostAttempt.AttemptID || hostCost.State != "unknown" || hostCost.EstimatedCost != nil ||
		hostCost.ProviderID == nil || *hostCost.ProviderID != manager || hostCost.ProviderModelID == nil || *hostCost.ProviderModelID != externalModel ||
		hostCost.ModelVersion == nil || *hostCost.ModelVersion != external.Version || fee.TaskFee == nil || *fee.TaskFee != "125" {
		t.Fatalf("external accounting: %+v", page.Entries)
	}

	// Start at the authenticated principal boundary. A disabled OAuth client must
	// stop the queued task before either member gets a lease.
	releaseExec(t, queue.db, `INSERT INTO gateway_access_clients(workspace_id,id,enabled,name) VALUES ($1,'ac_service',true,'service')`, scope.WorkspaceID)
	releaseExec(t, queue.db, `INSERT INTO gateway_access_client_projects(workspace_id,access_client_id,project_id,enabled,actions,targets) VALUES ($1,'ac_service',$2,true,'{invoke}','{mixed}')`, scope.WorkspaceID, scope.ProjectID)
	releaseExec(t, queue.db, `INSERT INTO gateway_consumers(access_client_id,id,workspace_id,project_id,enabled,actions,targets)
 VALUES ('ac_service','service',$1,$2,true,'{invoke}','{mixed}')`, scope.WorkspaceID, scope.ProjectID)
	releaseExec(t, queue.db, `INSERT INTO gateway_principals VALUES ($1,$2,'service','principal','service','service','service')`, scope.WorkspaceID, scope.ProjectID)
	releaseExec(t, queue.db, `INSERT INTO gateway_oauth_clients VALUES ('issuer','client',$1,$2,'service',true)`, scope.WorkspaceID, scope.ProjectID)
	oauth := principal{Identity: Identity{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, UserID: "principal"}, accessClientID: "ac_service", consumerID: "service", principalID: "principal", consumerActions: []string{"invoke"}, consumerTargets: []string{"mixed"}}
	approvedBinding(t, queue, testdb.BindingTarget{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID, ConsumerID: oauth.consumerID, Alias: "mixed"})
	denied := invoke(oauth, "mixed", "disabled")
	releaseExec(t, queue.db, `UPDATE gateway_oauth_clients SET enabled=false WHERE consumer_id='service'`)
	f.want(204, "POST", "/nodes/"+gatewayNode+"/claim", gatewayToken, "", map[string]string{"request_id": "disabled", "task_id": denied})
	if v := pw06Trace(t, queue, denied); v.Task.Status != "cancelled" || len(v.Dispatch.Attempts) != 0 {
		t.Fatalf("OAuth revocation: %+v", v)
	}
	releaseExec(t, queue.db, `UPDATE gateway_oauth_clients SET enabled=true WHERE consumer_id='service'`)
	groupTask := invoke(oauth, "mixed", "advance-to-external")
	f.want(200, "PUT", "/admin/workspaces/"+scope.WorkspaceID+"/provider-grants/"+openAI, testAdmin, "", map[string]bool{"enabled": false})
	pw06Denied(t, queue, key, request("agent", routeNodeDirect, "revoked"), "policy_denied")
	blockedDraft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(revision, "recheck", settings)))
	blocked := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", path+"/drafts/"+blockedDraft.DraftID+"/preflight", policyTestAuthor, releaseExpected(1)))
	if !blocked.Blocked || !slices.ContainsFunc(blocked.TargetChecks, func(check workbenchPublicationCheck) bool {
		return check.Target.Type == "agent" && check.AgentID == routeNodeDirect && check.ReasonCode == "policy_denied"
	}) {
		t.Fatalf("publication preflight accepted an unavailable route: %+v", blocked.TargetChecks)
	}
	advanced := claimExternal(200, groupTask, "host")
	f.finishPublished(externalNode, externalToken, advanced, "succeeded", `{"result":"fixture-group-summary"}`)
	groupView := pw06Trace(t, queue, groupTask)
	if groupView.Dispatch.PublicationRevision != revision || groupView.Task.Status != "succeeded" || len(groupView.Dispatch.Skipped) != 1 || len(groupView.Dispatch.Attempts) != 1 ||
		groupView.Dispatch.Skipped[0].AgentID != routeGateway || groupView.Dispatch.Attempts[0].ProviderID != manager {
		t.Fatalf("mixed-route dispatch: %+v", groupView.Dispatch)
	}
	p := unpack[Project](t, f.want(200, "GET", releaseProjectPath(scope), testAdmin, "", nil))
	if p.ModelRequestsUsed != 3 || p.ModelRequestsReserved != 0 {
		t.Fatalf("logical model request quota after fallback: used=%d reserved=%d", p.ModelRequestsUsed, p.ModelRequestsReserved)
	}
}

package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/modelmeter"
	"github.com/whippet/corgi/runtime"
)

func TestPostgresPW06DirectNonDelivery(t *testing.T) {
	const node = "direct-worker"
	const toolID = "records.read"
	source := &pw06TestPublications{scope: Scope{WorkspaceID: "ws-notes", ProjectID: fixturePrNotes}, fixture: readPW06Fixture(t)}
	scope := source.scope
	agents := source.fixture.Publication.Groups["chain"].Agents
	primary, backup := source.fixture.Bindings[agents[0]], source.fixture.Bindings[agents[1]]
	backup.Model = "summary-backup"
	source.fixture.Bindings[agents[1]] = backup
	base := newPostgresFixture(t).withResourceHosts(routeNodeDirect, []Scope{scope}, node)
	base.config.LeaseTTL = 30 * time.Second
	f := pw06Start(base, source)
	queue := pw06Gateway(f, source)
	db := f.releaseDB()
	policy := basicPolicy()
	policy.ModelIDs, policy.ModelRequestBudget = []string{primary.Model, backup.Model}, 8
	f.project(scope.WorkspaceID, policy, policy, scope.ProjectID)
	consumer := seedConsumerKey(t, db, scope, "").Token
	for _, agent := range agents {
		ref := source.fixture.Bindings[agent]
		ea5SetupOpenAIModel(t, f, ref.Provider, "https://example.invalid/v1", "", ref.Model, []string{routeNodeDirect}, nil)
		f.grantProvider(scope.WorkspaceID, ref.Provider)
		snapshot := consumerFixtureSnapshot(agent, "work", 1)
		snapshot.ProviderID, snapshot.ModelID, snapshot.ModelRoute = ref.Provider, ref.Model, routeNodeDirect
		snapshot.Tools = []string{toolID}
		f.addConsumerAgent(snapshot)
		seedConsumerAgent(t, db, scope, agent)
	}
	project := NodeProject{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID}
	token := unpack[issuedKey](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": node, "name": node, "kind": "worker", "mode": "managed", "model_route": routeNodeDirect,
		"pool_id": "shared", "capacity": 1, "projects": []NodeProject{project},
	})).Token
	accounting := func(req *http.Request) { req.Header.Set(modelmeter.AccountingHeader, "1") }
	registered, err := f.exchange("POST", "/nodes/"+node+"/register", token, "", map[string]any{
		"kind": "worker", "model_route": routeNodeDirect, "capabilities": []string{"work"},
		"ready_models":                []ProjectReadyModels{{NodeProject: project, ModelIDs: policy.ModelIDs}},
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	}, accounting)
	if err != nil || registered.code != 200 {
		t.Fatalf("register direct worker: HTTP %d (%v)", registered.code, err)
	}
	submit := func(caseID, key string) string {
		input := source.fixture.Submissions[caseID].Request
		input.IdempotencyKey = key
		input.Input, _ = json.Marshal(map[string]string{"text": key})
		return pw06Submit(t, queue, consumer, input)
	}
	assertReleased := func(attemptID string) {
		t.Helper()
		var state, outcome, reason string
		err := db.QueryRow(`SELECT state,outcome,reason_code FROM gateway_model_ledger WHERE attempt_id=$1 AND route_deadline IS NULL`,
			attemptID).Scan(&state, &outcome, &reason)
		if err != nil || state != ledgerReleased || outcome != modelNotSent || reason != modelmeter.ProviderConnectFailed {
			t.Fatalf("single-route ledger = %s/%s/%s (%v)", state, outcome, reason, err)
		}
	}

	manual := submit("direct-not-sent", "settlement-validation")
	claimed, err := f.exchange("POST", "/nodes/"+node+"/claim", token, "", map[string]string{
		"request_id": "settlement-validation", "task_id": manual,
	}, accounting)
	if err != nil || claimed.code != 200 {
		t.Fatalf("claim fixture task: HTTP %d (%v)", claimed.code, err)
	}
	a := unpack[map[string]assignment](t, claimed)["assignment"]
	f.loadTaskResources(node, token, a)
	path := "/nodes/" + node + "/attempts/" + a.AttemptID + "/model"
	control := func(want int, endpoint string, body map[string]any) wireResponse {
		t.Helper()
		response, err := f.exchange("POST", path+endpoint, token, "", body, accounting)
		if err != nil || response.code != want {
			t.Fatalf("%s returned %d, want %d (%v)", endpoint, response.code, want, err)
		}
		return response
	}
	request := map[string]any{"lease_version": a.LeaseVersion, "request_id": "model-0", "request_sha256": strings.Repeat("a", 64)}
	control(200, "/reserve", request)
	request["route_attempt"] = 1
	permit := unpack[modelReserveReply](t, control(200, "/start", request))
	if !permit.Dispatch || permit.RouteKey != "" || permit.DispatchToken == "" {
		t.Fatal("single route did not receive a dispatch permit")
	}
	delete(request, "request_sha256")
	request["status"], request["route_failure"] = modelNotSent, modelmeter.ProviderConnectFailed
	checkFault(t, control(400, "/settle", request), "invalid_request")
	request["dispatch_token"], request["route_failure"] = permit.DispatchToken, modelmeter.RouteCoolingDown
	checkFault(t, control(400, "/settle", request), "invalid_request")
	request["dispatch_token"], request["route_failure"] = "unrelated-permit", modelmeter.ProviderConnectFailed
	checkFault(t, control(409, "/settle", request), "invalid_state")
	request["dispatch_token"] = permit.DispatchToken
	for range 2 {
		receipt := unpack[modelReserveReply](t, control(200, "/settle", request))
		if receipt.RequestID != "model-0" || receipt.Status != modelNotSent || receipt.RouteKey != "" {
			t.Fatal("single-route settlement returned the wrong receipt")
		}
	}
	request["dispatch_token"] = "unrelated-permit"
	checkFault(t, control(409, "/settle", request), "invalid_state")
	assertReleased(a.AttemptID)
	f.finish(200, node, token, a, "failed", "")

	var backupCalls atomic.Int64
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		_, _ = io.WriteString(w, ea6Completion)
	}))
	t.Cleanup(upstream.Close)
	const credentialEnv = "FIXTURE_PW06_DIRECT_PROVIDER"
	t.Setenv(credentialEnv, "fixture-direct")
	models, err := runtime.NewDirectModels(map[runtime.ProjectKey]map[string]runtime.DirectModelBinding{
		{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID}: {
			primary.Model: {Endpoint: ea6UnavailableEndpoint(t), Model: primary.Model, CredentialEnv: credentialEnv},
			backup.Model:  {Endpoint: upstream.URL, Model: backup.Model, CredentialEnv: credentialEnv},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := runtime.NewNodeClient(f.base, node, token, nil)
	if err != nil {
		t.Fatal(err)
	}
	tools := []runtime.ToolDefinition{{ID: toolID, Name: "records_read", Parameters: json.RawMessage(`{"type":"object"}`)}}
	worker, err := runtime.NewDirectChatWorker(client, tools, func(context.Context, runtime.ToolGrant, json.RawMessage) (json.RawMessage, error) {
		return nil, errors.New("fixture model should never request a tool")
	}, func(context.Context, runtime.Assignment, string) (string, error) {
		return "fixture-backup-result", nil
	}, nil, models)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := runtime.NewManager(client, func(ctx context.Context, a runtime.Assignment) (runtime.Outcome, error) {
		if string(a.Input) == `{"text":"consumed-grant"}` {
			// Seed a real consumed grant before inference so the only model receipt is the failed connection.
			args := json.RawMessage(`{}`)
			grant, err := client.GrantTool(ctx, a.Lease, "fixture-effect", toolID, args)
			if err != nil {
				t.Errorf("issue fixture grant: %v", err)
				return runtime.Outcome{}, err
			}
			response, err := f.exchange("POST", "/projects/"+scope.ProjectID+"/tool-grants/"+grant.ID+"/consume", consumer, "", map[string]any{"arguments": args})
			if err != nil || response.code != 200 {
				t.Errorf("consume fixture grant: HTTP %d (%v)", response.code, err)
				return runtime.Outcome{}, errors.New("fixture grant was not consumed")
			}
		}
		return worker(ctx, a)
	}, runtime.ManagerConfig{Kind: "worker", ModelRoute: runtime.ModelRouteNodeDirect, ReadyModels: models.ReadyModels(),
		Capacity: 1, Capabilities: []string{"work"}, RuntimeCapabilities: []string{agentresources.LayeredLoad}, PollInterval: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- manager.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	for _, tc := range []struct {
		caseID, key, taskStatus string
		outcomes                []string
	}{
		{"group-fallback", "direct-group-fallback", "succeeded", []string{modelNotSent, modelSucceeded}},
		{"direct-not-sent", "fixed-agent", "failed", []string{modelNotSent}},
		{"group-fallback", "consumed-grant", "failed", []string{modelUnknown}},
	} {
		id := submit(tc.caseID, tc.key)
		f.awaitTaskStatus(id, tc.taskStatus)
		view := pw06Trace(t, queue, id)
		if view.Dispatch == nil || len(view.Dispatch.Attempts) != len(tc.outcomes) || view.Dispatch.PendingReconciliation {
			t.Fatalf("%s: unexpected dispatch trace: %+v", tc.key, view.Dispatch)
		}
		for i, attempt := range view.Dispatch.Attempts {
			if attempt.AgentID != agents[i] || attempt.Outcome != tc.outcomes[i] {
				t.Fatalf("%s: unexpected dispatch attempt %d: %+v", tc.key, i+1, attempt)
			}
		}
		assertReleased(view.Dispatch.Attempts[0].AttemptID)
	}
	var circuits int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_model_circuits WHERE node_id=$1`, node).Scan(&circuits); err != nil || circuits != 0 {
		t.Fatalf("single-route settlement changed circuit state: count=%d (%v)", circuits, err)
	}
	if got := backupCalls.Load(); got != 1 {
		t.Fatalf("backup provider calls = %d, want 1", got)
	}
}

package gateway

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/modelmeter"
	"github.com/whippet/corgi/runtime"
)

const ea6Completion = `{"choices":[{"message":{"role":"assistant","content":"synthetic"},"finish_reason":"stop"}],
	"usage":{"prompt_tokens":2,"completion_tokens":1}}`

func ea6UnavailableEndpoint(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "http://" + l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return endpoint
}

func ea6Listen(t *testing.T, endpoint string, handler http.HandlerFunc) {
	t.Helper()
	l, err := net.Listen("tcp", strings.TrimPrefix(endpoint, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	provider := &httptest.Server{Listener: l, Config: &http.Server{Handler: handler}}
	provider.Start()
	t.Cleanup(provider.Close)
}

func ea6Fallback(timeout int, targets ...map[string]any) map[string]any {
	return map[string]any{
		"data_region": "tw", "profile": "chat", "total_timeout_ms": timeout, "cooldown_ms": 30_000, "targets": targets,
	}
}

func ea6GatewayTarget(key, endpoint, model, credential string) map[string]any {
	return map[string]any{
		"route_key": key, "model_route": routeGateway, "data_region": "tw", "profile": "chat",
		"endpoint": endpoint, "model": model, "credential": credential,
	}
}

func ea6DirectTarget(key, digest string) map[string]any {
	return map[string]any{
		"route_key": key, "model_route": routeNodeDirect, "data_region": "tw", "profile": "chat", "binding_sha256": digest,
	}
}

func ea6Price(f fixture, model workbenchProviderModel, route, key, binding string, outputLimit int) {
	f.t.Helper()
	f.want(200, "POST", providerAdminPath+"/"+model.ProviderID+"/models/"+model.ModelID+"/prices", testAdmin, "", map[string]any{
		"model_version": model.Version, "model_route": route, "route_key": key, "version": 1, "effective_at": time.Now().Add(-time.Hour),
		"currency": "TWD", "input_micros_per_token": "4", "output_micros_per_token": "6",
		"input_token_limit": 10, "output_token_limit": outputLimit, "output_limit_field": "max_completion_tokens",
		"binding_sha256": binding,
	})
}

func ea6Attempt(t *testing.T, page costPage, attempt, request string, sequence, total int) costEntry {
	t.Helper()
	var found costEntry
	count := 0
	for _, entry := range page.Entries {
		if entry.AttemptID != attempt || entry.RequestID != request {
			continue
		}
		count++
		if entry.RouteAttempt != nil && *entry.RouteAttempt == sequence {
			found = entry
		}
	}
	if count != total || found.Source != "managed_model" || found.RouteKey == "" || found.PeriodStart == nil || found.PeriodEnd == nil {
		t.Fatalf("attempt %s request %s has %d receipts or lacks route %d: %+v", attempt, request, count, sequence, found)
	}
	return found
}

func ea6MakeProbeDue(t *testing.T, f fixture, providerID, route string) {
	t.Helper()
	db := adminTaskFixtureDB(t, f)
	result, err := db.Exec(`UPDATE gateway_model_circuits SET retry_after=clock_timestamp()
		WHERE workspace_id='ws-alpha' AND project_id='alpha' AND provider_id=$1 AND model_id='assist' AND model_route=$2 AND route_key='primary'`,
		providerID, route)
	if err != nil {
		t.Fatal(err)
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		t.Fatalf("expected one persisted primary cooldown, updated %d: %v", count, err)
	}
}

func TestPostgresEA6GatewayFallback(t *testing.T) {
	f, other, g1, _, db := ea5Fixtures(t)
	const backupSecret = "synthetic-ea6-gateway-backup"
	var backupCalls, primaryCalls atomic.Int64
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		var body struct {
			Model string `json:"model"`
			Max   int    `json:"max_completion_tokens"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "assistant-tw-backup" || body.Max != 3 ||
			r.Header.Get("Authorization") != "Bearer "+backupSecret {
			t.Error("backup did not receive its own provider binding and priced output cap")
		}
		_, _ = io.WriteString(w, ea6Completion)
	}))
	defer backup.Close()

	primaryURL := ea6UnavailableEndpoint(t)
	// First test endpoint change forcing fallback reapproval on Provider model.
	const pID = "ea6-gw"
	f.want(200, "PUT", providerAdminPath+"/"+pID, testAdmin, "", map[string]any{
		"kind": providerOpenAI, "name": "EA6 GW", "endpoint": primaryURL + "/v1", "enabled": true,
		"credential": "old-secret", "expected_version": 0,
	})
	if _, err := db.Exec(`INSERT INTO gateway_workbench_provider_models (provider_id,model_id,enabled,present) VALUES ($1,'assist',true,true)`, pID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE gateway_workbench_providers SET catalog_verified=true,sync_status='succeeded' WHERE id=$1`, pID); err != nil {
		t.Fatal(err)
	}
	modelPath := providerAdminPath + "/" + pID + "/models/assist"
	target := ea6GatewayTarget("tw-backup", backup.URL, "assistant-tw-backup", backupSecret)
	f.want(200, "PUT", modelPath, testAdmin, "", map[string]any{"enabled": true, "fallback": ea6Fallback(1200, target)})
	// Change Provider endpoint (bumps model version so previous fallback becomes stale).
	f.want(200, "PUT", providerAdminPath+"/"+pID, testAdmin, "", map[string]any{
		"kind": providerOpenAI, "name": "EA6 GW", "endpoint": primaryURL, "enabled": true,
		"credential": "primary-fixture", "expected_version": 1,
	})
	if _, err := db.Exec(`UPDATE gateway_workbench_providers SET catalog_verified=true,sync_status='succeeded' WHERE id=$1`, pID); err != nil {
		t.Fatal(err)
	}
	// Omitting fallback after primary binding change must fail cleanly until reapproved or cleared.
	checkFault(t, f.want(400, "PUT", modelPath, testAdmin, "", map[string]any{"enabled": true}), "invalid_request")

	modelConfig := map[string]any{"enabled": true, "fallback": ea6Fallback(1200, target)}
	for field, value := range map[string]string{"data_region": "other", "profile": "chat_tools", "model_route": routeExternal} {
		badTarget := maps.Clone(target)
		badTarget[field] = value
		badModel := maps.Clone(modelConfig)
		badModel["fallback"] = ea6Fallback(1200, badTarget)
		checkFault(t, f.want(400, "PUT", modelPath, testAdmin, "", badModel), "invalid_request")
	}

	gScoped := openEnterprise(t, f.config, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		if r.Header.Get("X-Test-Scope-Admin") == "project" {
			return AdminIdentity{
				Actor:  Actor{Kind: "human", ID: "pa"},
				Grants: []Grant{{Role: RoleProjectAdmin, Scope: Scope{ProjectID: "alpha", WorkspaceID: "ws-alpha"}}},
			}, nil
		}
		return AdminIdentity{}, nil
	}})
	srvScoped := httptest.NewServer(gScoped.Handler())
	t.Cleanup(func() { srvScoped.Close(); gScoped.Close() })
	scoped := f
	scoped.base = srvScoped.URL
	forbResp, err := scoped.exchange("PUT", modelPath, "", "", modelConfig, func(r *http.Request) {
		r.Header.Del("X-Test-Host-Session")
		r.Header.Set("X-Test-Scope-Admin", "project")
	})
	if err != nil || forbResp.code != 403 {
		t.Fatalf("non-global admin configured provider fallback: %d %v %s", forbResp.code, err, forbResp.body)
	}
	checkFault(t, forbResp, "forbidden")

	modelWire := f.want(200, "PUT", modelPath, testAdmin, "", modelConfig)
	model := unpack[workbenchProviderModel](t, modelWire)
	if model.Fallback == nil || len(model.Fallback.Targets) != 1 || model.Fallback.Targets[0].Key != "tw-backup" ||
		model.Version < 3 || !slices.Equal(model.Routes, []string{routeGateway}) {
		t.Fatalf("unexpected fallback metadata: %s (%+v)", modelWire.body, model)
	}
	f.want(200, "PUT", "/admin/workspaces/ws-alpha/provider-grants/"+pID, testAdmin, "", map[string]bool{"enabled": true})
	ea6Price(f, model, routeGateway, primaryModelRoute, "", 5)
	ea6Price(f, model, routeGateway, "tw-backup", "", 3)
	ea5Budget(f, "ws-alpha", "alpha", "TWD", "month", "hard", "1000", "2000")

	consumer := stSeedKey(t, db, "ws-alpha", "alpha", "k-ea6-gw")
	node := stNodeWithReady(f, "ea6-gateway", routeGateway, []string{"assist"}, "alpha")
	task, err := stSubmitTask(t, g1, "ws-alpha", "alpha", consumer, testAgent, "work", "assist", routeGateway, 8,
		AgentPricing{Kind: "free"}, "ea6-gateway")
	if err != nil {
		t.Fatal(err)
	}
	a := f.claim(200, "ea6-gateway", node, "ea6-claim")
	path := "/nodes/ea6-gateway/attempts/" + a.AttemptID + "/model"
	request := func(id string) modelCall {
		return modelCall{Version: a.LeaseVersion, RequestID: id,
			Request: json.RawMessage(`{"messages":[{"role":"user","content":"` + id + `"}]}`)}
	}
	first := f.want(200, "POST", path, node, "", request("unreachable"))
	replay := other.want(200, "POST", path, node, "", request("unreachable"))
	if string(first.body) != string(replay.body) || backupCalls.Load() != 1 {
		t.Fatal("logical replay did not use the original Gateway result")
	}
	incompatible := request("requires-tools")
	incompatible.Request = json.RawMessage(`{"messages":[{"role":"user","content":"fixture"}],"tools":[
		{"type":"function","function":{"name":"read","parameters":{"type":"object"}}}]}`)
	checkFault(t, f.want(502, "POST", path, node, "", incompatible), "model_provider_failed")
	if backupCalls.Load() != 1 {
		t.Fatal("chat-only fallback accepted a request with tools")
	}

	probeEntered, finishProbe := make(chan struct{}), make(chan struct{})
	ea6Listen(t, primaryURL, func(w http.ResponseWriter, r *http.Request) {
		primaryCalls.Add(1)
		var body struct {
			Messages []struct{ Content string }
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Messages) != 1 ||
			r.Header.Get("Authorization") != "Bearer primary-fixture" {
			t.Error("invalid primary provider POST")
			return
		}
		switch body.Messages[0].Content {
		case "probe":
			close(probeEntered)
			select {
			case <-finishProbe:
			case <-r.Context().Done():
			}
		case "timeout":
			<-r.Context().Done()
			return
		case "redirect":
			w.Header().Set("Location", backup.URL)
			w.WriteHeader(http.StatusTemporaryRedirect)
			return
		}
		_, _ = io.WriteString(w, ea6Completion)
	})
	other.want(200, "POST", path, node, "", request("cooling"))
	if primaryCalls.Load() != 0 || backupCalls.Load() != 2 {
		t.Fatal("another Gateway instance did not observe the persisted cooldown")
	}
	ea6MakeProbeDue(t, f, pID, routeGateway)
	type probeResult struct {
		wire wireResponse
		err  error
	}
	probeDone := make(chan probeResult, 1)
	go func() {
		wire, err := f.exchange("POST", path, node, "", request("probe"))
		probeDone <- probeResult{wire, err}
	}()
	select {
	case <-probeEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("primary did not receive its probe")
	}
	other.want(200, "POST", path, node, "", request("parallel-probe"))
	close(finishProbe)
	if result := <-probeDone; result.err != nil || result.wire.code != 200 {
		t.Fatalf("probe did not finish: %+v", result)
	}
	checkFault(t, f.want(502, "POST", path, node, "", request("timeout")), "model_provider_failed")
	checkFault(t, other.want(502, "POST", path, node, "", request("timeout")), "model_provider_failed")
	checkFault(t, f.want(502, "POST", path, node, "", request("redirect")), "model_provider_failed")
	if primaryCalls.Load() != 3 || backupCalls.Load() != 3 {
		t.Fatalf("unexpected provider dispatch: primary=%d backup=%d", primaryCalls.Load(), backupCalls.Load())
	}
	page := ea5Costs(t, f, "workspace_id=ws-alpha&project_id=alpha&task_id="+task)
	primary := ea6Attempt(t, page, a.AttemptID, "unreachable", 1, 2)
	secondary := ea6Attempt(t, page, a.AttemptID, "unreachable", 2, 2)
	timeout := ea6Attempt(t, page, a.AttemptID, "timeout", 1, 1)
	cooling := ea6Attempt(t, page, a.AttemptID, "parallel-probe", 1, 2)
	redirect := ea6Attempt(t, page, a.AttemptID, "redirect", 1, 1)
	ea6Attempt(t, page, a.AttemptID, "requires-tools", 1, 1)
	if primary.Outcome != modelNotSent || primary.State != ledgerReleased || primary.Hold != nil ||
		primary.ReasonCode != modelmeter.ProviderConnectFailed || secondary.RouteKey != "tw-backup" || secondary.State != ledgerSettled ||
		!primary.PeriodStart.Equal(*secondary.PeriodStart) || timeout.Outcome != modelUnknown || timeout.State != ledgerPending ||
		cooling.Outcome != modelNotSent || cooling.ReasonCode != modelmeter.RouteCoolingDown || redirect.Outcome != modelFailed {
		t.Fatalf("unexpected EA6 accounting: %+v", page.Entries)
	}
	ea5Value(t, secondary.InputTokens, "2")
	ea5Value(t, secondary.OutputTokens, "1")
	ea5Value(t, secondary.EstimatedCost, "14")
	ea5Value(t, timeout.Hold, "70")
	for _, wire := range []wireResponse{modelWire, f.want(200, "GET", providerAdminPath+"/"+pID+"/models", testAdmin, "", nil),
		f.want(200, "GET", "/admin/costs?workspace_id=ws-alpha&project_id=alpha&task_id="+task, testAdmin, "", nil)} {
		if strings.Contains(string(wire.body), backupSecret) || strings.Contains(string(wire.body), backup.URL) {
			t.Fatal("model or cost response exposed a backup binding")
		}
	}
}

func TestPostgresEA6NodeDirectFallback(t *testing.T) {
	f, other, g1, _, db := ea5Fixtures(t)
	const directSecret = "synthetic-ea6-direct-backup"
	t.Setenv("EA6_DIRECT_PRIMARY", "synthetic-ea6-direct-primary")
	t.Setenv("EA6_DIRECT_BACKUP", directSecret)
	var backupCalls, gatewayCalls, disconnects atomic.Int64
	backup := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		backupCalls.Add(1)
		var body struct {
			Model string `json:"model"`
			Max   int    `json:"max_completion_tokens"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "assistant-local-backup" || body.Max != 3 ||
			r.Header.Get("Authorization") != "Bearer "+directSecret {
			t.Error("local backup did not receive its deployment binding")
		}
		_, _ = io.WriteString(w, ea6Completion)
	}))
	defer backup.Close()
	gatewayProvider := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		gatewayCalls.Add(1)
	}))
	defer gatewayProvider.Close()

	primaryURL := ea6UnavailableEndpoint(t)
	primaryBinding := modelmeter.BindingDigest(primaryURL, "assistant-local")
	backupBinding := modelmeter.BindingDigest(backup.URL, "assistant-local-backup")
	policy := ea6Fallback(3000,
		ea6DirectTarget("unused-local", strings.Repeat("e", 64)), ea6DirectTarget("local-backup", backupBinding),
		ea6GatewayTarget("gateway-backup", gatewayProvider.URL+"/backup", "gateway-backup", "gateway-secret"))
	policy["node_direct_primary_binding_sha256"] = primaryBinding

	const alphaProvider = "ea6-direct-alpha"
	model := ea5SetupOpenAIModel(t, f, alphaProvider, gatewayProvider.URL, "gateway-primary-secret", "assist",
		[]string{routeGateway, routeNodeDirect}, policy)
	f.want(200, "PUT", "/admin/workspaces/ws-alpha/provider-grants/"+alphaProvider, testAdmin, "", map[string]bool{"enabled": true})

	betaBinding := strings.Repeat("b", 64)
	betaPolicy := ea6Fallback(3000, ea6DirectTarget("beta-backup", betaBinding))
	betaPolicy["node_direct_primary_binding_sha256"] = strings.Repeat("a", 64)
	ea5SetupOpenAIModel(t, f, "ea6-direct-beta", "https://beta.invalid/v1", "", "beta-assist", []string{routeNodeDirect}, betaPolicy)
	f.want(200, "PUT", "/admin/workspaces/ws-beta/provider-grants/ea6-direct-beta", testAdmin, "", map[string]bool{"enabled": true})

	ea6Price(f, model, routeNodeDirect, primaryModelRoute, primaryBinding, 5)
	ea6Price(f, model, routeNodeDirect, "local-backup", backupBinding, 3)

	consumer := stSeedKey(t, db, "ws-alpha", "alpha", "k-ea6-direct")
	const node = "ea6-direct"
	issued := unpack[struct{ Token string }](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": node, "name": node, "kind": "worker", "mode": "managed", "model_route": routeNodeDirect,
		"pool_id": "shared", "capacity": 1, "project_ids": []string{"alpha"},
	}))
	models, err := runtime.NewConfiguredDirectModels(map[string]map[string]runtime.DirectModelConfig{
		"alpha": {"assist": {
			DirectModelBinding: runtime.DirectModelBinding{Endpoint: primaryURL, Model: "assistant-local", CredentialEnv: "EA6_DIRECT_PRIMARY"},
			Fallbacks: map[string]runtime.DirectModelBinding{
				"local-backup": {Endpoint: backup.URL, Model: "assistant-local-backup", CredentialEnv: "EA6_DIRECT_BACKUP"},
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.want(200, "POST", "/nodes/"+node+"/register", issued.Token, "", map[string]any{
		"kind": "worker", "model_route": routeNodeDirect, "capabilities": []string{"work"}, "ready_models": models.ReadyModels(),
	})
	client, err := runtime.NewNodeClient(other.base, node, issued.Token, nil)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := runtime.NewDirectChatWorker(client, nil, nil, func(context.Context, runtime.Assignment, string) (string, error) {
		return "fixture-ea6", nil
	}, nil, models)
	if err != nil {
		t.Fatal(err)
	}
	run := func(id string) (runtime.Assignment, string, error) {
		t.Helper()
		task, submitErr := stSubmitTask(t, g1, "ws-alpha", "alpha", consumer, testAgent, "work", "assist", routeNodeDirect, 4,
			AgentPricing{Kind: "free"}, id)
		if submitErr != nil {
			t.Fatal(submitErr)
		}
		a := unpack[map[string]runtime.Assignment](t, f.want(200, "POST", "/nodes/"+node+"/claim", issued.Token, "",
			map[string]string{"request_id": id}))["assignment"]
		out, err := worker(context.Background(), a)
		if err == nil && out.Status != runtime.Succeeded {
			t.Fatalf("unexpected direct result: %+v", out)
		}
		return a, task, err
	}
	a, task, err := run("direct-unreachable")
	if err != nil {
		t.Fatal(err)
	}
	f.want(200, "POST", "/nodes/"+node+"/attempts/"+a.AttemptID+"/finish", issued.Token, "", map[string]any{
		"lease_version": a.LeaseVersion, "status": "succeeded", "reclaimed": true, "result_ref": "fixture-ea6",
	})
	page := ea5Costs(t, f, "workspace_id=ws-alpha&project_id=alpha&task_id="+task)
	first := ea6Attempt(t, page, a.AttemptID, "model-0", 1, 2)
	second := ea6Attempt(t, page, a.AttemptID, "model-0", 2, 2)
	if first.RouteKey != primaryModelRoute || first.Outcome != modelNotSent || first.ReasonCode != modelmeter.ProviderConnectFailed ||
		second.RouteKey != "local-backup" || second.ModelRoute != routeNodeDirect || second.Outcome != modelSucceeded || second.State != ledgerSettled {
		t.Fatalf("incorrect local fallback receipts: %+v", page.Entries)
	}

	ea6Listen(t, primaryURL, func(w http.ResponseWriter, r *http.Request) {
		disconnects.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		_ = conn.Close()
	})
	ea6MakeProbeDue(t, f, alphaProvider, routeNodeDirect)
	a, task, err = run("direct-disconnected-after-write")
	if err == nil || !strings.Contains(err.Error(), modelmeter.ProviderTransportError) || strings.Contains(err.Error(), primaryURL) ||
		strings.Contains(err.Error(), directSecret) || backupCalls.Load() != 1 || disconnects.Load() != 1 || gatewayCalls.Load() != 0 {
		t.Fatalf("direct disconnect was replayed or not classified: error=%v local=%d disconnected=%d gateway=%d",
			err, backupCalls.Load(), disconnects.Load(), gatewayCalls.Load())
	}
	page = ea5Costs(t, f, "workspace_id=ws-alpha&project_id=alpha&task_id="+task)
	unknown := ea6Attempt(t, page, a.AttemptID, "model-0", 1, 1)
	if unknown.Outcome != modelUnknown || unknown.State != ledgerPending || unknown.Hold == nil {
		t.Fatalf("disconnected direct dispatch was not held for reconciliation: %+v", unknown)
	}

	path := "/nodes/" + node + "/attempts/" + a.AttemptID + "/model"
	control := func(instance fixture, want int, subpath string, input map[string]any, binding string) wireResponse {
		t.Helper()
		wire, err := instance.exchange("POST", path+subpath, issued.Token, "", input, func(r *http.Request) {
			r.Header.Set(modelmeter.AccountingHeader, "1")
			r.Header.Set(modelmeter.FallbackHeader, modelmeter.Chat)
			r.Header.Set(modelmeter.BindingHeader, binding)
		})
		if err != nil || wire.code != want {
			t.Fatalf("%s returned %d, expected %d: %s (%v)", subpath, wire.code, want, wire.body, err)
		}
		return wire
	}
	logicalHash, wireHash := strings.Repeat("a", 64), strings.Repeat("c", 64)
	logical := map[string]any{"lease_version": a.LeaseVersion, "request_id": "ea6-control", "request_sha256": logicalHash}
	reserved := unpack[modelReserveReply](t, control(f, 200, "/reserve", logical, primaryBinding))
	if reserved.RouteKey != primaryModelRoute || reserved.RouteDeadline == nil || reserved.Dispatch {
		t.Fatalf("unexpected primary reservation: %+v", reserved)
	}
	checkFault(t, control(other, 409, "/reserve", logical, betaBinding), "idempotency_conflict")
	next := maps.Clone(logical)
	next["route_attempt"], next["route_key"] = 2, "local-backup"
	checkFault(t, control(other, 409, "/reserve", next, backupBinding), "invalid_state")
	start := maps.Clone(logical)
	start["route_attempt"], start["route_key"], start["request_sha256"] = 1, primaryModelRoute, wireHash
	gated := unpack[modelReserveReply](t, control(f, 200, "/start", start, ""))
	replay := unpack[modelReserveReply](t, control(other, 200, "/start", start, ""))
	if gated.Dispatch || replay.Dispatch || gated.DispatchToken != "" || replay.DispatchToken != "" ||
		gated.LedgerState != ledgerReleased || replay.RouteFailure != modelmeter.RouteCoolingDown {
		t.Fatalf("Start replay did not preserve the cooldown denial: %+v / %+v", gated, replay)
	}
	foreign := maps.Clone(next)
	foreign["route_key"] = "beta-backup"
	checkFault(t, control(other, 403, "/reserve", foreign, betaBinding), "policy_denied")
	foreign["route_key"] = "gateway-backup"
	checkFault(t, control(other, 403, "/reserve", foreign, backupBinding), "policy_denied")
	tampered := maps.Clone(next)
	tampered["request_sha256"] = wireHash
	checkFault(t, control(other, 409, "/reserve", tampered, backupBinding), "idempotency_conflict")
	fallback := unpack[modelReserveReply](t, control(other, 200, "/reserve", next, backupBinding))
	if fallback.RouteKey != "local-backup" || fallback.RouteAttempt != 2 || fallback.RouteDeadline == nil ||
		!fallback.RouteDeadline.Equal(*reserved.RouteDeadline) || fallback.Dispatch {
		t.Fatalf("backup did not preserve the logical call's total deadline: %+v", fallback)
	}
	tampered = maps.Clone(next)
	tampered["route_key"] = "unused-local"
	checkFault(t, control(f, 409, "/reserve", tampered, strings.Repeat("e", 64)), "idempotency_conflict")
	start = maps.Clone(next)
	start["request_sha256"] = wireHash
	permit := unpack[modelReserveReply](t, control(f, 200, "/start", start, ""))
	replay = unpack[modelReserveReply](t, control(other, 200, "/start", start, ""))
	if !permit.Dispatch || permit.DispatchToken == "" || permit.DispatchBefore == nil ||
		replay.Dispatch || replay.DispatchToken != "" || replay.LedgerState != ledgerStarted {
		t.Fatalf("backup Start did not preserve one-use authorization: %+v / %+v", permit, replay)
	}
	start["request_sha256"] = logicalHash
	checkFault(t, control(other, 409, "/start", start, ""), "idempotency_conflict")
	settle := map[string]any{
		"lease_version": a.LeaseVersion, "request_id": "ea6-control", "route_attempt": 2, "route_key": "local-backup",
		"status": modelNotSent, "route_failure": modelmeter.ProviderConnectFailed, "dispatch_token": "wrong-token",
	}
	checkFault(t, control(f, 409, "/settle", settle, ""), "invalid_state")
	delete(settle, "route_failure")
	delete(settle, "dispatch_token")
	settle["status"] = modelUnknown
	ack := control(other, 200, "/settle", settle, "")
	if repeated := control(f, 200, "/settle", settle, ""); string(ack.body) != string(repeated.body) {
		t.Fatal("settlement replay did not return the same route receipt")
	}
	released := unpack[modelReserveReply](t, control(other, 200, "/reserve", logical, primaryBinding))
	if released.RouteAttempt != 1 || released.Status != modelNotSent || released.LedgerState != ledgerReleased ||
		released.RouteFailure != modelmeter.RouteCoolingDown || released.Dispatch {
		t.Fatalf("primary replay returned the later route's outcome: %+v", released)
	}

	legacy := maps.Clone(logical)
	legacy["request_id"] = "ea6-v1"
	v1 := unpack[modelReserveReply](t, f.want(200, "POST", path+"/reserve", issued.Token, "", legacy))
	if !v1.Dispatch || v1.Accounting != 0 || v1.RouteKey != "" || v1.RouteDeadline != nil {
		t.Fatalf("v1 node did not receive its original primary-only permit: %+v", v1)
	}
	f.want(200, "POST", path+"/settle", issued.Token, "", map[string]any{
		"lease_version": a.LeaseVersion, "request_id": "ea6-v1", "status": modelUnknown,
	})
	if backupCalls.Load() != 1 || disconnects.Load() != 1 || gatewayCalls.Load() != 0 {
		t.Fatal("control calls caused unexpected provider dispatches")
	}
}

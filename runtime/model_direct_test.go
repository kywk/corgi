package runtime

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/modelmeter"
)

const directTestToken = "fixture-provider-secret"

func TestDirectWorkerReportsWorkbenchNonDelivery(t *testing.T) {
	const connectFailed = modelmeter.ProviderConnectFailed
	const cooling = modelmeter.RouteCoolingDown
	for _, tc := range []struct {
		name        string
		routes      []string
		lostSettles int
		wantNotSent bool
	}{
		{"single route", []string{connectFailed}, 0, true},
		{"primary and backup", []string{connectFailed, connectFailed}, 0, true},
		{"unknown backup", []string{connectFailed, modelUnknown}, 0, false},
		{"all cooling", []string{cooling, cooling}, 0, false},
		{"connection failure and cooling", []string{connectFailed, cooling}, 0, true},
		{"settled by reconciliation", []string{connectFailed}, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				panic(http.ErrAbortHandler)
			}))
			defer upstream.Close()
			transport := &http.Transport{DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				if addr == upstream.Listener.Addr().String() {
					return (&net.Dialer{}).DialContext(ctx, network, addr)
				}
				return nil, &net.OpError{Op: "dial", Net: network, Err: errors.New("fixture connection refused")}
			}}
			defer transport.CloseIdleConnections()
			t.Setenv("DIRECT_PROVIDER_TEST_TOKEN", directTestToken)
			local := DirectModelConfig{DirectModelBinding: DirectModelBinding{
				"https://primary.fixture.test/chat", "primary", "DIRECT_PROVIDER_TEST_TOKEN",
			}}
			primaryKey := ""
			if len(tc.routes) > 1 {
				backup := DirectModelBinding{"https://backup.fixture.test/chat", "backup", "DIRECT_PROVIDER_TEST_TOKEN"}
				if tc.routes[1] == modelUnknown {
					backup.Endpoint = upstream.URL
				}
				local.Fallbacks = map[string]DirectModelBinding{"backup": backup}
				primaryKey = modelmeter.PrimaryRoute
			}
			models, err := NewConfiguredDirectModels(map[ProjectKey]map[string]DirectModelConfig{
				{"qa", "notes"}: {"assistant": local},
			})
			if err != nil {
				t.Fatal(err)
			}
			models.client.Transport = transport
			lease := Lease{"attempt-1", 1}
			deadline := time.Now().Add(time.Minute).UTC()
			expiry := deadline.Add(time.Minute)
			reports := make(chan map[string]json.RawMessage, 1)
			var mu sync.Mutex
			var claimed, finished bool
			var settled, lostSettles int
			node := testNode(t, func(req *http.Request) (*http.Response, error) {
				mu.Lock()
				defer mu.Unlock()
				path := strings.TrimPrefix(req.URL.Path, "/v1/nodes/node-1")
				switch path {
				case "/register", "/heartbeat":
					reply := heartbeat{HeartbeatIntervalSeconds: 30}
					if claimed && !finished {
						reply.Assignments = []leaseStatus{{Lease: lease, ExpiresAt: expiry}}
					}
					return respond(200, reply)
				case "/claim":
					if claimed {
						return respond(204, nil)
					}
					claimed = true
					return respond(200, map[string]Assignment{"assignment": {
						Lease: lease, TaskID: "task-1", ExpiresAt: expiry, Input: json.RawMessage(`{"text":"fixture"}`),
						WorkspaceID: "qa", ProjectID: "notes", ModelID: "assistant", ModelRoute: ModelRouteNodeDirect, ModelRequests: 1,
					}})
				case "/attempts/attempt-1/finish":
					var fields map[string]json.RawMessage
					if err := json.NewDecoder(req.Body).Decode(&fields); err != nil {
						t.Error(err)
					}
					if settled != len(tc.routes) || lostSettles != tc.lostSettles {
						t.Errorf("finish preceded settlement: confirmed=%d, unconfirmed=%d", settled, lostSettles)
					}
					finished = true
					reports <- fields
					return respond(200, nil)
				}
				var body struct {
					ID      string `json:"request_id"`
					Key     string `json:"route_key"`
					Attempt int    `json:"route_attempt"`
					Status  string `json:"status"`
					Reason  string `json:"route_failure"`
					Permit  string `json:"dispatch_token"`
				}
				if err := json.NewDecoder(req.Body).Decode(&body); err != nil || body.ID != "model-0" || settled >= len(tc.routes) {
					t.Errorf("unexpected model receipt request %s: %v", path, err)
					return respond(400, nil)
				}
				key, route := primaryKey, tc.routes[settled]
				if settled == 1 {
					key = "backup"
				}
				reply := map[string]any{"request_id": body.ID, "status": modelReserved, "accounting_version": 1, "route_attempt": settled + 1}
				if key != "" {
					reply["route_key"], reply["route_deadline"] = key, deadline
				}
				switch path {
				case "/attempts/attempt-1/model/reserve":
					reply["dispatch"], reply["ledger_state"] = false, "reserved"
					if key == modelmeter.PrimaryRoute {
						reply["next_route_keys"] = []string{"backup"}
					}
				case "/attempts/attempt-1/model/start":
					if route == cooling {
						reply["dispatch"], reply["ledger_state"], reply["route_failure"] = false, "released", cooling
						reply["status"] = modelNotSent
					} else {
						reply["dispatch"], reply["ledger_state"], reply["dispatch_token"] = true, "started", "fixture-permit"
						reply["dispatch_before"] = deadline
					}
				case "/attempts/attempt-1/model/settle":
					wantStatus, wantReason, wantPermit := modelNotSent, "", ""
					switch route {
					case connectFailed:
						wantReason, wantPermit = connectFailed, "fixture-permit"
					case modelUnknown:
						wantStatus = modelUnknown
					}
					if body.Status != wantStatus || body.Reason != wantReason || body.Permit != wantPermit || body.Key != key || body.Attempt != settled+1 {
						t.Errorf("unexpected settlement for %s: status=%s, reason=%s, route=%s, sequence=%d", route, body.Status, body.Reason, body.Key, body.Attempt)
					}
					if lostSettles < tc.lostSettles {
						lostSettles++
						return nil, io.ErrUnexpectedEOF
					}
					settled++
					reply["status"] = wantStatus
				default:
					t.Errorf("unexpected Gateway endpoint %s", path)
					return respond(404, nil)
				}
				return respond(200, reply)
			})
			worker, err := NewDirectChatWorker(node, nil, nil, func(context.Context, Assignment, string) (string, error) {
				t.Error("stored an output after the model request failed")
				return "", nil
			}, nil, models)
			if err != nil {
				t.Fatal(err)
			}
			manager, err := NewManager(node, func(ctx context.Context, a Assignment) (Outcome, error) {
				outcome, err := worker(ctx, a)
				if err == nil || errors.Is(err, errWorkbenchModelNotSent) != tc.wantNotSent {
					t.Errorf("worker error = %v, want not_sent=%t", err, tc.wantNotSent)
				}
				return outcome, err
			}, ManagerConfig{Capacity: 1, PollInterval: time.Millisecond, ShutdownTimeout: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- manager.Run(ctx) }()
			select {
			case body := <-reports:
				want := ""
				if tc.wantNotSent {
					want = `"not_sent"`
				}
				var output map[string]json.RawMessage
				if json.Unmarshal(body["output"], &output) != nil || string(body["status"]) != `"failed"` || len(body["version"]) == 0 || string(output["dispatchOutcome"]) != want {
					t.Errorf("unexpected finish: %+v", body)
				}
			case <-ctx.Done():
				t.Error("Gateway did not receive a finish report")
			}
			cancel()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDirectModelsReportOnlyUsableProjectBindings(t *testing.T) {
	t.Setenv("DIRECT_PROVIDER_TEST_TOKEN", directTestToken)
	t.Setenv("DIRECT_PROVIDER_MISSING_TOKEN", "")
	good := DirectModelBinding{"https://provider.test/v1/chat/completions", "local-model", "DIRECT_PROVIDER_TEST_TOKEN"}
	models, err := NewDirectModels(map[ProjectKey]map[string]DirectModelBinding{
		{"qa", "notes"}: {"assistant": good, "loopback": {"http://127.0.0.1:1234/chat", "fixture", good.CredentialEnv}},
		{"qa", "other"}: {"assistant": {good.Endpoint, good.Model, "DIRECT_PROVIDER_MISSING_TOKEN"},
			"remote-http": {"http://provider.test/chat", good.Model, good.CredentialEnv},
			"userinfo":    {"https://user@provider.test/chat", good.Model, good.CredentialEnv},
			"no-model":    {good.Endpoint, " ", good.CredentialEnv}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := models.ReadyModels(); !reflect.DeepEqual(got, []ProjectReadyModels{{ProjectKey{"qa", "notes"}, []string{"assistant", "loopback"}}}) {
		t.Fatalf("ready models = %v", got)
	}
	node := testNode(t, func(*http.Request) (*http.Response, error) {
		t.Error("invalid direct assignment called the Gateway")
		return nil, io.ErrUnexpectedEOF
	})
	worker, err := NewDirectChatWorker(node, nil, nil, func(context.Context, Assignment, string) (string, error) {
		t.Error("invalid direct assignment stored a result")
		return "", nil
	}, nil, models)
	if err != nil {
		t.Fatal(err)
	}
	assignment := Assignment{Lease: Lease{"attempt-1", 1}, WorkspaceID: "qa", ProjectID: "other", ModelID: "assistant", ModelRequests: 1, ModelRoute: ModelRouteNodeDirect}
	if _, err := worker(context.Background(), assignment); err == nil || !strings.Contains(err.Error(), "model_not_ready") {
		t.Fatalf("cross-Project model lookup returned %v", err)
	}
	assignment.ProjectID, assignment.ModelRoute = "notes", ModelRouteGateway
	if _, err := worker(context.Background(), assignment); err == nil || !strings.Contains(err.Error(), "model_route_mismatch") {
		t.Fatalf("mismatched route returned %v", err)
	}
}

func TestDirectWorkerDispatchAndReconciliation(t *testing.T) {
	for _, tc := range []struct {
		name, reserve, provider, wantStatus, wantCode string
		reserveCount, providerCount, settleCount      int
	}{
		{"retry before reserve commit and replay settlement", "lost-before-commit", "success", modelSucceeded, "", 2, 1, 2},
		{"lost dispatch acknowledgement", "lost-after-commit", "", modelUnknown, "model_request_outcome_unknown", 2, 0, 1},
		{"terminal reservation replay", "terminal", "", "", "model_request_already_recorded", 1, 0, 0},
		{"expired dispatch window", "expired", "", modelUnknown, "model_dispatch_expired", 1, 0, 1},
		{"budget exhausted", "model_budget_exhausted", "", "", "model_budget_exhausted", 1, 0, 0},
		{"stale lease", "stale_lease", "", "", "stale_lease", 1, 0, 0},
		{"redirect refused", "", "redirect", modelFailed, "provider_http_error", 1, 1, 1},
		{"invalid completion", "", "invalid", modelFailed, "provider_response_invalid", 1, 1, 1},
		{"credential in completion", "", "echo", modelFailed, "provider_response_invalid", 1, 1, 1},
		{"cancelled provider request", "", "cancel", modelUnknown, "provider_transport_error", 1, 1, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			t.Setenv("DIRECT_PROVIDER_TEST_TOKEN", directTestToken)
			models, err := NewDirectModels(map[ProjectKey]map[string]DirectModelBinding{
				{"qa", "notes"}: {"assistant": {"https://provider.test/chat/completions", "bound-model", "DIRECT_PROVIDER_TEST_TOKEN"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			var reserves, providers, settles, results int
			var digest, firstReserve, firstSettle string
			node := testNode(t, func(req *http.Request) (*http.Response, error) {
				body, err := io.ReadAll(req.Body)
				if err != nil || bytes.Contains(body, []byte(directTestToken)) || req.Header.Get("Authorization") != "Bearer node-test-token" {
					t.Fatal("Gateway received an invalid body or credential")
				}
				switch req.URL.Path {
				case "/v1/nodes/node-1/attempts/attempt-1/model/reserve":
					reserves++
					var fields struct {
						Version int64  `json:"lease_version"`
						ID      string `json:"request_id"`
						SHA     string `json:"request_sha256"`
					}
					strict := json.NewDecoder(bytes.NewReader(body))
					strict.DisallowUnknownFields()
					if strict.Decode(&fields) != nil || fields.Version != 1 || fields.ID != "model-0" || len(fields.SHA) != 64 {
						t.Fatal("invalid model reservation body")
					}
					if reserves == 1 {
						firstReserve, digest = string(body), fields.SHA
					} else if string(body) != firstReserve {
						t.Fatal("reserve replay changed the receipt")
					}
					switch tc.reserve {
					case "lost-before-commit", "lost-after-commit":
						if reserves == 1 {
							return nil, io.ErrUnexpectedEOF
						}
					case "terminal":
						return respond(200, map[string]any{"request_id": fields.ID, "status": modelUnknown, "dispatch": false})
					case "model_budget_exhausted", "stale_lease":
						return respond(409, map[string]any{"error": map[string]string{"code": tc.reserve}})
					}
					before := time.Now().Add(time.Minute)
					if tc.reserve == "expired" {
						before = time.Now().Add(-time.Second)
					}
					return respond(200, map[string]any{"request_id": fields.ID, "status": modelReserved,
						"dispatch": tc.reserve != "lost-after-commit", "dispatch_before": before.UTC()})
				case "/v1/nodes/node-1/attempts/attempt-1/model/settle":
					settles++
					var fields struct {
						Version int64  `json:"lease_version"`
						ID      string `json:"request_id"`
						Status  string `json:"status"`
					}
					if req.Context().Err() != nil || json.Unmarshal(body, &fields) != nil || fields.Version != 1 || fields.ID != "model-0" || fields.Status != tc.wantStatus {
						t.Fatalf("invalid settlement %v", fields)
					}
					if tc.settleCount == 2 && settles == 1 {
						firstSettle = string(body)
						return nil, io.ErrUnexpectedEOF
					}
					if settles == 2 && string(body) != firstSettle {
						t.Fatal("settle replay changed the receipt")
					}
					return respond(200, fields)
				default:
					t.Fatalf("unexpected Gateway endpoint %q", req.URL.Path)
					return nil, io.ErrUnexpectedEOF
				}
			})
			models.client.Transport = testTransport(func(req *http.Request) (*http.Response, error) {
				providers++
				if req.URL.String() != "https://provider.test/chat/completions" || req.Header.Get("Authorization") != "Bearer "+directTestToken || req.GetBody != nil {
					t.Fatal("provider used an unexpected URL, credential, or replayable body")
				}
				body, err := io.ReadAll(req.Body)
				hash := sha256.Sum256(body)
				var payload struct {
					Model  string `json:"model"`
					Stream *bool  `json:"stream"`
					Store  *bool  `json:"store"`
				}
				if err != nil || hex.EncodeToString(hash[:]) != digest || json.Unmarshal(body, &payload) != nil || payload.Model != "bound-model" ||
					payload.Stream == nil || *payload.Stream || payload.Store == nil || *payload.Store {
					t.Fatal("provider body does not match the reserved payload and local binding")
				}
				switch tc.provider {
				case "redirect":
					resp, _ := respond(303, map[string]string{"error": "raw provider error " + directTestToken})
					resp.Header = http.Header{"Location": {"https://other.test/provider"}}
					return resp, nil
				case "invalid":
					return respond(200, map[string]string{"error": "raw provider error"})
				case "cancel":
					cancel()
					<-req.Context().Done()
					return nil, req.Context().Err()
				}
				content := "saved output"
				if tc.provider == "echo" {
					content = "Bearer " + directTestToken
				}
				return respond(200, map[string]any{"choices": []chatChoice{{Message: chatMessage{Role: "assistant", Content: &content}, FinishReason: "stop"}}})
			})
			worker, err := NewDirectChatWorker(node, nil, nil, func(_ context.Context, a Assignment, text string) (string, error) {
				results++
				if a.AttemptID != "attempt-1" || text != "saved output" || settles != tc.settleCount {
					t.Fatal("stored an invalid or unconfirmed result")
				}
				return "notes/result-1", nil
			}, nil, models)
			if err != nil {
				t.Fatal(err)
			}
			outcome, err := worker(ctx, Assignment{Lease: Lease{"attempt-1", 1}, WorkspaceID: "qa", ProjectID: "notes", ModelID: "assistant", ModelRequests: 2,
				ModelRoute: ModelRouteNodeDirect, ExpiresAt: time.Now().Add(time.Minute), Input: json.RawMessage(`{"model":"unbound","stream":true}`)})
			if tc.wantCode == "" {
				if err != nil || outcome != (Outcome{Status: Succeeded, ResultRef: "notes/result-1"}) || results != 1 {
					t.Fatalf("completion = %v, %v, results = %d", outcome, err, results)
				}
			} else if err == nil || !strings.Contains(err.Error(), "code="+tc.wantCode) || strings.Contains(err.Error(), directTestToken) ||
				strings.Contains(err.Error(), "raw provider error") || results != 0 {
				t.Fatal("failure lacked a safe diagnostic or stored a result")
			}
			if reserves != tc.reserveCount || providers != tc.providerCount || settles != tc.settleCount {
				t.Fatalf("reserves = %d, provider calls = %d, settlements = %d", reserves, providers, settles)
			}
		})
	}
}

func TestManagerReconcilesDirectReceiptBeforeFinish(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	t.Setenv("DIRECT_PROVIDER_TEST_TOKEN", directTestToken)
	models, err := NewDirectModels(map[ProjectKey]map[string]DirectModelBinding{
		{"qa", "notes"}: {"assistant": {"https://provider.test/chat/completions", "bound-model", "DIRECT_PROVIDER_TEST_TOKEN"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	models.client.Transport = testTransport(func(*http.Request) (*http.Response, error) {
		t.Error("provider was called with an unconfirmed reservation")
		return nil, io.ErrUnexpectedEOF
	})
	assignment := Assignment{Lease: Lease{"attempt-1", 1}, TaskID: "task-1", WorkspaceID: "qa", ProjectID: "notes", ModelID: "assistant", ModelRequests: 1,
		ModelRoute: ModelRouteNodeDirect, ExpiresAt: time.Now().Add(time.Minute), Input: json.RawMessage(`{}`)}
	h := heartbeat{Agent: nodeHeartbeatAgent{nodeIdentity: nodeIdentity{"node-1", "worker", ModelRouteNodeDirect}}, HeartbeatIntervalSeconds: 1}
	var mu sync.Mutex
	var claimed, finished bool
	var reserves, settles int
	var originalReserve, originalSettle string
	node, err := NewDeploymentNodeClient("https://gateway.test/corgi/", "node-1", "node-test-token", "")
	if err != nil {
		t.Fatal(err)
	}
	node.client.Transport = sessionShim(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		defer mu.Unlock()
		body, _ := io.ReadAll(req.Body)
		if req.Header.Get("Authorization") != "Bearer node-test-token" || bytes.Contains(body, []byte(directTestToken)) {
			t.Error("Gateway received an unexpected credential")
		}
		switch req.URL.Path {
		case "/corgi/v1/nodes/node-1/register", "/corgi/v1/nodes/node-1/heartbeat":
			var report map[string]json.RawMessage
			if json.Unmarshal(body, &report) != nil || string(report["ready_models"]) != `[{"workspace_id":"qa","project_id":"notes","model_ids":["assistant"]}]` || report["ready_model_ids"] != nil {
				t.Error("node did not report Project-scoped readiness")
			}
			if strings.HasSuffix(req.URL.Path, "/register") {
				if string(report["kind"]) != `"worker"` || string(report["model_route"]) != `"node_direct"` {
					t.Error("node did not declare its assigned kind and route")
				}
				return respond(200, h)
			}
			reply := h
			if claimed && !finished {
				reply.Assignments = []leaseStatus{{Lease: assignment.Lease, ExpiresAt: assignment.ExpiresAt, CancelRequested: true}}
			}
			return respond(200, reply)
		case "/corgi/v1/nodes/node-1/claim":
			if claimed {
				t.Error("node attempted a second claim while at capacity")
			}
			claimed = true
			return respond(200, map[string]Assignment{"assignment": assignment})
		case "/corgi/v1/nodes/node-1/attempts/attempt-1/model/reserve":
			reserves++
			if reserves == 1 {
				originalReserve = string(body)
				cancel()
				return nil, io.ErrUnexpectedEOF
			}
			if string(body) != originalReserve {
				t.Error("shutdown changed the uncertain reserve request")
			}
			return respond(200, map[string]any{"request_id": "model-0", "status": modelReserved, "dispatch": false})
		case "/corgi/v1/nodes/node-1/attempts/attempt-1/model/settle":
			settles++
			if settles == 1 {
				originalSettle = string(body)
				return nil, io.ErrUnexpectedEOF
			}
			if string(body) != originalSettle || !bytes.Contains(body, []byte(`"status":"unknown"`)) {
				t.Error("shutdown changed the unknown settlement request")
			}
			return respond(200, map[string]string{"request_id": "model-0", "status": modelUnknown})
		case "/corgi/v1/nodes/node-1/attempts/attempt-1/finish":
			if settles != 2 || !bytes.Contains(body, []byte(`"status":"canceled"`)) {
				t.Error("finished before reconciling the direct reservation and settlement")
			}
			finished = true
			return respond(200, nil)
		default:
			t.Errorf("unexpected node path %q", req.URL.Path)
			return nil, io.ErrUnexpectedEOF
		}
	})
	worker, err := NewDirectChatWorker(node, nil, nil, func(context.Context, Assignment, string) (string, error) {
		t.Error("cancelled attempt stored a result")
		return "", nil
	}, nil, models)
	if err != nil {
		t.Fatal(err)
	}
	manager, err := NewManager(node, worker, ManagerConfig{Kind: "worker", ModelRoute: ModelRouteNodeDirect, ReadyModels: models.ReadyModels(),
		Capacity: 1, PollInterval: 10 * time.Millisecond, ShutdownTimeout: 4 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	err = manager.Run(runCtx)
	mu.Lock()
	defer mu.Unlock()
	if err != nil || !finished || reserves != 2 || settles != 2 {
		t.Fatalf("shutdown = %v, finished = %t, reserves = %d, settles = %d", err, finished, reserves, settles)
	}
}

func TestDirectWorkerAccountingPermitAndProviderUsage(t *testing.T) {
	t.Setenv("DIRECT_PROVIDER_TEST_TOKEN", directTestToken)
	const endpoint = "https://provider.test/chat/completions"
	const model = "bound-model"
	binding := DirectModelBinding{endpoint, model, "DIRECT_PROVIDER_TEST_TOKEN"}
	models, err := NewDirectModels(map[ProjectKey]map[string]DirectModelBinding{{"qa", "notes"}: {"assistant": binding}})
	if err != nil {
		t.Fatal(err)
	}
	var reserveDigest, dispatchDigest string
	var sent, settled bool
	node := testNode(t, func(req *http.Request) (*http.Response, error) {
		if req.Header.Get(modelmeter.AccountingHeader) != "1" {
			t.Fatal("node omitted accounting capability")
		}
		var body struct {
			ID      string           `json:"request_id"`
			Digest  string           `json:"request_sha256"`
			Attempt int              `json:"route_attempt"`
			Status  string           `json:"status"`
			Usage   modelmeter.Usage `json:"usage"`
		}
		if err := json.NewDecoder(req.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		out := map[string]any{"request_id": body.ID, "status": modelReserved, "accounting_version": 1, "route_attempt": 1}
		switch {
		case strings.HasSuffix(req.URL.Path, "/reserve"):
			if req.Header.Get(modelmeter.BindingHeader) != modelmeter.BindingDigest(endpoint, model) {
				t.Fatal("node did not bind its reservation to the provider")
			}
			reserveDigest = body.Digest
			out["dispatch"], out["ledger_state"] = false, "reserved"
			out["limits"] = modelmeter.Limits{InputTokens: 10, OutputTokens: 5, OutputField: "max_completion_tokens"}
		case strings.HasSuffix(req.URL.Path, "/start"):
			if reserveDigest == "" || body.Digest == reserveDigest || body.Attempt != 1 {
				t.Fatal("node did not bind the start to the actual capped request")
			}
			dispatchDigest = body.Digest
			out["dispatch"], out["ledger_state"], out["dispatch_token"] = true, "started", "permit-fixture"
			out["dispatch_before"] = time.Now().Add(time.Minute).UTC()
		case strings.HasSuffix(req.URL.Path, "/settle"):
			if !sent || body.Status != modelSucceeded || body.Attempt != 1 || body.Usage.InputTokens == nil ||
				*body.Usage.InputTokens != 0 || body.Usage.OutputTokens != nil || !body.Usage.Invalid {
				t.Fatalf("node did not distinguish measured zero from an unrepresentable provider value: %+v", body)
			}
			settled = true
			out["status"] = body.Status
		default:
			t.Fatalf("unexpected accounting endpoint %s", req.URL.Path)
		}
		return respond(http.StatusOK, out)
	})
	models.client.Transport = testTransport(func(req *http.Request) (*http.Response, error) {
		if sent || req.URL.String() != endpoint || req.GetBody != nil {
			t.Fatal("direct dispatch must be sent once to the bound provider")
		}
		raw, _ := io.ReadAll(req.Body)
		digest := sha256.Sum256(raw)
		var body map[string]json.RawMessage
		if hex.EncodeToString(digest[:]) != dispatchDigest || json.Unmarshal(raw, &body) != nil ||
			string(body["max_completion_tokens"]) != "5" || body["max_tokens"] != nil {
			t.Fatalf("provider received the wrong request shape: %s", raw)
		}
		sent = true
		content := "fixture"
		return respond(200, map[string]any{
			"choices": []chatChoice{{Message: chatMessage{Role: "assistant", Content: &content}, FinishReason: "stop"}},
			"usage":   json.RawMessage(`{"prompt_tokens":0,"completion_tokens":9223372036854775808}`),
		})
	})
	worker, err := NewDirectChatWorker(node, nil, nil, func(context.Context, Assignment, string) (string, error) {
		if !settled {
			t.Fatal("output was stored before reconciling the model call")
		}
		return "fixture-result", nil
	}, nil, models)
	if err != nil {
		t.Fatal(err)
	}
	assignment := Assignment{Lease: Lease{"attempt-1", 1}, WorkspaceID: "qa", ProjectID: "notes", ModelID: "assistant", ModelRequests: 1,
		ModelRoute: ModelRouteNodeDirect, ExpiresAt: time.Now().Add(time.Minute), Input: json.RawMessage(`{}`)}
	if outcome, err := worker(context.Background(), assignment); err != nil || outcome.Status != Succeeded {
		t.Fatalf("accounted direct completion = %v, %v", outcome, err)
	}
}

package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/rudysandbox"
)

const rudyManagerID = "rudy-manager"
const rudyManagerRevision = 7

type rudyManagerFixture struct {
	peer  *outboundClient
	infer http.Handler
	calls atomic.Int64
}

type rudyManagerParams struct {
	ManagerID string          `json:"manager_id"`
	Revision  int64           `json:"revision"`
	Request   json.RawMessage `json:"request"`
}

func registerRudyManager(f fixture, mode, model string, infer http.Handler) *rudyManagerFixture {
	f.t.Helper()
	m := &rudyManagerFixture{infer: infer}
	path := providerAdminPath + "/" + rudyManagerID
	settings := map[string]any{"kind": providerManager, "name": "Fixture Manager", "enabled": true,
		"connection_mode": mode, "expected_version": 0}
	if mode == providerOutbound {
		f.want(200, "PUT", path, testAdmin, "", settings)
		issued := unpack[ProviderCredential](f.t, f.want(201, "POST", path+"/credentials", testAdmin, "", nil))
		m.peer = &outboundClient{t: f.t, f: f, id: rudyManagerID, token: issued.Token}
		if got := m.peer.open(rudyManagerRevision, 1, 0, model); got.code != 200 {
			f.t.Fatalf("open Manager session: %d", got.code)
		}
		return m
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var rpc struct {
			ID     int               `json:"id"`
			Method string            `json:"method"`
			Params rudyManagerParams `json:"params"`
		}
		if r.URL.Path != "/mcp" || r.Header.Get("Authorization") != "Bearer "+rudyTestKey ||
			json.NewDecoder(r.Body).Decode(&rpc) != nil || r.Header.Get("Mcp-Method") != rpc.Method {
			w.WriteHeader(400)
			return
		}
		var result map[string]any
		switch rpc.Method {
		case "server/discover":
			result = managerFixtureOffer(rudyManagerID)
		case "corgi/models/list":
			result = map[string]any{"resultType": "complete", "manager_id": rudyManagerID,
				"revision": rudyManagerRevision, "models": []string{model}}
		case providerCallMethod:
			if rpc.Params.ManagerID != rudyManagerID || rpc.Params.Revision != rudyManagerRevision {
				w.WriteHeader(409)
				return
			}
			response := m.complete(rpc.Params.Request)
			if response.Code != 200 {
				w.WriteHeader(response.Code)
				return
			}
			result = map[string]any{"resultType": "complete", "manager_id": rudyManagerID,
				"revision": rudyManagerRevision, "response": json.RawMessage(response.Body.Bytes())}
		default:
			w.WriteHeader(404)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, managerFixtureReply(rpc.ID, result))
	}))
	f.t.Cleanup(server.Close)
	settings["endpoint"], settings["credential"] = server.URL+"/mcp", rudyTestKey
	f.want(200, "PUT", path, testAdmin, "", settings)
	if synced := unpack[workbenchProvider](f.t, f.want(200, "POST", path+"/sync", testAdmin, "", nil)); !synced.Available {
		f.t.Fatal("inbound Manager catalog is unavailable")
	}
	return m
}

func (m *rudyManagerFixture) complete(body json.RawMessage) *httptest.ResponseRecorder {
	m.calls.Add(1)
	request := httptest.NewRequest("POST", "/v1/chat/completions", bytes.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+rudyTestKey)
	response := httptest.NewRecorder()
	m.infer.ServeHTTP(response, request)
	return response
}

func (m *rudyManagerFixture) accept(t *testing.T, limit time.Duration) (string, rudyManagerParams) {
	t.Helper()
	call := m.peer.waitOffer(1, 1)
	got := m.peer.accept(call)
	if got.code != 200 {
		t.Fatalf("accept Rudy inference: %d", got.code)
	}
	accepted := unpack[struct {
		Method   string            `json:"method"`
		Deadline time.Time         `json:"deadline"`
		Params   rudyManagerParams `json:"params"`
	}](t, got)
	if accepted.Method != providerCallMethod || accepted.Params.ManagerID != rudyManagerID ||
		accepted.Params.Revision != rudyManagerRevision || len(accepted.Params.Request) == 0 {
		t.Fatal("accepted call has an invalid Manager binding")
	}
	if remaining := time.Until(accepted.Deadline); remaining < -time.Second || remaining > limit {
		t.Fatalf("accepted call advertises %v remaining, want at most %v", remaining, limit)
	}
	return call, accepted.Params
}

func (m *rudyManagerFixture) respond(t *testing.T, limit time.Duration) {
	t.Helper()
	call, params := m.accept(t, limit)
	payload := m.complete(params.Request)
	if payload.Code != 200 {
		t.Fatalf("unexpected inference input: %d", payload.Code)
	}
	result := map[string]any{"result": providerChatResult{ManagerID: rudyManagerID, Revision: rudyManagerRevision,
		Response: payload.Body.Bytes()}}
	for range 2 {
		if got := m.peer.result(call, result); got.code != 200 {
			t.Fatalf("submit or replay the Manager result: %d", got.code)
		}
	}
}

func rudyFixtureAsync(t *testing.T, send func() (wireResponse, error)) <-chan wireResponse {
	t.Helper()
	out := make(chan wireResponse, 1)
	go func() {
		got, err := send()
		if err != nil {
			t.Errorf("Rudy fixture request failed: %v", err)
		}
		out <- got
	}()
	return out
}

func TestPostgresRudyChatManagerTransport(t *testing.T) {
	for _, mode := range []string{providerInbound, providerOutbound} {
		t.Run(mode, func(t *testing.T) {
			f := newRudyFixture(t, nil)
			admin, reader := rudyChatFixtureAdmin(f), f.login(t, "rudy-reader")
			upstream := &rudyChatFixtureProvider{}
			manager := registerRudyManager(f.fixture, mode, chatFixtureModel, upstream)
			const settings = rudyChatAdminPath + "/settings"
			const verify = settings + "/verifications"
			const turns = rudyChatAdminPath + "/turns"
			post := func(path, key string, body any) wireResponse {
				if manager.peer == nil {
					return chatWant(f.fixture, admin, 201, "POST", path, key, body)
				}
				out := rudyFixtureAsync(t, func() (wireResponse, error) {
					return chatExchange(f.fixture, admin, "POST", path, key, body)
				})
				manager.respond(t, rudyVerificationTimeout)
				got := within(t, out, 5*time.Second)
				if got.code != 201 {
					t.Fatalf("Rudy request %s: %d", path, got.code)
				}
				return got
			}
			probe := map[string]any{"provider_id": rudyManagerID, "model_id": chatFixtureModel, "hard_limit_tokens": rudyVerificationLimit}
			chatWant(f.fixture, reader, 403, "POST", verify, "denied-probe", probe)
			check := unpack[rudyChatModelCheck](t, post(verify, "manager-probe", probe))
			replay := unpack[rudyChatModelCheck](t, chatWant(f.fixture, admin, 200, "POST", verify, "manager-probe", probe))
			if check.Status != "succeeded" || check.UsageStatus != "measured" || check.AccountedTokens != 21 ||
				replay.ID != check.ID || upstream.probes.Load() != 1 {
				t.Fatalf("incorrect Manager probe or duplicate call: %+v", check)
			}
			routes := []rudyChatRoute{{ProviderModelRef: check.ProviderModelRef, VerificationWorkID: check.ID, DataPolicy: rudyChatWorkspace}}
			chatWant(f.fixture, admin, 200, "PUT", settings, "", map[string]any{"expected_version": 0, "confirmed": true, "routes": routes})
			grant := "/admin/workbench/workspaces/ws-notes/provider-grants/" + rudyManagerID
			f.want(200, "PUT", grant, testAdmin, "", map[string]bool{"enabled": true})
			limit := int64(rudyChatCallLimit)
			question := rudyChatRequest{Question: "如何確認模型連線？", HardLimitTokens: &limit,
				Scope: workbenchScope{WorkspaceID: "ws-notes", ProjectID: "pr-notes"}}
			turn := unpack[rudyChatTurn](t, post(turns, "manager-turn", question))
			again := unpack[rudyChatTurn](t, chatWant(f.fixture, admin, 200, "POST", turns, "manager-turn", question))
			if turn.Status != "answered" || turn.Answer != chatFixtureAnswer || len(turn.Attempts) != 1 ||
				turn.Attempts[0].ProviderModelRef != check.ProviderModelRef || turn.Usage.AccountedTokens != 564 ||
				again.WorkID != turn.WorkID || upstream.chats.Load() != 1 || manager.calls.Load() != 2 {
				t.Fatal("Manager answer was missing, mischarged or dispatched twice")
			}
			f.want(200, "PUT", grant, testAdmin, "", map[string]bool{"enabled": false})
			zero, deniedQuestion := int64(0), question
			deniedQuestion.HardLimitTokens = &zero
			denied := unpack[rudyChatTurn](t, chatWant(f.fixture, admin, 201, "POST", turns, "revoked-grant", deniedQuestion))
			if denied.Status != "guidance" || denied.Usage.AccountedTokens != 0 || manager.calls.Load() != 2 {
				t.Fatal("revoked Workspace grant allowed another inference")
			}
			if manager.peer != nil {
				f.want(200, "PUT", grant, testAdmin, "", map[string]bool{"enabled": true})
				if got := manager.peer.do("DELETE", "/sessions/"+manager.peer.session, nil); got.code != 204 {
					t.Fatalf("close Manager session: %d", got.code)
				}
				closed := unpack[rudyChatTurn](t, chatWant(f.fixture, admin, 201, "POST", turns, "closed-session", question))
				if len(closed.Attempts) != 1 || closed.Attempts[0].UsageStatus != "not_sent" || closed.Usage.AccountedTokens != 0 {
					t.Fatal("a call without an accepting session consumed support quota")
				}
				if got := manager.peer.open(rudyManagerRevision+1, 1, 0, chatFixtureModel); got.code != 200 {
					t.Fatalf("reopen Manager session with a new catalog revision: %d", got.code)
				}
				state := unpack[rudyChatState](t, chatWant(f.fixture, admin, 200, "GET", rudyChatAdminPath, "", nil))
				if state.Guidance == nil || state.Plan.HardLimitTokens != 0 {
					t.Fatal("a new Manager catalog revision reused old verification evidence")
				}
			}
		})
	}
}

func TestPostgresRudySandboxManagerTransport(t *testing.T) {
	for _, mode := range []string{providerInbound, providerOutbound} {
		t.Run(mode, func(t *testing.T) {
			s := newSandboxFixture(t, "skill")
			manager := registerRudyManager(s.fixture, mode, "fixture-model", http.HandlerFunc(s.respondModel))
			policy := basicPolicy("qa")
			policy.MaxConcurrency, policy.ModelRequestBudget, policy.ModelIDs = 4, 40, []string{"manager-assist"}
			s.want(200, "PUT", "/admin/projects/alpha/policy", testAdmin, "", map[string]any{
				"expected_version": 1, "policy": policy, "limits": policy,
			})
			if _, err := BackfillWorkbenchScopes(context.Background(), s.g.db, []WorkbenchScopeMapping{{
				LegacyScope: Scope{ProjectID: "alpha", WorkspaceID: "qa"}, Scope: Scope{ProjectID: "sandbox", WorkspaceID: "ws-sandbox"},
				Source: "fixture", ConfirmedBy: "test",
			}}, time.Time{}); err != nil {
				t.Fatal(err)
			}
			const alias = "/admin/projects/alpha/models/manager-assist"
			s.want(200, "PUT", alias, testAdmin, "", map[string]any{"name": "Fixture Manager alias", "enabled": true,
				"provider_model": ProviderModelRef{ProviderID: rudyManagerID, ModelID: "fixture-model"}})
			s.want(200, "POST", alias+"/prices", testAdmin, "", map[string]any{
				"model_version": 1, "model_route": routeGateway, "version": 1, "effective_at": time.Now().Add(-time.Hour).UTC(),
				"currency": "TWD", "input_micros_per_token": "20", "output_micros_per_token": "30",
				"input_token_limit": 4096, "output_token_limit": 80, "output_limit_field": "max_completion_tokens",
			})
			s.register(sandboxA, s.a)
			req := sandboxRequest(t, sandboxA, 200000)
			req.ModelID = "manager-assist"
			if run := s.prepare(req); run.Status != "not_verified" || run.Reason != "model_unavailable" {
				t.Fatal("Sandbox selected a Manager alias without its Workspace grant")
			}
			grant := "/admin/workbench/workspaces/ws-sandbox/provider-grants/" + rudyManagerID
			s.want(200, "PUT", grant, testAdmin, "", map[string]bool{"enabled": true})
			options := unpack[struct{ Workspaces []sandboxWorkspaceOption }](t, s.releaseWant(200, "GET", s.path+"/options", sandboxWriter, nil))
			if len(options.Workspaces) != 1 || !slices.ContainsFunc(options.Workspaces[0].Models, func(model sandboxOption) bool {
				return model.ID == req.ModelID && model.Currency == "TWD"
			}) {
				t.Fatal("granted and priced Manager alias is missing from Sandbox options")
			}
			quote := s.prepare(req)
			if quote.Status != "prepared" || quote.Model.Provider != rudyManagerID || quote.Budget.Ceiling != 168640 {
				t.Fatalf("incorrect Sandbox quote: %s/%s", quote.Status, quote.Reason)
			}
			s.releaseWant(202, "POST", s.path+"/runs/"+quote.ID+"/start", sandboxWriter, nil)
			lost := &loseSandboxReply{}
			s.runner(sandboxA, s.a, lost)
			if manager.peer != nil {
				manager.respond(t, sandboxModelTimeout)
				manager.respond(t, sandboxModelTimeout)
			}
			result := s.complete(quote.ID)
			if result.Evidence != "passed" || result.ActualWorkerID != sandboxA || result.Usage.Known != 750 ||
				result.Usage.Held != 0 || result.Usage.Requests != 2 || manager.calls.Load() != 2 || !lost.model.Load() {
				t.Fatal("Sandbox Manager did not settle both rounds exactly once after Worker replay")
			}
			if manager.peer != nil {
				testRudySandboxManagerDeadline(t, s, manager, req)
			}
		})
	}
}

func testRudySandboxManagerDeadline(t *testing.T, s *sandboxFixture, manager *rudyManagerFixture, req rudySandboxRequest) {
	t.Helper()
	s.register(sandboxB, s.b)
	req.WorkerID = sandboxB
	run := s.prepare(req)
	s.releaseWant(202, "POST", s.path+"/runs/"+run.ID+"/start", sandboxWriter, nil)
	claim := rudysandbox.Claim{ClaimID: "manager-timeout"}
	path := sandboxNodePath(sandboxB)
	a := unpack[rudysandbox.Assignment](t, s.want(200, "POST", path+"/claim", s.b, "", claim))
	request, err := a.Chat(a.Cases[0])
	if err != nil {
		t.Fatal(err)
	}
	digest, err := rudysandbox.RequestDigest(request)
	if err != nil {
		t.Fatal(err)
	}
	const timeout = 3 * time.Second
	if _, err := s.g.db.Exec(`UPDATE gateway_rudy_sandbox_runs SET deadline=$2 WHERE id=$1`, run.ID, time.Now().Add(timeout)); err != nil {
		t.Fatal(err)
	}
	path += "/runs/" + run.ID
	model := rudysandbox.ModelCall{Claim: claim, CaseID: a.Cases[0].ID, SHA256: digest}
	out := rudyFixtureAsync(t, func() (wireResponse, error) {
		return s.exchange("POST", path+"/model", s.b, "", model)
	})
	call, _ := manager.accept(t, timeout)
	if got := within(t, out, 5*time.Second); got.code != 502 && got.code != 409 {
		t.Fatalf("accepted call passed its deadline: %d", got.code)
	}
	checkFault(t, manager.peer.result(call, chatResult(rudyManagerID, rudyManagerRevision)), "idempotency_conflict")
	var state string
	var cleared bool
	if err := s.g.db.QueryRow(`SELECT state,request_ciphertext IS NULL AND result_ciphertext IS NULL
		FROM gateway_model_provider_calls WHERE call_id=$1`, call).Scan(&state, &cleared); err != nil || state != modelUnknown || !cleared {
		t.Fatalf("expired offer receipt: %s, cleared=%t (%v)", state, cleared, err)
	}
	s.want(200, "POST", path+"/finish", s.b, "", rudysandbox.Finish{Claim: claim, DraftSHA256: a.Draft.SHA256})
	result := s.read(run.ID)
	if result.Status != "expired" || result.Evidence != "not_verified" || result.Usage.Held != run.Budget.PerRequest || result.Usage.UnknownCalls != 1 {
		t.Fatalf("accepted round settled as %s with %d held and %d unknown calls; want expired with %d held and one unknown call",
			result.Status, result.Usage.Held, result.Usage.UnknownCalls, run.Budget.PerRequest)
	}
}

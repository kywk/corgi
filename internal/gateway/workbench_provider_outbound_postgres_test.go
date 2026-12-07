package gateway

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const outboundPrompt = "outbound-secret-prompt-text"

type outboundClient struct {
	t         *testing.T
	f         fixture
	id, token string
	session   string
	epoch     int64
	revision  int64
}

func (c *outboundClient) do(method, path string, body any) wireResponse {
	c.t.Helper()
	got, err := c.f.exchangeAt(method, "/v1/model-providers/"+c.id+path, c.token, "", body)
	if err != nil {
		c.t.Fatal(err)
	}
	return got
}

func (c *outboundClient) open(revision int64, max, busy int64, models ...string) wireResponse {
	c.t.Helper()
	got := c.do("POST", "/sessions", map[string]any{"protocol_version": 1, "client_name": "test", "client_version": "1",
		"transport_fallbacks": 0, "manager_id": c.id, "revision": revision, "models": models, "max_workers": max, "busy_workers": busy})
	if got.code == 200 {
		opened := unpack[SessionOpenedProvider](c.t, got)
		c.session, c.epoch, c.revision = opened.SessionID, opened.Epoch, revision
	}
	return got
}

type providerStateWire struct {
	AvailableUntil string          `json:"available_until"`
	Offers         []providerOffer `json:"offers"`
	Session        struct {
		WakeReason string `json:"wake_reason"`
		Transport  string `json:"transport"`
	} `json:"session"`
}

func (c *outboundClient) poll(free, max int64, wait int) (wireResponse, providerStateWire) {
	c.t.Helper()
	got := c.do("POST", "/sessions/"+c.session+"/poll", map[string]any{"revision": c.revision, "max_workers": max,
		"busy_workers": max - free, "free_slots": free, "wait_seconds": wait})
	var state providerStateWire
	if got.code == 200 {
		state = unpack[providerStateWire](c.t, got)
	}
	return got, state
}

func (c *outboundClient) waitOffer(free, max int64) string {
	c.t.Helper()
	for i := 0; i < 15; i++ {
		if _, state := c.poll(free, max, 1); len(state.Offers) != 0 {
			return state.Offers[0].CallID
		}
	}
	c.t.Fatal("no offer arrived")
	return ""
}

func (c *outboundClient) accept(callID string) wireResponse {
	return c.do("POST", "/calls/"+callID+"/accept", map[string]string{"session_id": c.session})
}

func (c *outboundClient) result(callID string, body map[string]any) wireResponse {
	body["session_id"] = c.session
	return c.do("POST", "/calls/"+callID+"/result", body)
}

func chatResult(id string, revision int64) map[string]any {
	return map[string]any{"result": map[string]any{"manager_id": id, "revision": revision, "response": map[string]any{
		"id": "chatcmpl-1", "object": "chat.completion", "choices": []any{},
		"usage": map[string]int{"prompt_tokens": 2, "completion_tokens": 1}}}}
}

type outboundScenario struct {
	t        *testing.T
	f        fixture
	g        *Gateway
	db       *sql.DB
	provider *outboundClient
	node     string
	work     assignment
	calls    int
}

func newOutboundScenario(t *testing.T) *outboundScenario {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = 10*time.Second, 30*time.Second
	old := providerCallTick
	providerCallTick = 100 * time.Millisecond
	t.Cleanup(func() { providerCallTick = old })
	ctx := context.Background()
	g, err := Open(ctx, f.config)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(g.Handler())
	t.Cleanup(func() { server.Close(); g.Close() })
	f.base = server.URL
	db := f.releaseDB()
	policy := basicPolicy("qa")
	policy.ModelRequestBudget = 100
	policy.ModelIDs = append(policy.ModelIDs, "boreal-assist")
	f.project("pw01-alpha", policy, policy)
	if _, err := BackfillWorkbenchScopes(ctx, db, []WorkbenchScopeMapping{{
		LegacyScope: Scope{ProjectID: "pw01-alpha", WorkspaceID: "qa"}, Scope: Scope{ProjectID: "pw01-alpha", WorkspaceID: "pw01-team-a"},
		Source: "os09", ConfirmedBy: "fixture"}}, time.Time{}); err != nil {
		t.Fatal(err)
	}
	f.want(200, "PUT", providerAdminPath+"/boreal", testAdmin, "", map[string]any{"kind": providerManager, "name": "Boreal",
		"connection_mode": "outbound", "enabled": true, "expected_version": 0})
	issued := unpack[ProviderCredential](t, f.want(201, "POST", providerAdminPath+"/boreal/credentials", testAdmin, "", nil))
	s := &outboundScenario{t: t, f: f, g: g, db: db, provider: &outboundClient{t: t, f: f, id: "boreal", token: issued.Token}}
	if got := s.provider.open(1, 4, 0, "summary-v1"); got.code != 200 {
		t.Fatalf("open session: %d %s", got.code, got.body)
	}
	f.want(200, "PUT", "/admin/workbench/workspaces/pw01-team-a/provider-grants/boreal", testAdmin, "", map[string]bool{"enabled": true})
	f.want(200, "PUT", "/admin/projects/pw01-alpha/models/boreal-assist", testAdmin, "", map[string]any{
		"name": "boreal-assist", "enabled": true, "provider_model": ProviderModelRef{ProviderID: "boreal", ModelID: "summary-v1"}})
	f.addAgent("pw01-backup", "work", routeGateway, 8)
	f.want(200, "PATCH", "/admin/company-agents/pw01-backup", testAdmin, "", map[string]string{"model_id": "boreal-assist"})
	f.assignAgent("pw01-alpha", "qa", "pw01-backup")
	alpha := f.key("pw01-alpha", RoleProject, "qa").Token
	s.node = f.node("provider-worker", "managed", "pw01-alpha")
	f.want(200, "POST", "/nodes/provider-worker/heartbeat", s.node, "", map[string][]string{"ready_model_ids": {"boreal-assist"}})
	input := taskInput("outbound-task")
	input.AgentID = "pw01-backup"
	f.submit(alpha, input)
	s.work = f.claim(200, "provider-worker", s.node, "outbound")
	return s
}

// model starts a node model request and returns its eventual response.
func (s *outboundScenario) model(requestID string, headers ...func(*http.Request)) <-chan wireResponse {
	return s.modelAt(s.f.base, requestID, headers...)
}

// modelAt does not use fixture.exchange: its 5 second client timeout is shorter
// than some of the waits under test.
func (s *outboundScenario) modelAt(base, requestID string, headers ...func(*http.Request)) <-chan wireResponse {
	out := make(chan wireResponse, 1)
	body, err := json.Marshal(modelCall{Version: s.work.LeaseVersion, RequestID: requestID,
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"` + outboundPrompt + `"}]}`)})
	if err != nil {
		s.t.Fatal(err)
	}
	r, err := http.NewRequest("POST", base+"/v1/nodes/provider-worker/attempts/"+s.work.AttemptID+"/model", bytes.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	r.Header.Set("Authorization", "Bearer "+s.node)
	r.Header.Set("Content-Type", "application/json")
	for _, configure := range headers {
		configure(r)
	}
	go func() {
		response, err := (&http.Client{Timeout: 20 * time.Second}).Do(r)
		if err != nil {
			out <- wireResponse{code: -1}
			return
		}
		defer response.Body.Close()
		value, _ := io.ReadAll(response.Body)
		out <- wireResponse{response.StatusCode, value}
	}()
	return out
}

func (s *outboundScenario) callRow(callID string) (state, reason string, request, result []byte) {
	s.t.Helper()
	if err := s.db.QueryRow(`SELECT state,reason,request_ciphertext,result_ciphertext FROM gateway_model_provider_calls WHERE call_id=$1`,
		callID).Scan(&state, &reason, &request, &result); err != nil {
		s.t.Fatal(err)
	}
	return
}

func within(t *testing.T, out <-chan wireResponse, d time.Duration) wireResponse {
	t.Helper()
	select {
	case got := <-out:
		return got
	case <-time.After(d):
		t.Fatal("model request did not finish")
	}
	return wireResponse{}
}

func receiptStatus(t *testing.T, db *sql.DB, attempt, request string) string {
	t.Helper()
	var status string
	if err := db.QueryRow(`SELECT status FROM gateway_model_calls WHERE attempt_id=$1 AND request_id=$2`, attempt, request).Scan(&status); err != nil {
		t.Fatal(err)
	}
	return status
}

func TestPostgresOutboundProviderConfigAndCredentials(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = 10*time.Second, 30*time.Second
	f.base = f.start()
	put := func(code int, body map[string]any) wireResponse {
		return f.want(code, "PUT", providerAdminPath+"/boreal", testAdmin, "", body)
	}
	checkFault(t, put(400, map[string]any{"kind": providerManager, "name": "B", "connection_mode": "outbound",
		"endpoint": "https://boreal.example.internal/mcp", "enabled": true, "expected_version": 0}), "invalid_request")
	checkFault(t, put(400, map[string]any{"kind": providerOpenAI, "name": "B", "connection_mode": "outbound", "enabled": true, "expected_version": 0}), "invalid_request")
	p := unpack[workbenchProvider](t, put(200, map[string]any{"kind": providerManager, "name": "Boreal", "connection_mode": "outbound",
		"enabled": true, "expected_version": 0}))
	if p.ConnectionMode != "outbound" || p.ConnectionState != "disconnected" || p.Transport != nil || p.LastSeenAt != nil || p.SessionEpoch != nil || p.Available || p.CredentialConfigured {
		t.Fatalf("new outbound provider: %+v", p)
	}
	checkFault(t, put(409, map[string]any{"kind": providerManager, "name": "Boreal", "connection_mode": "inbound",
		"endpoint": "https://boreal.example.internal/mcp", "enabled": true, "expected_version": 1}), "version_conflict")
	// Inbound defaults.
	f.want(200, "PUT", providerAdminPath+"/atlas", testAdmin, "", map[string]any{"kind": providerOpenAI, "name": "Atlas",
		"endpoint": "https://atlas.example.com/v1", "enabled": true, "expected_version": 0})
	atlas := unpack[map[string][]workbenchProvider](t, f.want(200, "GET", providerAdminPath, testAdmin, "", nil))["providers"][0]
	if atlas.ConnectionMode != "inbound" || atlas.ConnectionState != "disconnected" || atlas.Transport != nil || atlas.SessionEpoch != nil {
		t.Fatalf("inbound defaults: %+v", atlas)
	}
	checkFault(t, f.want(409, "POST", providerAdminPath+"/atlas/credentials", testAdmin, "", nil), "invalid_state")
	checkFault(t, f.want(400, "POST", providerAdminPath+"/boreal/credentials", testAdmin, "", map[string]string{"credential_type": "mtls"}), "invalid_request")

	issued := unpack[ProviderCredential](t, f.want(201, "POST", providerAdminPath+"/boreal/credentials", testAdmin, "", map[string]string{"credential_type": "bearer"}))
	if !strings.HasPrefix(issued.Token, providerTokenPrefix) || issued.CredentialType != "bearer" || issued.ExpiresAt != nil {
		t.Fatalf("issued credential %s has an unexpected shape", issued.CredentialID)
	}
	var stored []byte
	var kind string
	db := f.releaseDB()
	if err := db.QueryRow(`SELECT token_hash,credential_type FROM gateway_provider_credentials WHERE credential_id=$1`, issued.CredentialID).Scan(&stored, &kind); err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256([]byte(issued.Token))
	if !bytes.Equal(stored, hash[:]) || kind != "bearer" {
		t.Fatal("credential must be stored as a hash only")
	}
	if listing := f.want(200, "GET", providerAdminPath, testAdmin, "", nil); bytes.Contains(listing.body, []byte(issued.Token)) {
		t.Fatal("token appears after issue")
	}

	client := &outboundClient{t: t, f: f, id: "boreal", token: issued.Token}
	if got := client.open(1, 2, 0, "summary-v1"); got.code != 200 {
		t.Fatalf("open: %d %s", got.code, got.body)
	}
	opened := client.do("POST", "/sessions", map[string]any{"protocol_version": 1, "client_name": "t", "client_version": "1", "manager_id": "boreal",
		"revision": 1, "models": []string{"summary-v1"}, "max_workers": 2, "busy_workers": 0})
	if opened.code != 200 || unpack[SessionOpenedProvider](t, opened).ModelCallTimeoutSeconds != 300 {
		t.Fatalf("session reopen must advertise model_call_timeout_seconds 300: %s", opened.body)
	}
	older := *client
	client.session = unpack[SessionOpenedProvider](t, opened).SessionID
	client.epoch++
	got, _ := older.poll(2, 2, 1)
	if got.code != 409 {
		t.Fatalf("superseded session: %d", got.code)
	}
	checkFault(t, got, "session_superseded")
	p = unpack[map[string][]workbenchProvider](t, f.want(200, "GET", providerAdminPath, testAdmin, "", nil))["providers"][1]
	if p.ConnectionState != "connected" || p.SessionEpoch == nil || *p.SessionEpoch != 2 || p.LastSeenAt == nil || !p.CredentialConfigured {
		t.Fatalf("connected provider: %+v", p)
	}
	// Revision rules.
	if got := client.open(1, 2, 0, "other"); got.code != 409 {
		t.Fatalf("same revision, other catalog: %d", got.code)
	}
	if got := client.open(1, 2, 0, "summary-v1"); got.code != 200 {
		t.Fatalf("same revision, same catalog: %d", got.code)
	}
}

func TestPostgresOutboundProviderRotateAndRevoke(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = 10*time.Second, 30*time.Second
	f.base = f.start()
	db := f.releaseDB()
	f.want(200, "PUT", providerAdminPath+"/boreal", testAdmin, "", map[string]any{"kind": providerManager, "name": "Boreal",
		"connection_mode": "outbound", "enabled": true, "expected_version": 0})
	first := unpack[ProviderCredential](t, f.want(201, "POST", providerAdminPath+"/boreal/credentials", testAdmin, "", nil))
	checkFault(t, f.want(400, "POST", providerAdminPath+"/boreal/credentials/"+first.CredentialID+"/rotate", testAdmin, "", map[string]int{"overlap_seconds": 604801}), "invalid_request")
	rotated := unpack[ProviderCredential](t, f.want(201, "POST", providerAdminPath+"/boreal/credentials/"+first.CredentialID+"/rotate", testAdmin, "", map[string]int{"overlap_seconds": 3600}))
	if rotated.PreviousExpiresAt == nil || rotated.Token == first.Token || rotated.CredentialID == first.CredentialID {
		t.Fatalf("rotated credential %s has an unexpected shape", rotated.CredentialID)
	}
	oldClient := &outboundClient{t: t, f: f, id: "boreal", token: first.Token}
	newClient := &outboundClient{t: t, f: f, id: "boreal", token: rotated.Token}
	if got := oldClient.open(1, 2, 0, "m"); got.code != 200 {
		t.Fatalf("old token during overlap: %d", got.code)
	}
	if _, err := db.Exec(`UPDATE gateway_provider_credentials SET expires_at=now()-interval '1 second' WHERE credential_id=$1`, first.CredentialID); err != nil {
		t.Fatal(err)
	}
	if got := oldClient.do("POST", "/sessions", map[string]any{}); got.code != 401 {
		t.Fatalf("old token after overlap: %d", got.code)
	}
	if got, _ := oldClient.poll(2, 2, 1); got.code != 401 {
		t.Fatalf("session of an expired credential must answer 401: %d", got.code)
	}
	if got := newClient.open(1, 2, 0, "m"); got.code != 200 {
		t.Fatalf("new token: %d", got.code)
	}
	// Another provider's token is a 404, not a 401.
	f.want(200, "PUT", providerAdminPath+"/other", testAdmin, "", map[string]any{"kind": providerManager, "name": "Other",
		"connection_mode": "outbound", "enabled": true, "expected_version": 0})
	foreign := &outboundClient{t: t, f: f, id: "other", token: rotated.Token}
	checkFault(t, foreign.do("POST", "/sessions", map[string]any{}), "not_found")
	if got, _ := newClient.poll(2, 2, 1); got.code != 200 {
		t.Fatal("live session must poll")
	}
	f.want(204, "DELETE", providerAdminPath+"/boreal/credentials/"+rotated.CredentialID, testAdmin, "", nil)
	if got, _ := newClient.poll(2, 2, 1); got.code != 401 {
		t.Fatalf("revoked credential on an active session: %d", got.code)
	}
	p := unpack[map[string][]workbenchProvider](t, f.want(200, "GET", providerAdminPath, testAdmin, "", nil))["providers"][0]
	if p.ConnectionState != "disconnected" || p.Available {
		t.Fatalf("revoked provider: %+v", p)
	}
}

func TestPostgresOutboundProviderCallSuccessAndPayloadHandling(t *testing.T) {
	s := newOutboundScenario(t)
	p := s.provider
	out := s.model("call-success")
	callID := p.waitOffer(4, 4)
	// Offers hold identity and deadline only.
	_, state := p.poll(4, 4, 1)
	raw, _ := json.Marshal(state)
	if bytes.Contains(raw, []byte(outboundPrompt)) {
		t.Fatal("offer carried the inference body")
	}
	_, _, request, _ := s.callRow(callID)
	if len(request) == 0 || bytes.Contains(request, []byte(outboundPrompt)) {
		t.Fatal("in-flight request must be stored sealed")
	}
	first := p.accept(callID)
	if first.code != 200 || !bytes.Contains(first.body, []byte(outboundPrompt)) || !bytes.Contains(first.body, []byte(providerCallMethod)) {
		t.Fatalf("accept: %d", first.code)
	}
	if again := p.accept(callID); again.code != 200 || !bytes.Equal(again.body, first.body) {
		t.Fatal("same session accept must replay the same content")
	}
	other := *p
	other.session = "msess-other"
	checkFault(t, other.accept(callID), "not_found")
	checkFault(t, p.result(callID, map[string]any{"result": map[string]any{}, "error": map[string]any{"code": "unknown"}}), "invalid_request")
	checkFault(t, p.result(callID, map[string]any{"error": map[string]any{"code": "timeout"}}), "invalid_request")
	if got := p.result(callID, chatResult("boreal", 1)); got.code != 200 || !bytes.Contains(got.body, []byte(`"succeeded"`)) {
		t.Fatalf("result: %d %s", got.code, got.body)
	}
	if got := within(t, out, 10*time.Second); got.code != 200 {
		t.Fatalf("node model response: %d %s", got.code, got.body)
	}
	state2, _, request, result := s.callRow(callID)
	if state2 != "succeeded" || request != nil || result != nil {
		t.Fatalf("terminal call keeps bodies: %s %v %v", state2, request != nil, result != nil)
	}
	if receiptStatus(t, s.db, s.work.AttemptID, "call-success") != modelSucceeded {
		t.Fatal("receipt must be succeeded")
	}
	// A result resent with the same content replays; different content conflicts.
	if got := p.result(callID, chatResult("boreal", 1)); got.code != 200 {
		t.Fatalf("idempotent resend: %d", got.code)
	}
	checkFault(t, p.result(callID, map[string]any{"error": map[string]any{"code": "unknown"}}), "idempotency_conflict")
}

func TestPostgresOutboundProviderErrorMapping(t *testing.T) {
	s := newOutboundScenario(t)
	p := s.provider
	for _, tc := range []struct{ code, call, receipt string }{
		{"upstream_failed", "failed", modelFailed}, {"unknown", "unknown", modelUnknown}, {"not_sent", "not_sent", modelFailed}} {
		out := s.model("call-" + tc.code)
		callID := p.waitOffer(4, 4)
		if p.accept(callID).code != 200 {
			t.Fatal("accept")
		}
		got := p.result(callID, map[string]any{"error": map[string]any{"code": tc.code}})
		if got.code != 200 || !bytes.Contains(got.body, []byte(`"`+tc.call+`"`)) {
			t.Fatalf("%s: %d %s", tc.code, got.code, got.body)
		}
		if again := p.result(callID, map[string]any{"error": map[string]any{"code": tc.code}}); again.code != 200 {
			t.Fatalf("resend %s: %d", tc.code, again.code)
		}
		if resp := within(t, out, 10*time.Second); resp.code != 502 {
			t.Fatalf("%s node response: %d %s", tc.code, resp.code, resp.body)
		}
		if receiptStatus(t, s.db, s.work.AttemptID, "call-"+tc.code) != tc.receipt {
			t.Fatalf("%s receipt %s", tc.code, receiptStatus(t, s.db, s.work.AttemptID, "call-"+tc.code))
		}
	}
}

func TestPostgresOutboundProviderTimeRules(t *testing.T) {
	s := newOutboundScenario(t)
	p := s.provider
	// No free slot for 2 seconds: not_sent, and the body is gone.
	p.poll(0, 4, 1)
	start := time.Now()
	out := s.model("no-slot")
	if got := within(t, out, 10*time.Second); got.code != 502 || time.Since(start) < 2*time.Second {
		t.Fatalf("no slot: %d after %v", got.code, time.Since(start))
	}
	var state, reason string
	if err := s.db.QueryRow(`SELECT state,reason FROM gateway_model_provider_calls WHERE request_id='no-slot'`).Scan(&state, &reason); err != nil ||
		state != "not_sent" || reason != "no_free_slot" {
		t.Fatalf("no slot call: %s/%s %v", state, reason, err)
	}
	// An offer left unaccepted for 5 seconds goes back to the queue and is offered again.
	p.poll(4, 4, 1)
	out = s.model("requeue")
	callID := p.waitOffer(4, 4)
	p.poll(0, 4, 1) // no room, so the requeued call waits in the queue
	time.Sleep(providerOfferWindow + 300*time.Millisecond)
	checkFault(t, p.accept(callID), "invalid_state")
	callID2 := p.waitOffer(4, 4)
	if callID2 != callID {
		t.Fatal("requeued call must be offered again")
	}
	if p.accept(callID).code != 200 || p.result(callID, chatResult("boreal", 1)).code != 200 {
		t.Fatal("requeued call must complete")
	}
	if got := within(t, out, 10*time.Second); got.code != 200 {
		t.Fatalf("requeued call: %d", got.code)
	}
	var offers int
	if err := s.db.QueryRow(`SELECT offer_count FROM gateway_model_provider_calls WHERE call_id=$1`, callID).Scan(&offers); err != nil || offers != 2 {
		t.Fatalf("offer count %d %v", offers, err)
	}
	// Session superseded after accept: unknown.
	out = s.model("superseded")
	callID = p.waitOffer(4, 4)
	p.accept(callID)
	if got := p.open(1, 4, 1, "summary-v1"); got.code != 200 {
		t.Fatalf("reopen: %d %s", got.code, got.body)
	}
	if got := within(t, out, 10*time.Second); got.code != 502 {
		t.Fatalf("superseded: %d", got.code)
	}
	if st, rs, _, _ := s.callRow(callID); st != "unknown" || rs != "session_superseded" {
		t.Fatalf("superseded call: %s/%s", st, rs)
	}
	if receiptStatus(t, s.db, s.work.AttemptID, "superseded") != modelUnknown {
		t.Fatal("superseded receipt must be unknown")
	}
	// Deadline after accept: unknown. A shorter timeout keeps the test quick.
	s.g.modelCallTimeout = 3 * time.Second
	out = s.model("deadline")
	callID = p.waitOffer(4, 4)
	p.accept(callID)
	if got := within(t, out, 10*time.Second); got.code != 502 {
		t.Fatalf("deadline: %d", got.code)
	}
	if st, rs, _, _ := s.callRow(callID); st != "unknown" || rs != "deadline" {
		t.Fatalf("deadline call: %s/%s", st, rs)
	}
	checkFault(t, p.result(callID, chatResult("boreal", 1)), "idempotency_conflict")
	// Provider not available: immediate not_sent.
	if got := p.do("DELETE", "/sessions/"+p.session, nil); got.code != 204 {
		t.Fatalf("delete session: %d", got.code)
	}
	checkFault(t, p.do("DELETE", "/sessions/"+p.session, nil), "not_found")
	if got := within(t, s.model("gone"), 5*time.Second); got.code != 502 {
		t.Fatalf("unavailable: %d", got.code)
	}
	if err := s.db.QueryRow(`SELECT state,reason FROM gateway_model_provider_calls WHERE request_id='gone'`).Scan(&state, &reason); err != nil ||
		state != "not_sent" || reason != "unavailable" {
		t.Fatalf("unavailable call: %s/%s %v", state, reason, err)
	}
}

func TestPostgresOutboundProviderLongWaitAndLegacy(t *testing.T) {
	s := newOutboundScenario(t)
	p := s.provider
	old := modelWaitHold
	modelWaitHold, modelPollInterval = time.Second, 200*time.Millisecond
	t.Cleanup(func() { modelWaitHold, modelPollInterval = old, time.Second })
	wait := func(r *http.Request) { r.Header.Set(modelWaitHeader, "1") }
	for _, bad := range []string{"0", "true", "2"} {
		got := within(t, s.model("bad-"+bad, func(r *http.Request) { r.Header.Set(modelWaitHeader, bad) }), 5*time.Second)
		checkFault(t, got, "invalid_request")
	}
	first := within(t, s.model("long", wait), 5*time.Second)
	if first.code != 202 {
		t.Fatalf("first long request: %d %s", first.code, first.body)
	}
	var pending struct {
		RequestID string `json:"request_id"`
		Status    string `json:"status"`
		Retry     int    `json:"retry_after_seconds"`
	}
	if err := json.Unmarshal(first.body, &pending); err != nil || pending.RequestID != "long" || pending.Status != "pending" || pending.Retry != 1 {
		t.Fatalf("pending body: %s", first.body)
	}
	callID := p.waitOffer(4, 4)
	p.accept(callID)
	if got := within(t, s.model("long", wait), 5*time.Second); got.code != 202 {
		t.Fatalf("retry while running: %d", got.code)
	}
	// A legacy retry of a running request still gets 409.
	checkFault(t, within(t, s.model("long"), 5*time.Second), "model_request_pending")
	// A second Gateway instance receives the result through NOTIFY.
	second, err := Open(context.Background(), s.f.config)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(second.Handler())
	t.Cleanup(func() { server.Close(); second.Close() })
	retry := s.modelAt(server.URL, "long", wait)
	time.Sleep(300 * time.Millisecond)
	if got := p.result(callID, chatResult("boreal", 1)); got.code != 200 {
		t.Fatalf("result: %d", got.code)
	}
	if got := within(t, retry, 5*time.Second); got.code != 200 && got.code != 202 {
		t.Fatalf("cross instance retry: %d %s", got.code, got.body)
	}
	done := within(t, s.model("long", wait), 5*time.Second)
	if done.code != 200 {
		t.Fatalf("completed retry: %d %s", done.code, done.body)
	}
	var calls int
	if err := s.db.QueryRow(`SELECT count(*) FROM gateway_model_provider_calls WHERE request_id='long'`).Scan(&calls); err != nil || calls != 1 {
		t.Fatalf("upstream calls %d %v", calls, err)
	}
}

func TestPostgresOutboundProviderOfferLimits(t *testing.T) {
	raw, err := os.ReadFile("../../contracts/fixtures/node-sessions/provider-calls.json")
	if err != nil {
		t.Fatal(err)
	}
	var generic map[string]json.RawMessage
	if err := json.Unmarshal(raw, &generic); err != nil {
		t.Fatal(err)
	}
	var cases []map[string]int64
	if err := json.Unmarshal(generic["offer_limit_cases"], &cases); err != nil {
		t.Fatal(err)
	}
	var timing map[string]any
	if err := json.Unmarshal(generic["timing"], &timing); err != nil {
		t.Fatal(err)
	}
	if timing["offer_accept_seconds"].(float64) != providerOfferWindow.Seconds() || timing["slot_wait_seconds"].(float64) != providerSlotWait.Seconds() ||
		timing["available_for_seconds"].(float64) != providerAvailableFor.Seconds() || timing["retention_days"].(float64)*24 != providerCallKeep.Hours() {
		t.Fatalf("timing constants differ from the fixture: %v", timing)
	}
	s := newOutboundScenario(t)
	for i, c := range cases {
		max, free, inFlight, want := c["max_workers"], c["free_slots"], c["gateway_in_flight"], c["offers"]
		if _, err := s.db.Exec(`DELETE FROM gateway_model_provider_calls`); err != nil {
			t.Fatal(err)
		}
		insert := func(n int64, state, prefix string) {
			for j := int64(0); j < n; j++ {
				if _, err := s.db.Exec(`INSERT INTO gateway_model_provider_calls (call_id,provider_id,attempt_id,request_id,state,session_id,
					request_ciphertext,deadline,created_at,queued_at,offered_at,accepted_at)
					VALUES ($1,'boreal','a','r-'||$1,$2,CASE WHEN $2='accepted' THEN $3 END,'\x00',now()+interval '1 hour',now(),now(),
					CASE WHEN $2<>'queued' THEN now() END,CASE WHEN $2='accepted' THEN now() END)`,
					prefix+string(rune('a'+i))+string(rune('a'+j)), state, s.provider.session); err != nil {
					t.Fatal(err)
				}
			}
		}
		// Report the capacity first: the sweeper may offer as soon as calls appear.
		s.provider.poll(free, max, 1)
		insert(inFlight, "accepted", "acc")
		insert(8, "queued", "que")
		if got, _ := s.provider.poll(free, max, 1); got.code != 200 {
			t.Fatalf("heartbeat: %d", got.code)
		}
		var offered int64
		if err := s.db.QueryRow(`SELECT count(*) FROM gateway_model_provider_calls WHERE state='offered'`).Scan(&offered); err != nil || offered != want {
			t.Fatalf("case %d free=%d max=%d in_flight=%d: offered %d want %d (%v)", i, free, max, inFlight, offered, want, err)
		}
	}
}

func TestPostgresOutboundProviderRetentionAndSweep(t *testing.T) {
	s := newOutboundScenario(t)
	insert := func(id, state string, finished any, result any) {
		if _, err := s.db.Exec(`INSERT INTO gateway_model_provider_calls (call_id,provider_id,attempt_id,request_id,state,result_ciphertext,
			deadline,created_at,queued_at,finished_at) VALUES ($1,'boreal','a',$1,$2,$3,now(),now(),now(),$4)`, id, state, result, finished); err != nil {
			t.Fatal(err)
		}
	}
	insert("old", "failed", time.Now().Add(-8*24*time.Hour), nil)
	insert("recent", "failed", time.Now().Add(-6*24*time.Hour), nil)
	insert("stale-body", "succeeded", time.Now().Add(-2*time.Minute), []byte("x"))
	if err := s.g.providerTx(context.Background(), func(op *operation) error { return op.sweepProviderCalls(true) }); err != nil {
		t.Fatal(err)
	}
	var old, recent int
	var body []byte
	_ = s.db.QueryRow(`SELECT count(*) FROM gateway_model_provider_calls WHERE call_id='old'`).Scan(&old)
	_ = s.db.QueryRow(`SELECT count(*) FROM gateway_model_provider_calls WHERE call_id='recent'`).Scan(&recent)
	_ = s.db.QueryRow(`SELECT result_ciphertext FROM gateway_model_provider_calls WHERE call_id='stale-body'`).Scan(&body)
	if old != 0 || recent != 1 || body != nil {
		t.Fatalf("retention: old=%d recent=%d body=%v", old, recent, body)
	}
	// Outbound providers never sync, whether by hand or in the background.
	checkFault(t, s.f.want(409, "POST", providerAdminPath+"/boreal/sync", testAdmin, "", nil), "invalid_state")
}

func TestPostgresOutboundProviderWebSocketOffer(t *testing.T) {
	s := newOutboundScenario(t)
	p := s.provider
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(s.f.base, "http") + "/v1/model-providers/boreal/sessions/" + p.session + "/stream"
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{Subprotocols: []string{sessionSubprotocol},
		HTTPHeader: http.Header{"Authorization": {"Bearer " + p.token}}})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	send := func(seq int) {
		msg, _ := json.Marshal(map[string]any{"type": "heartbeat", "seq": seq, "revision": 1, "max_workers": 4, "busy_workers": 0, "free_slots": 4})
		if err := conn.Write(ctx, websocket.MessageText, msg); err != nil {
			t.Fatal(err)
		}
	}
	send(1)
	if _, data, err := conn.Read(ctx); err != nil || !bytes.Contains(data, []byte(`"ack":1`)) || !bytes.Contains(data, []byte(`"websocket"`)) {
		t.Fatalf("heartbeat ack: %s %v", data, err)
	}
	out := s.model("ws-call")
	_, data, err := conn.Read(ctx)
	if err != nil || !bytes.Contains(data, []byte(`"wake_reason":"call"`)) || !bytes.Contains(data, []byte(`"call_id"`)) || bytes.Contains(data, []byte(outboundPrompt)) {
		t.Fatalf("offer push: %s %v", data, err)
	}
	var state providerStateWire
	_ = json.Unmarshal(data, &state)
	p.accept(state.Offers[0].CallID)
	p.result(state.Offers[0].CallID, chatResult("boreal", 1))
	if got := within(t, out, 10*time.Second); got.code != 200 {
		t.Fatalf("ws call: %d", got.code)
	}
	// Revoking the credential closes the stream with 4001.
	var credential string
	if err := s.db.QueryRow(`SELECT credential_id FROM gateway_provider_credentials LIMIT 1`).Scan(&credential); err != nil {
		t.Fatal(err)
	}
	s.f.want(204, "DELETE", providerAdminPath+"/boreal/credentials/"+credential, testAdmin, "", nil)
	_, _, err = conn.Read(ctx)
	if websocket.CloseStatus(err) != closeUnauthenticated {
		t.Fatalf("revoked stream close: %v", err)
	}
}

func TestPostgresModelCallTimeoutConfig(t *testing.T) {
	f := newPostgresFixture(t)
	for _, bad := range []time.Duration{9 * time.Second, 3601 * time.Second, 1500 * time.Millisecond} {
		f.config.ModelCallTimeout = bad
		if g, err := Open(context.Background(), f.config); err == nil {
			g.Close()
			t.Fatalf("%v was accepted", bad)
		}
	}
	f.config.ModelCallTimeout = 0
	g, err := Open(context.Background(), f.config)
	if err != nil {
		t.Fatal(err)
	}
	if g.modelCallTimeout != 300*time.Second || g.modelHTTP.Timeout != 300*time.Second {
		t.Fatalf("default timeout %v/%v", g.modelCallTimeout, g.modelHTTP.Timeout)
	}
	g.Close()
	f.config.ModelCallTimeout = 45 * time.Second
	g, err = Open(context.Background(), f.config)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	if g.modelHTTP.Timeout != 45*time.Second {
		t.Fatal("HTTP client timeout must follow GATEWAY_MODEL_CALL_TIMEOUT")
	}
	// Node sessions advertise the same value.
	server := httptest.NewServer(g.Handler())
	defer server.Close()
	f.base = server.URL
	token := f.node("timeout-node", "managed")
	opened, err := f.exchange("POST", "/nodes/timeout-node/sessions", token, "", map[string]any{
		"protocol_version": 1, "client_name": "test", "client_version": "1"})
	if err != nil || opened.code != 200 || !bytes.Contains(opened.body, []byte(`"model_call_timeout_seconds":45`)) {
		t.Fatalf("node session: %d %s %v", opened.code, opened.body, err)
	}
}

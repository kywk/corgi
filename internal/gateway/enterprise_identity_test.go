package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func openEnterprise(t *testing.T, cfg Config, admin AdminConfig) *Gateway {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	g, err := OpenWithAdmin(ctx, cfg, admin)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = g.Close() })
	return g
}

func TestPostgresEnterpriseEmergency(t *testing.T) {
	f := postgresFixture(t)
	extra, emergency := "fixture-overlap-admin", "fixture-mira-emergency"
	g := openEnterprise(t, f.config, AdminConfig{
		BootstrapTokens: []BootstrapToken{{Token: extra, ExpiresAt: time.Now().Add(time.Hour)}},
		EmergencyTokens: map[string]string{"operator-mira": emergency},
	})
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	f.base = server.URL

	for _, token := range []string{testAdmin, extra} {
		f.want(200, "GET", "/admin/workspaces", token, "", nil)
	}
	checkFault(t, f.want(401, "GET", "/admin/workspaces", emergency, "", nil), "unauthenticated")
	client := enterpriseBrowserClient(t)
	sessionURL := server.URL + "/v1/admin/session"
	_, wire := enterpriseRequest(t, client, "POST", sessionURL, map[string]string{"admin_token": emergency}, 400)
	checkFault(t, wire, "invalid_request")
	_, wire = enterpriseRequest(t, client, "POST", sessionURL, map[string]string{"admin_token": testAdmin, "reason": "untrusted"}, 401)
	checkFault(t, wire, "unauthenticated")
	const reason = "Fixture emergency recovery"
	resp, wire := enterpriseRequest(t, client, "POST", sessionURL, map[string]string{"admin_token": emergency, "reason": reason}, 200)
	if actor := unpack[adminSessionView](t, wire).Actor; actor.Kind != "human" || actor.ID != "operator-mira" ||
		len(resp.Cookies()) != 1 || resp.Cookies()[0].MaxAge != int(emergencySessionTTL.Seconds()) {
		t.Fatalf("incorrect emergency actor or lifetime: %+v", actor)
	}
	enterpriseRequest(t, client, "GET", sessionURL, nil, 200)
	result := f.want(200, "GET", "/admin/audit?limit=200", testAdmin, "", nil)
	events := unpack[map[string][]AuditEvent](t, result)["events"]
	var emergencyID string
	for _, event := range events {
		if event.Action == "auth.login" && event.Reason == reason && event.Actor != nil &&
			event.Actor.Kind == "human" && event.Actor.ID == "operator-mira" && event.Outcome == "ok" {
			emergencyID = event.CredentialID
		}
	}
	if emergencyID == "" || strings.Contains(string(result.body), emergency) {
		t.Fatalf("missing emergency audit or included token: %s", result.body)
	}
	path := "/admin/bootstrap-credentials"
	items := unpack[map[string][]bootstrapMetadata](t, f.want(200, "GET", path, testAdmin, "", nil))["credentials"]
	for _, item := range items {
		if item.ID == emergencyID && (item.Purpose != "emergency" || item.LastUsedAt == nil) {
			t.Fatalf("incorrect emergency credential metadata: %+v", item)
		}
		if item.ExpiresAt == nil && item.Purpose == "bootstrap" {
			f.want(204, "DELETE", path+"/"+item.ID, extra, "", nil)
		}
	}
	checkFault(t, f.want(401, "GET", "/admin/workspaces", testAdmin, "", nil), "unauthenticated")
	f.want(200, "GET", "/admin/workspaces", extra, "", nil)
	f.want(204, "DELETE", path+"/"+emergencyID, extra, "", nil)
	enterpriseRequest(t, client, "GET", sessionURL, nil, 401)
	if _, err := g.db.Exec("UPDATE gateway_bootstrap_credentials SET expires_at=clock_timestamp() WHERE token_hash=$1", tokenHash(extra)); err != nil {
		t.Fatal(err)
	}
	checkFault(t, f.want(401, "GET", "/admin/workspaces", extra, "", nil), "unauthenticated")
}

func TestPostgresEnterpriseEmbeddedScope(t *testing.T) {
	f := postgresFixture(t)
	p := basicPolicy()
	f.project("alpha", p, p, fixtureQA, fixtureStaging)
	f.project("beta", p, p, fixtureQA, fixtureStaging)
	var revoked atomic.Bool
	g := openEnterprise(t, f.config, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		if r.Header.Get("X-Test-Admin-Role") != "actor" {
			return AdminIdentity{}, nil
		}
		identity := AdminIdentity{Actor: Actor{Kind: "human", ID: "host-actor"}, Assignments: []RoleAssignment{
			{Role: workbenchWorkspaceManager, Scope: Scope{WorkspaceID: "beta"}},
		}}
		if !revoked.Load() {
			identity.Assignments = append(identity.Assignments, RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}})
		}
		return identity, nil
	}})
	server := httptest.NewServer(g)
	t.Cleanup(server.Close)
	f.base = server.URL
	request := func(status int, method, path string, body any) {
		t.Helper()
		out, err := f.exchange(method, path, "", "", body, func(r *http.Request) {
			r.Header.Set("X-Test-Admin-Role", "actor")
		})
		if err != nil || out.code != status {
			t.Fatalf("%s %s got %d %s (%v), want %d", method, path, out.code, out.body, err, status)
		}
	}
	body := map[string]any{"name": "Scoped"}
	request(200, "PATCH", "/admin/workspaces/alpha/projects/"+fixtureQA, body)
	request(404, "PATCH", "/admin/workspaces/alpha/projects/"+fixtureMissing, body)
	request(404, "PATCH", "/admin/workspaces/beta/projects/"+fixtureQA, body)
	request(404, "GET", "/admin/workspaces/beta", nil)
	request(200, "GET", "/admin/workspaces/alpha", nil)
	request(403, "PATCH", "/admin/workspaces/alpha", body)
	revoked.Store(true)
	request(403, "PATCH", "/admin/workspaces/alpha/projects/"+fixtureQA, body)
}

func TestPostgresEnterpriseMachineCredentials(t *testing.T) {
	f := postgresFixture(t)
	p := basicPolicy()
	f.project("alpha", p, p, fixtureQA)
	f.project("beta", p, p, fixtureQA)
	oldKey := f.key("alpha", fixtureQA)
	expires := time.Now().Add(time.Hour)
	newKey := f.rotateFixtureKey(oldKey, &expires)
	for _, key := range []issuedKey{oldKey, newKey} {
		if key.Key.WorkspaceID != "alpha" || key.Key.ProjectID != fixtureQA || key.Key.ExpiresAt == nil {
			t.Fatalf("invalid issued key: %+v", key.Key)
		}
		f.service(key.Token)
	}
	// End the overlap without revoking the whole lineage.
	releaseExec(t, f.app.db, `UPDATE gateway_keys SET revoke_after=clock_timestamp() WHERE id=$1`, oldKey.Key.ID)
	checkFault(t, f.want(401, "GET", "/projects/"+fixtureQA+"/resources/leases/missing", oldKey.Token, "", nil), "unauthenticated")
	f.service(newKey.Token)

	oldNode := f.node("node-one", "self_managed", "alpha")
	f.node("node-two", "self_managed", "beta")
	path := "/admin/nodes/node-one/credentials"
	items := unpack[map[string][]NodeCredential](t, f.want(200, "GET", path, testAdmin, "", nil))["credentials"]
	if len(items) != 1 || items[0].Purpose != "node" || items[0].ExpiresAt == nil {
		t.Fatalf("invalid node credentials: %+v", items)
	}
	oldPath := path + "/" + items[0].ID
	type issued struct {
		Credential NodeCredential `json:"credential"`
		Token      string         `json:"token"`
	}
	newNode := unpack[issued](t, f.want(201, "POST", oldPath+"/rotate", testAdmin, "", nil))
	for _, token := range []string{oldNode, newNode.Token} {
		f.beatWant(200, "/nodes/node-one", token, nil)
		checkFault(t, f.beatWant(404, "/nodes/node-two", token, nil), "not_found")
	}
	checkFault(t, f.want(404, "DELETE", "/admin/nodes/node-two/credentials/"+items[0].ID, testAdmin, "", nil), "not_found")
	f.want(204, "DELETE", oldPath, testAdmin, "", nil)
	checkFault(t, f.beatWant(401, "/nodes/node-one", oldNode, nil), "unauthenticated")
	f.beatWant(200, "/nodes/node-one", newNode.Token, nil)
	items = unpack[map[string][]NodeCredential](t, f.want(200, "GET", path, testAdmin, "", nil))["credentials"]
	if len(items) != 2 || items[0].LastUsedAt == nil || items[0].RevokedAt == nil || items[1].LastUsedAt == nil {
		t.Fatalf("rotation metadata: %+v", items)
	}

	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`UPDATE gateway_keys SET expires_at=clock_timestamp() WHERE id=$1`, newKey.Key.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE gateway_node_credentials SET expires_at=clock_timestamp() WHERE id=$1`, newNode.Credential.ID); err != nil {
		t.Fatal(err)
	}
	checkFault(t, f.want(401, "GET", "/projects/"+fixtureQA+"/resources/leases/missing", newKey.Token, "", nil), "unauthenticated")
	checkFault(t, f.beatWant(401, "/nodes/node-one", newNode.Token, nil), "unauthenticated")
}

func TestPostgresEnterpriseNodeRotationInFlight(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = 10*time.Second, 30*time.Second
	scope := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
	snapshot := consumerFixtureSnapshot(testAgent, "work", 1)
	snapshot.Tools = []string{"records.read"}
	f = f.withResourceHosts(routeGateway, []Scope{scope}, "model-node")
	f.base = f.start()
	policy := basicPolicy()
	policy.ModelRequestBudget = 1
	f.project("alpha", policy, policy, fixtureQA)
	called, release := make(chan struct{}, 1), make(chan struct{}, 1)
	var invocations atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/models" {
			writeReply(w, respond(200, map[string]any{"data": []map[string]string{{"id": testModel}}}))
			return
		}
		if invocations.Add(1) == 1 {
			called <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		writeReply(w, respond(200, map[string]any{"choices": []any{}}))
	}))
	defer provider.Close()
	defer close(release)
	model := ea5SetupOpenAIModel(t, f, testProvider, provider.URL, "fixture", testModel, []string{routeGateway}, nil)
	f.grantProvider(scope.WorkspaceID, model.ProviderID)
	f.addConsumerAgent(snapshot)
	f.assignAgent("alpha", fixtureQA, testAgent)
	token := f.node("model-node", "managed", "alpha")
	f.seedTask(f.key("alpha", fixtureQA).Token, snapshot, "node-rotate-in-flight")
	attempt := f.claimLoaded("model-node", token, "rotation-claim")
	path := "/nodes/model-node/attempts/" + attempt.AttemptID + "/model"
	call := modelCall{Version: attempt.LeaseVersion, RequestID: "rotation-model",
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"fixture"}]}`)}

	type result struct {
		response wireResponse
		err      error
	}
	done := make(chan result, 1)
	go func() {
		resp, err := f.exchange("POST", path, token, "", call)
		done <- result{resp, err}
	}()
	select {
	case <-called:
	case out := <-done:
		t.Fatalf("model call ended before it was dispatched: %d %s %v", out.response.code, out.response.body, out.err)
	case <-time.After(5 * time.Second):
		t.Fatal("model call was not dispatched")
	}
	credentials := "/admin/nodes/model-node/credentials"
	items := unpack[map[string][]NodeCredential](t, f.want(200, "GET", credentials, testAdmin, "", nil))["credentials"]
	if len(items) != 1 {
		t.Fatalf("want one initial node credential, got %+v", items)
	}
	old := credentials + "/" + items[0].ID
	rotated := unpack[map[string]json.RawMessage](t, f.want(201, "POST", old+"/rotate", testAdmin, "", nil))
	var replacement string
	if err := json.Unmarshal(rotated["token"], &replacement); err != nil {
		t.Fatal(err)
	}
	f.want(204, "DELETE", old, testAdmin, "", nil)
	checkFault(t, f.want(401, "POST", path, token, "", call), "unauthenticated")
	release <- struct{}{}
	out := <-done
	if out.err != nil || out.response.code != 200 {
		t.Fatalf("in-flight model call failed after rotation: %d %s %v", out.response.code, out.response.body, out.err)
	}
	f.want(200, "POST", path, replacement, "", call)
	if invocations.Load() != 1 {
		t.Fatal("the replacement token repeated the provider request")
	}
}

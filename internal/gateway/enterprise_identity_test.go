package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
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

func TestPostgresEnterpriseAdminRouteMatrix(t *testing.T) {
	f := postgresFixture(t)
	p := basicPolicy("qa")
	f.project("notes-project", p, p)
	g := openEnterprise(t, f.config, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		role := Role(r.Header.Get("X-Test-Admin-Role"))
		if role == "" {
			return AdminIdentity{}, nil
		}
		scope := Scope{ProjectID: "notes-project"}
		if role == RolePlatformAdmin {
			scope = Scope{}
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "matrix-user"}, Grants: []Grant{{Role: role, Scope: scope}}}, nil
	}})
	s := httptest.NewServer(g)
	t.Cleanup(s.Close)
	f.base = s.URL

	var fixture struct {
		Routes []struct {
			V1Role string   `json:"v1_role"`
			Roles  []Role   `json:"enterprise_roles"`
			Paths  []string `json:"routes"`
		} `json:"admin_routes"`
	}
	data, err := os.ReadFile("../../contracts/fixtures/enterprise-e0/identity.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Routes) == 0 {
		t.Fatal("E0 admin baseline is empty")
	}
	paths := strings.NewReplacer("{project_id}", "notes-project", "{workspace_id}", "qa",
		"{id}", "missing", "{agent_id}", "missing", "{node_id}", "missing",
		"{pool_id}", "missing", "{key_id}", "missing", "{model_id}", "missing")
	for _, group := range fixture.Routes {
		for _, pattern := range group.Paths {
			t.Run(pattern, func(t *testing.T) {
				method, route, _ := strings.Cut(paths.Replace(pattern), " ")
				if group.V1Role == "bootstrap" {
					checkFault(t, f.want(401, method, strings.TrimPrefix(route, "/v1"), "", "",
						map[string]string{"admin_token": "invalid"}), "unauthenticated")
					return
				}
				anonymous, err := f.exchangeAt(method, route, "", "", nil, func(r *http.Request) {
					r.Header.Del("X-Test-Host-Session")
				})
				if err != nil || anonymous.code != 401 {
					t.Fatalf("anonymous got %d %s (%v)", anonymous.code, anonymous.body, err)
				}
				checkFault(t, anonymous, "unauthenticated")
				for _, role := range adminRoles {
					result, err := f.exchangeAt(method, route, "", "", nil, func(r *http.Request) {
						r.Header.Set("X-Test-Admin-Role", string(role))
					})
					if err != nil {
						t.Fatal(err)
					}
					if slices.Contains(group.Roles, role) {
						if result.code == 401 || result.code == 403 || result.code >= 500 {
							t.Errorf("%s denied by route %d %s", role, result.code, result.body)
						}
					} else {
						if result.code != 403 {
							t.Errorf("%s got %d %s, want forbidden", role, result.code, result.body)
						}
					}
				}
			})
		}
	}
}

// The E3 export handler will use this gate and scope filter before applying its cursor.
// This fixture exercises the production authorization and SQL predicate at HTTP boundaries.
func mountExportAuthorizationFixture(g *Gateway) {
	g.route("GET /v1/admin/_fixture/audit/export", adminAuditExport, "", func(op *operation) (reply, error) {
		scope, err := op.queryScope()
		if err != nil {
			return reply{}, err
		}
		args := []any{scope.ProjectID, scope.WorkspaceID}
		allowed := op.scopeFilter("e.project_id", "e.workspace_id", &args)
		var count int
		err = op.row(`SELECT count(*) FROM gateway_audit e WHERE ($1='' OR e.project_id=$1)
			AND ($2='' OR e.workspace_id=$2) AND `+allowed, args...).Scan(&count)
		return respond(200, map[string]int{"count": count}), err
	})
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
		f.want(200, "GET", "/admin/projects", token, "", nil)
	}
	checkFault(t, f.want(401, "GET", "/admin/projects", emergency, "", nil), "unauthenticated")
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
	checkFault(t, f.want(401, "GET", "/admin/projects", testAdmin, "", nil), "unauthenticated")
	f.want(200, "GET", "/admin/projects", extra, "", nil)
	f.want(204, "DELETE", path+"/"+emergencyID, extra, "", nil)
	enterpriseRequest(t, client, "GET", sessionURL, nil, 401)
	if _, err := g.db.Exec("UPDATE gateway_bootstrap_credentials SET expires_at=clock_timestamp() WHERE token_hash=$1", tokenHash(extra)); err != nil {
		t.Fatal(err)
	}
	checkFault(t, f.want(401, "GET", "/admin/projects", extra, "", nil), "unauthenticated")
}

func TestPostgresEnterpriseEmbeddedScope(t *testing.T) {
	f := postgresFixture(t)
	p := basicPolicy("qa", "staging")
	f.project("alpha", p, p)
	f.project("beta", p, p)
	var revoked atomic.Bool
	g := openEnterprise(t, f.config, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		if r.Header.Get("X-Test-Admin-Role") != "actor" {
			return AdminIdentity{}, nil
		}
		identity := AdminIdentity{Actor: Actor{Kind: "human", ID: "host-actor"}, Grants: []Grant{
			{Role: RoleOperator, Scope: Scope{"beta", "qa"}},
		}}
		if !revoked.Load() {
			identity.Grants = append(identity.Grants, Grant{Role: RoleProjectAdmin, Scope: Scope{"alpha", "qa"}})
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
	body := map[string]any{"name": "Scoped QA", "enabled": true}
	request(200, "PUT", "/admin/projects/alpha/workspaces/qa", body)
	request(404, "PUT", "/admin/projects/alpha/workspaces/staging", body)
	request(404, "PUT", "/admin/projects/beta/workspaces/qa", body)
	request(404, "GET", "/admin/projects/alpha/keys", nil)
	request(404, "GET", "/admin/projects/alpha", nil)
	request(200, "GET", "/admin/projects/beta/workspaces?view=menu", nil)
	revoked.Store(true)
	request(403, "PUT", "/admin/projects/alpha/workspaces/qa", body)
	request(200, "GET", "/admin/projects/beta/workspaces", nil)
}

func TestPostgresEnterpriseLegacyUpgrade(t *testing.T) {
	f := newPostgresFixture(t)
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(`CREATE TABLE gateway_schema_migrations
		(version integer PRIMARY KEY, applied_at timestamptz NOT NULL DEFAULT now())`); err != nil {
		t.Fatal(err)
	}
	apply := func(version int) {
		t.Helper()
		body, err := migrations.ReadFile(fmt.Sprintf("migrations/%03d.sql", version))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(string(body)); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO gateway_schema_migrations(version) VALUES ($1)", version); err != nil {
			t.Fatal(err)
		}
	}
	for version := 1; version <= 8; version++ {
		apply(version)
	}
	oldSession, oldKey, oldNode := "gw_session_legacy", "gw_project_legacy", "gw_node_legacy"
	statements := []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO gateway_projects(id,name,background,policy_version,limits,policy)
			VALUES ('alpha','Legacy','',1,'{"workspace_ids":["qa"]}','{"workspace_ids":["qa"]}')`, nil},
		{`INSERT INTO gateway_workspaces(project_id,id,name,enabled) VALUES ('alpha','qa','QA',true)`, nil},
		{`INSERT INTO gateway_keys(id,project_id,name,role,workspace_ids,token_hash,created_at)
			VALUES ('old-key','alpha','Legacy','project','{qa}',$1,clock_timestamp())`, []any{tokenHash(oldKey)}},
		{`INSERT INTO gateway_nodes(id,name,kind,mode,pool_id,capacity,project_ids,token_hash,model_route)
			VALUES ('legacy-node','Legacy','worker','self_managed','shared',1,'{alpha}',$1,'none')`, []any{tokenHash(oldNode)}},
		{`INSERT INTO gateway_sessions(token_hash,bootstrap_hash,expires_at)
			VALUES ($1,$2,clock_timestamp()+interval '1 hour')`, []any{tokenHash(oldSession), tokenHash(testAdmin)}},
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement.sql, statement.args...); err != nil {
			t.Fatal(err)
		}
	}
	apply(9)
	var previousExpiry *time.Time
	if err := db.QueryRow(`SELECT expires_at FROM gateway_keys WHERE id='old-key'`).Scan(&previousExpiry); err != nil || previousExpiry != nil {
		t.Fatal("legacy Project Key should have no expiry before 048")
	}
	const expiryDays = 37
	dsn, err := url.Parse(f.config.DatabaseURL)
	if err != nil {
		t.Fatal("could not parse the upgrade fixture URL")
	}
	params := dsn.Query()
	params.Set("gateway.legacy_expiry_backfill_days", fmt.Sprint(expiryDays))
	dsn.RawQuery = params.Encode()
	f.config.DatabaseURL = dsn.String()
	f.base = f.start()
	f.want(200, "GET", "/admin/projects", testAdmin, "", nil)
	f.want(200, "GET", "/agents?workspace_id=qa", oldKey, "alice", nil)
	f.want(200, "POST", "/nodes/legacy-node/register", oldNode, "", map[string]any{})
	f.want(200, "POST", "/nodes/legacy-node/heartbeat", oldNode, "", nil)
	resp, err := f.exchange("GET", "/admin/session", "", "", nil, func(r *http.Request) {
		r.AddCookie(&http.Cookie{Name: adminCookie, Value: oldSession})
	})
	if err != nil || resp.code != 200 {
		t.Fatalf("legacy cookie: %d %s %v", resp.code, resp.body, err)
	}
	keys := unpack[map[string][]ProjectKey](t, f.want(200, "GET", "/admin/projects/alpha/keys", testAdmin, "", nil))["keys"]
	nodes := unpack[map[string][]NodeCredential](t, f.want(200, "GET", "/admin/nodes/legacy-node/credentials", testAdmin, "", nil))["credentials"]
	var migratedAt time.Time
	if err := db.QueryRow(`SELECT applied_at FROM gateway_schema_migrations WHERE version=48`).Scan(&migratedAt); err != nil {
		t.Fatal("could not read when migration 048 was applied")
	}
	if len(keys) != 1 || keys[0].Purpose != "consumer" || keys[0].ExpiresAt == nil || keys[0].LastUsedAt == nil ||
		!keys[0].ExpiresAt.Equal(migratedAt.Add(expiryDays*24*time.Hour)) {
		t.Fatalf("legacy key metadata: %+v", keys)
	}
	audit := unpack[struct{ Events []AuditEvent }](t, f.want(200, "GET", "/admin/audit?project_id=alpha", testAdmin, "", nil))
	var backfilled int
	for _, event := range audit.Events {
		if event.CredentialID == keys[0].ID && event.ReasonCode == "expiry_backfilled" && event.At.Equal(migratedAt) {
			backfilled++
		}
	}
	if backfilled != 1 {
		t.Fatal("legacy Project Key should have one expiry_backfilled audit event")
	}
	if len(nodes) != 1 || nodes[0].Purpose != "node" || nodes[0].ExpiresAt != nil || nodes[0].LastUsedAt == nil {
		t.Fatalf("legacy credential metadata: %+v", nodes)
	}
	// The old writer still uses gateway_nodes.token_hash after 009 has already run.
	const lateToken = "gw_node_legacy_late"
	if _, err := db.Exec(`INSERT INTO gateway_nodes
		(id,name,kind,mode,pool_id,capacity,project_ids,token_hash,enabled,model_route,workspace_ids)
		VALUES ('legacy-late','Legacy','worker','self_managed','shared',1,'{alpha}',$1,true,'none','{}')`,
		tokenHash(lateToken)); err != nil {
		t.Fatal(err)
	}
	latePath := "/admin/nodes/legacy-late/credentials"
	late := unpack[map[string][]NodeCredential](t, f.want(200, "GET", latePath, testAdmin, "", nil))["credentials"]
	if len(late) != 1 || late[0].ExpiresAt != nil || late[0].LastUsedAt != nil {
		t.Fatalf("legacy post-migration write did not track the credential: %+v", late)
	}
	f.want(200, "POST", "/nodes/legacy-late/register", lateToken, "", map[string]any{})
	f.want(200, "POST", "/nodes/legacy-late/heartbeat", lateToken, "", nil)
	if _, err := db.Exec("UPDATE gateway_node_credentials SET expires_at=clock_timestamp() WHERE id=$1", late[0].ID); err != nil {
		t.Fatal(err)
	}
	f.want(204, "DELETE", "/admin/nodes/legacy-node/credentials/"+nodes[0].ID, testAdmin, "", nil)
	for nodeID, token := range map[string]string{"legacy-node": oldNode, "legacy-late": lateToken} {
		var originalHash []byte
		if err := db.QueryRow("SELECT token_hash FROM gateway_nodes WHERE id=$1", nodeID).Scan(&originalHash); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(originalHash, tokenHash(token)) {
			t.Fatalf("legacy %s hash changed, so this test cannot detect fallback", nodeID)
		}
		checkFault(t, f.want(401, "POST", "/nodes/"+nodeID+"/heartbeat", token, "", nil), "unauthenticated")
	}
}

func TestPostgresEnterpriseMachineCredentials(t *testing.T) {
	f := postgresFixture(t)
	p := basicPolicy("qa")
	f.project("alpha", p, p)
	f.project("beta", p, p)
	oldKey := f.key("alpha", RoleProject, "qa")
	keyPath := "/admin/projects/alpha/keys/" + oldKey.Key.ID
	f.backfillKeyForRotation(keyPath)
	newKey := unpack[issuedKey](t, f.want(201, "POST", keyPath+"/rotate", testAdmin, "",
		map[string]any{"expires_at": time.Now().Add(time.Hour)}))
	for _, key := range []issuedKey{oldKey, newKey} {
		if key.Key.Purpose != "consumer" || key.Key.ExpiresAt == nil || !slices.Equal(key.Key.WorkspaceIDs, []string{"qa"}) {
			t.Fatalf("invalid issued key: %+v", key.Key)
		}
		f.want(200, "GET", "/agents?workspace_id=qa", key.Token, "alice", nil)
	}
	f.want(204, "DELETE", keyPath, testAdmin, "", nil)
	checkFault(t, f.want(401, "GET", "/agents?workspace_id=qa", oldKey.Token, "alice", nil), "unauthenticated")
	f.want(200, "GET", "/agents?workspace_id=qa", newKey.Token, "alice", nil)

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
		f.want(200, "POST", "/nodes/node-one/heartbeat", token, "", nil)
		checkFault(t, f.want(404, "POST", "/nodes/node-two/heartbeat", token, "", nil), "not_found")
	}
	checkFault(t, f.want(404, "DELETE", "/admin/nodes/node-two/credentials/"+items[0].ID, testAdmin, "", nil), "not_found")
	f.want(204, "DELETE", oldPath, testAdmin, "", nil)
	checkFault(t, f.want(401, "POST", "/nodes/node-one/heartbeat", oldNode, "", nil), "unauthenticated")
	f.want(200, "POST", "/nodes/node-one/heartbeat", newNode.Token, "", nil)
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
	checkFault(t, f.want(401, "GET", "/agents?workspace_id=qa", newKey.Token, "alice", nil), "unauthenticated")
	checkFault(t, f.want(401, "POST", "/nodes/node-one/heartbeat", newNode.Token, "", nil), "unauthenticated")
}

func TestPostgresEnterpriseNodeRotationInFlight(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = 10*time.Second, 30*time.Second
	f.base = f.start()
	policy := basicPolicy("qa")
	policy.ModelRequestBudget = 1
	f.project("alpha", policy, policy)
	called, release := make(chan struct{}, 1), make(chan struct{}, 1)
	var invocations atomic.Int64
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	f.want(200, "PUT", "/admin/projects/alpha/models/assist", testAdmin, "", map[string]any{
		"name": "Assist", "endpoint": provider.URL, "model": "fixture", "enabled": true, "credential": "fixture",
	})
	f.addAgent(testAgent, "work", routeGateway, 1, "records.read")
	f.assignAgent("alpha", "qa", testAgent)
	token := f.node("model-node", "managed", "alpha")
	f.submit(f.key("alpha", RoleProject, "qa").Token, taskInput("node-rotate-in-flight"))
	attempt := f.claim(200, "model-node", token, "rotation-claim")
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

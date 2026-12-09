package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"testing"
	"time"
)

const keyRequestBase = "/v1/admin/projects/alpha/key-requests"
const keyRequestList = "/v1/admin/key-requests"

func ga8Gateway(t *testing.T, heartbeat time.Duration) (fixture, *Gateway, *eventTestClock) {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval = heartbeat
	f.config.LeaseTTL = 3 * heartbeat
	clock := newEventTestClock()
	f, app := startConsumerLineageFixture(f, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		id := r.Header.Get("X-Fixture-Actor")
		var grant Grant
		switch id {
		case "requester":
			grant = Grant{Role: RoleProjectAdmin, Scope: Scope{ProjectID: "alpha"}}
		case "approver":
			grant.Role = RolePlatformAdmin
		case "scoped":
			grant = Grant{Role: RolePlatformAdmin, Scope: Scope{ProjectID: "alpha", WorkspaceID: "qa"}}
		case "other":
			grant = Grant{Role: RolePlatformAdmin, Scope: Scope{ProjectID: "beta"}}
		case "audit":
			grant.Role = RoleAuditor
		default:
			return AdminIdentity{}, nil
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Grants: []Grant{grant}}, nil
	}}, clock.now)
	policy := basicPolicy("qa", "ops")
	f.project("alpha", policy, policy)
	f.project("beta", policy, policy)
	return f, app, clock
}

func keyRequestFixture(t *testing.T) []keyRequest {
	t.Helper()
	var frozen struct {
		Requests []keyRequest `json:"key_requests"`
	}
	raw, err := os.ReadFile("../../contracts/fixtures/consumer-governance/http.json")
	if err != nil || json.Unmarshal(raw, &frozen) != nil || len(frozen.Requests) != 5 {
		t.Fatal("read KeyRequest fixture")
	}
	return frozen.Requests
}

func requestBody(example keyRequest, workspaces ...string) map[string]any {
	return map[string]any{"name": example.Name, "workspace_ids": workspaces,
		"owner_actor_id": example.OwnerActorID, "owning_team": example.OwningTeam, "description": example.Description}
}

func checkKeyRequestFixture(t *testing.T, response *httptest.ResponseRecorder, expected keyRequest) keyRequest {
	t.Helper()
	// Compare the entire wire shape, including null fields and the absence of credentials.
	var got map[string]any
	if json.Unmarshal(response.Body.Bytes(), &got) != nil {
		t.Fatal("decode request metadata")
	}
	key := governanceResult[keyRequest](t, response)
	expected.ID, expected.ProjectID, expected.WorkspaceIDs = key.ID, key.ProjectID, key.WorkspaceIDs
	expected.RequestedBy, expected.DecidedBy = key.RequestedBy, key.DecidedBy
	expected.KeyID, expected.ReplacesLineage = key.KeyID, key.ReplacesLineage
	wire, err := json.Marshal(expected)
	var want map[string]any
	if err != nil || json.Unmarshal(wire, &want) != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%s response did not match the frozen KeyRequest shape", expected.Status)
	}
	return key
}

func TestPostgresKeyRequestsGA8(t *testing.T) {
	_, app, clock := ga8Gateway(t, time.Hour)
	examples := keyRequestFixture(t)
	errors := governanceLineageFixture(t)
	const keys = "/v1/admin/projects/alpha/keys"
	body := requestBody(examples[0], "qa")
	body["environment"] = keyEnvironmentProd
	governanceFault(t, governanceRequest(t, app, 403, "requester", http.MethodPost, keys, body), "approval_required")
	body["environment"] = keyEnvironmentNonProd
	nonProd := governanceResult[issuedKey](t, governanceRequest(t, app, 201, "requester", http.MethodPost, keys, body))
	if nonProd.Token == "" || nonProd.Key.ExpiresAt == nil || !nonProd.Key.ExpiresAt.Equal(clock.now().AddDate(0, 0, 30)) {
		t.Fatal("non-production key did not use its default lifetime")
	}
	delete(body, "environment")
	body["workspace_ids"] = []string{"ops", "qa"}
	body["replaces_lineage_id"] = nonProd.Key.LineageID
	governanceFault(t, governanceRequest(t, app, 404, "scoped", http.MethodPost, keyRequestBase, body), "not_found")
	governanceFault(t, governanceRequest(t, app, 404, "approver", http.MethodPost,
		"/v1/admin/projects/beta/key-requests", body), "not_found")
	pending := checkKeyRequestFixture(t, governanceRequest(t, app, 201, "requester", http.MethodPost, keyRequestBase, body), examples[0])
	if pending.ID == "" || pending.RequestedBy != "requester" || pending.KeyID != nil || pending.ReplacesLineage == nil ||
		*pending.ReplacesLineage != nonProd.Key.LineageID || !slices.Equal(pending.WorkspaceIDs, []string{"ops", "qa"}) {
		t.Fatal("pending request lost its applicant, scope or predecessor")
	}
	path := keyRequestBase + "/" + pending.ID
	fault := func(example, actor, suffix string, body any) {
		t.Helper()
		frozen := errors[example]
		out := governanceRequest(t, app, frozen.Status, actor, http.MethodPost, path+suffix, body)
		got := governanceResult[struct{ Error apiError }](t, out).Error
		if got.Code != frozen.Error.Code || got.Message != frozen.Error.Message {
			t.Fatalf("%s did not match the frozen error", example)
		}
	}
	fault("self-approval", "requester", "/approve", nil)
	fault("self-rejection", "requester", "/reject", map[string]string{"reason": "Out of scope"})
	governanceFault(t, governanceRequest(t, app, 409, "requester", http.MethodPost, path+"/issue", nil), "invalid_state")
	governanceFault(t, governanceRequest(t, app, 403, "audit", http.MethodPost, path+"/approve", nil), "forbidden")
	governanceFault(t, governanceRequest(t, app, 404, "scoped", http.MethodPost, path+"/approve", nil), "not_found")
	governanceFault(t, governanceRequest(t, app, 404, "approver", http.MethodPost,
		"/v1/admin/projects/beta/key-requests/"+pending.ID+"/approve", nil), "not_found")
	filtered := keyRequestList + "?project_id=alpha&workspace_id=qa&status=pending"
	if got := governanceResult[struct{ Requests []keyRequest }](t,
		governanceRequest(t, app, 200, "scoped", http.MethodGet, filtered, nil)).Requests; len(got) != 0 {
		t.Fatal("partially authorized applicant request appeared in reviewing queue")
	}
	if got := governanceResult[struct{ Requests []keyRequest }](t,
		governanceRequest(t, app, 200, "requester", http.MethodGet, filtered, nil)).Requests; len(got) != 1 || got[0].ID != pending.ID {
		t.Fatal("applicant cannot see the request in the filtered list")
	}
	governanceFault(t, governanceRequest(t, app, 404, "other", http.MethodGet, filtered, nil), "not_found")
	governanceFault(t, governanceRequest(t, app, 400, "approver", http.MethodGet, keyRequestList+"?workspace_id=qa", nil), "invalid_request")
	governanceFault(t, governanceRequest(t, app, 400, "approver", http.MethodGet, keyRequestList+"?status=unknown", nil), "invalid_request")

	clock.advance(2 * 24 * time.Hour)
	approved := checkKeyRequestFixture(t, governanceRequest(t, app, 200, "approver", http.MethodPost, path+"/approve", nil), examples[1])
	if approved.DecidedBy == nil || *approved.DecidedBy != "approver" || approved.KeyID != nil {
		t.Fatal("approval did not identify the reviewer or minted a Key early")
	}
	fault("not-requester", "approver", "/issue", nil)
	governanceFault(t, governanceRequest(t, app, 409, "approver", http.MethodPost, path+"/approve", nil), "invalid_state")

	claims := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() {
			req := httptest.NewRequest(http.MethodPost, path+"/issue", nil)
			req.Header.Set("X-Fixture-Actor", "requester")
			out := httptest.NewRecorder()
			app.ServeHTTP(out, req)
			claims <- out
		}()
	}
	var issued issuedKey
	var statuses []int
	for range 2 {
		out := <-claims
		statuses = append(statuses, out.Code)
		if out.Code == 201 {
			issued = governanceResult[issuedKey](t, out)
			if out.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("claim response can be cached")
			}
		}
	}
	slices.Sort(statuses)
	if !slices.Equal(statuses, []int{201, 409}) || !validProjectKeyV2(issued.Token) || issued.Key.ID == nonProd.Key.ID ||
		issued.Key.LineageID != issued.Key.ID || issued.Key.SupersedesKeyID != nil || issued.Key.Environment == nil ||
		*issued.Key.Environment != keyEnvironmentProd || !slices.Equal(issued.Key.WorkspaceIDs, pending.WorkspaceIDs) || !issued.Key.MetadataComplete {
		t.Fatal("concurrent claim did not issue exactly one fully scoped Key in a new lineage")
	}
	fault("duplicate-issue", "requester", "/issue", nil)
	listed := governanceRequest(t, app, 200, "requester", http.MethodGet, keyRequestList+"?status=issued", nil)
	rolled := governanceKeyResult(t, governanceRequest(t, app, 201, "requester", http.MethodPost, keys+"/"+issued.Key.ID+"/rotate", nil))
	if rolled.LineageID != issued.Key.LineageID || rolled.SupersedesKeyID == nil || *rolled.SupersedesKeyID != issued.Key.ID ||
		!slices.Equal(rolled.WorkspaceIDs, issued.Key.WorkspaceIDs) || !reflect.DeepEqual(rolled.keyMetadata, issued.Key.keyMetadata) {
		t.Fatal("rotation changed the approved Key scope or lineage")
	}
	var stored []byte
	if err := app.db.QueryRow(`SELECT json_build_array((SELECT json_agg(r) FROM gateway_key_requests r),
		(SELECT json_agg(k) FROM gateway_keys k), (SELECT json_agg(a) FROM gateway_audit a),
		(SELECT json_agg(convert_from(body,'UTF8')::jsonb) FROM gateway_event_outbox))`).Scan(&stored); err != nil {
		t.Fatal("read credential sinks")
	}
	if bytes.Contains(stored, []byte(issued.Token)) || bytes.Contains(listed.Body.Bytes(), []byte(issued.Token)) ||
		bytes.Contains(listed.Body.Bytes(), []byte(`"token"`)) {
		t.Fatal("claim credential appeared in a metadata response or database record")
	}
	var legacyRevoked bool
	if err := app.db.QueryRow(`SELECT revoked_at IS NOT NULL FROM gateway_keys WHERE id=$1`, nonProd.Key.ID).Scan(&legacyRevoked); err != nil || legacyRevoked {
		t.Fatal("request replaced the existing credential in place")
	}
	var audited int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE outcome='ok' AND request_id=$1 AND
		action IN ('key.request.submit','key.request.approve','key.request.issue')`, pending.ID).Scan(&audited); err != nil || audited != 3 {
		t.Fatal("request lifecycle did not retain the corresponding audit trail")
	}
}

func TestPostgresKeyRequestProjectAdminCredential(t *testing.T) {
	f, app, _ := ga8Gateway(t, time.Hour)
	errors := governanceLineageFixture(t)
	post := func(want int, credential, path string, body any) wireResponse {
		t.Helper()
		out, err := f.exchangeAt(http.MethodPost, path, credential, "", body)
		if err != nil || out.code != want {
			t.Fatalf("POST %s returned %d, want %d", path, out.code, want)
		}
		return out
	}
	fault := func(example, credential, path string) {
		t.Helper()
		want := errors[example]
		out := post(want.Status, credential, path, nil)
		got := unpack[struct{ Error apiError }](t, out).Error
		if got.Code != want.Error.Code || got.Message != want.Error.Message {
			t.Fatalf("%s did not match the frozen error", example)
		}
	}
	const keys = "/v1/admin/projects/alpha/keys"
	issueAdmin := func(name string) issuedKey {
		t.Helper()
		return unpack[issuedKey](t, post(201, testAdmin, keys, map[string]any{"name": name, "role": RoleProjectAdmin}))
	}
	applicant, peer := issueAdmin("Applicant"), issueAdmin("Peer")
	pending := unpack[keyRequest](t, post(201, applicant.Token, keyRequestBase, requestBody(keyRequestFixture(t)[0], "qa")))
	if pending.RequestedBy != applicant.Key.ID || pending.Status != keyRequestPending {
		t.Fatal("the request was not assigned to the submitting Project admin Key")
	}
	path := keyRequestBase + "/" + pending.ID
	fault("self-approval", applicant.Token, path+"/approve")
	governanceRequest(t, app, 200, "approver", http.MethodPost, path+"/approve", nil)
	fault("other-project-admin-credential", peer.Token, path+"/issue")

	authority := keys + "/" + applicant.Key.ID
	reason := map[string]string{"reason": "Validate requester credential state"}
	governanceRequest(t, app, 200, "approver", http.MethodPost, authority+"/suspend", reason)
	if got := unpack[struct{ Error apiError }](t, post(401, applicant.Token, path+"/issue", nil)).Error.Code; got != "credential_suspended" {
		t.Fatal("a suspended Project admin credential could attempt to claim")
	}
	governanceRequest(t, app, 200, "approver", http.MethodPost, authority+"/resume", reason)

	issued := unpack[issuedKey](t, post(201, applicant.Token, path+"/issue", nil))
	if !validProjectKeyV2(issued.Token) || issued.Key.Role != RoleProject || issued.Key.Environment == nil ||
		*issued.Key.Environment != keyEnvironmentProd || !slices.Equal(issued.Key.WorkspaceIDs, []string{"qa"}) {
		t.Fatal("the Project admin applicant did not receive a Key with the approved scope")
	}
	fault("duplicate-issue", applicant.Token, path+"/issue")
}

func TestPostgresKeyRequestsArchivedProject(t *testing.T) {
	_, app, _ := ga8Gateway(t, time.Hour)
	body := requestBody(keyRequestFixture(t)[0], "qa")
	create := func() keyRequest {
		return governanceResult[keyRequest](t, governanceRequest(t, app, 201, "requester", http.MethodPost, keyRequestBase, body))
	}
	pending, toApprove := create(), create()
	approved := governanceResult[keyRequest](t, governanceRequest(t, app, 200, "approver", http.MethodPost,
		keyRequestBase+"/"+toApprove.ID+"/approve", nil))
	governanceRequest(t, app, 200, "approver", http.MethodPut, "/v1/admin/projects/alpha/status",
		map[string]string{"status": "archived", "reason": "Project retired"})

	for _, decision := range []struct {
		action string
		body   any
	}{
		{action: "approve"},
		{action: "reject", body: map[string]string{"reason": "Review complete"}},
	} {
		governanceFault(t, governanceRequest(t, app, 403, "approver", http.MethodPost,
			keyRequestBase+"/"+pending.ID+"/"+decision.action, decision.body), "forbidden")
	}
	governanceFault(t, governanceRequest(t, app, 403, "requester", http.MethodPost,
		keyRequestBase+"/"+approved.ID+"/issue", nil), "forbidden")
	governanceFault(t, governanceRequest(t, app, 403, "requester", http.MethodPost, keyRequestBase, body), "forbidden")

	result := governanceResult[struct{ Requests []keyRequest }](t, governanceRequest(t, app, 200, "requester",
		http.MethodGet, keyRequestList+"?project_id=alpha", nil))
	if len(result.Requests) != 2 || !slices.ContainsFunc(result.Requests, func(r keyRequest) bool {
		return r.ID == pending.ID && r.Status == keyRequestPending
	}) || !slices.ContainsFunc(result.Requests, func(r keyRequest) bool {
		return r.ID == approved.ID && r.Status == keyRequestApproved && r.KeyID == nil
	}) {
		t.Fatal("archived Project did not keep its existing requests read-only")
	}
}

func TestPostgresKeyRequestExpiryAndMigration055(t *testing.T) {
	_, app, clock := ga8Gateway(t, time.Second)
	examples := keyRequestFixture(t)
	create := func() keyRequest {
		return governanceResult[keyRequest](t, governanceRequest(t, app, 201, "requester", http.MethodPost,
			keyRequestBase, requestBody(examples[0], "qa")))
	}
	pending, toApprove, toReject := create(), create(), create()
	clock.advance(2 * 24 * time.Hour)
	approved := checkKeyRequestFixture(t, governanceRequest(t, app, 200, "approver", http.MethodPost,
		keyRequestBase+"/"+toApprove.ID+"/approve", nil), examples[1])
	rejected := checkKeyRequestFixture(t, governanceRequest(t, app, 200, "approver", http.MethodPost,
		keyRequestBase+"/"+toReject.ID+"/reject", map[string]string{"reason": *examples[2].Reason}), examples[2])
	governanceFault(t, governanceRequest(t, app, 409, "requester", http.MethodPost,
		keyRequestBase+"/"+rejected.ID+"/issue", nil), "invalid_state")

	clock.advance(5 * 24 * time.Hour)
	assertKeyRequestExpiryEvent(t, app, pending.ID)
	governanceFault(t, governanceRequest(t, app, 409, "approver", http.MethodPost,
		keyRequestBase+"/"+pending.ID+"/approve", nil), "invalid_state")
	approvedList := governanceResult[struct{ Requests []keyRequest }](t, governanceRequest(t, app, 200, "requester", http.MethodGet,
		keyRequestList+"?status=approved", nil))
	if len(approvedList.Requests) != 1 || approvedList.Requests[0].ID != approved.ID {
		t.Fatal("approval did not start a separate claim window")
	}

	clock.advance(2 * 24 * time.Hour)
	assertKeyRequestExpiryEvent(t, app, approved.ID)
	governanceFault(t, governanceRequest(t, app, 409, "requester", http.MethodPost,
		keyRequestBase+"/"+approved.ID+"/issue", nil), "invalid_state")
	list := func() []keyRequest {
		return governanceResult[struct{ Requests []keyRequest }](t, governanceRequest(t, app, 200, "requester", http.MethodGet, keyRequestList, nil)).Requests
	}
	before := list()
	if len(before) != 3 {
		t.Fatal("expected one rejection and two expired requests")
	}
	for _, r := range before {
		switch r.ID {
		case pending.ID:
			if r.Status != keyRequestExpired || r.DecidedBy != nil || !r.RequestExpiresAt.Equal(examples[3].RequestExpiresAt) {
				t.Fatal("pending expiration did not match the frozen state")
			}
		case approved.ID:
			if r.Status != keyRequestExpired || r.DecidedBy == nil || r.RequestExpiresAt != approved.RequestExpiresAt {
				t.Fatal("expiration erased the approval or changed the claim deadline")
			}
		case rejected.ID:
			if r.Status != keyRequestRejected {
				t.Fatal("rejected request was expired")
			}
		}
	}
	migration, err := migrations.ReadFile("migrations/055.sql")
	if err != nil {
		t.Fatal("read migration 055")
	}
	for range 2 {
		if _, err := app.db.Exec(string(migration)); err != nil {
			t.Fatal("replay migration 055")
		}
	}
	if !reflect.DeepEqual(before, list()) {
		t.Fatal("migration replay changed existing requests")
	}
	var expiredEvents int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_event_outbox WHERE event_type='key.request_decided'
		AND convert_from(body,'UTF8')::jsonb#>>'{data,status}'='expired'`).Scan(&expiredEvents); err != nil || expiredEvents != 2 {
		t.Fatal("request expiry re-emitted or dropped an event")
	}
}

func assertKeyRequestExpiryEvent(t *testing.T, app *Gateway, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		var found bool
		err := app.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM gateway_event_outbox WHERE event_type='key.request_decided'
			AND convert_from(body,'UTF8')::jsonb->'data'=jsonb_build_object('request_id',$1::text,'status','expired'))`, id).Scan(&found)
		if err != nil {
			t.Fatal("check request expiry outbox")
		}
		if found {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatal("background sweep did not emit the expiry event without an HTTP read")
}

func TestPostgresKeyRequestWorkbenchApprovals(t *testing.T) {
	f := newPostgresFixture(t)
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	t.Cleanup(server.Close)
	origin := "http://" + server.Listener.Addr().String()
	idp := newEnterpriseOIDCProvider(t, origin+oidcCallbackPath)
	app := openEnterprise(t, f.config, AdminConfig{OIDC: &OIDCConfig{
		Issuer: idp.issuer.String(), ClientID: testOIDCClient, ClientSecret: testOIDCSecret, RedirectURL: idp.callback,
	}})
	mux.Handle("/v1/", app)
	server.Start()
	f.base = origin
	policy := basicPolicy("qa", "ops")
	f.project("alpha", policy, policy)
	if _, err := app.db.Exec(`INSERT INTO gateway_workbench_workspaces (id) VALUES ('ga8-qa'),('ga8-ops');
		INSERT INTO gateway_workbench_projects (id,workspace_id) VALUES ('ga8-qa-project','ga8-qa'),('ga8-ops-project','ga8-ops');
		INSERT INTO gateway_workbench_scope_mappings (legacy_project_id,legacy_workspace_id,project_id,workspace_id,source,confirmed_by) VALUES
			('alpha','qa','ga8-qa-project','ga8-qa','fixture','validation'),
			('alpha','ops','ga8-ops-project','ga8-ops','fixture','validation');`); err != nil {
		t.Fatal("prepare GA8 scope mappings")
	}
	assign := func(workspace string) {
		t.Helper()
		f.want(201, http.MethodPut, "/admin/workbench/role-assignments/"+workspace, testAdmin, "", map[string]any{
			"role": workbenchWorkspaceAdmin, "scope": workbenchScope{WorkspaceID: workspace}, "group_id": "reviewers", "reason": "GA8 fixture",
		})
	}
	assign("ga8-qa")
	idp.workbenchIdentity("reviewer", []string{"reviewers"})
	reviewer := enterpriseBrowserClient(t)
	enterpriseRequest(t, reviewer, http.MethodGet, beginTestOIDC(t, reviewer, origin), nil, 303)
	sample := keyRequestFixture(t)[0]
	global := f.want(201, http.MethodPost, "/admin/projects/alpha/key-requests", testAdmin, "", requestBody(sample, "qa", "ops"))
	multi := unpack[keyRequest](t, global).ID
	_, own := enterpriseRequest(t, reviewer, http.MethodPost, origin+keyRequestBase, requestBody(sample, "qa"), 201)
	_, self := enterpriseRequest(t, reviewer, http.MethodPost, origin+keyRequestBase+"/"+unpack[keyRequest](t, own).ID+"/reject",
		map[string]string{"reason": "Review needed"}, 403)
	checkFault(t, self, "self_approval_forbidden")
	_, scoped := enterpriseRequest(t, reviewer, http.MethodPost, origin+keyRequestBase+"/"+multi+"/approve", nil, 404)
	checkFault(t, scoped, "not_found")
	assign("ga8-ops")
	_, approved := enterpriseRequest(t, reviewer, http.MethodPost, origin+keyRequestBase+"/"+multi+"/approve",
		map[string]string{"note": "Scope reviewed"}, 200)
	if got := unpack[keyRequest](t, approved); got.Status != keyRequestApproved || got.Reason == nil || *got.Reason != "Scope reviewed" {
		t.Fatal("workspace admin could not decide a request covered by their grants")
	}
}

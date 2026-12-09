package gateway

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func releaseTestAdmin(grants map[string][]RoleAssignment) AdminConfig {
	return AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		id := r.Header.Get("X-Test-Release-Actor")
		if roles := grants[id]; roles != nil {
			return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Assignments: roles}, nil
		}
		return AdminIdentity{}, nil
	}}
}

func (f fixture) withReleaseAdmin(admin AdminConfig) fixture {
	f.t.Helper()
	server := httptest.NewServer(openEnterprise(f.t, f.config, admin).Handler())
	f.t.Cleanup(server.Close)
	f.base = server.URL
	return f
}

func releaseTestActor(id string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set("X-Test-Release-Actor", id) }
}

func (f fixture) releaseWant(code int, method, path, actor string, body any) wireResponse {
	f.t.Helper()
	out, err := f.exchange(method, path, "", "", body, releaseTestActor(actor))
	if err != nil || out.code != code {
		f.t.Fatalf("%s %s as %s got %d %s (%v), want %d", method, path, actor, out.code, out.body, err, code)
	}
	return out
}

func (f fixture) releaseDB() *sql.DB {
	f.t.Helper()
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = db.Close() })
	return db
}

func releaseExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

func releaseExpected(version int64) map[string]int64 {
	return map[string]int64{"expected_draft_version": version}
}

func releaseBody(base int64, reason string, settings any) map[string]any {
	return map[string]any{"base_revision": base, "change_reason_code": reason, "settings": settings}
}

func releaseProjectPath(scope Scope) string {
	return "/admin/workspaces/" + scope.WorkspaceID + "/projects/" + scope.ProjectID
}

func createReleaseWorkspace(f fixture, id string) {
	f.t.Helper()
	f.want(201, "POST", "/admin/workspaces", testAdmin, "", map[string]string{"id": id, "name": id})
}

func createReleaseProject(f fixture, scope Scope, policy Policy) {
	f.t.Helper()
	f.want(201, "POST", "/admin/workspaces/"+scope.WorkspaceID+"/projects", testAdmin, "", map[string]any{
		"id": scope.ProjectID, "name": scope.ProjectID, "policy": policy, "limits": policy,
	})
}

const releaseFixtureProvider = "release-provider"

func seedReleaseProvider(t *testing.T, db *sql.DB, ref ProviderModelRef, kind, endpoint string, credential []byte, workspaces ...string) {
	t.Helper()
	mode := "inbound"
	if kind == providerManager {
		mode = "outbound"
	}
	releaseExec(t, db, `INSERT INTO gateway_providers
		(id,kind,name,endpoint,enabled,credential,connection_mode,catalog_verified,sync_status,available_until)
		VALUES ($1,$2,$1,$3,true,$4,$5,true,'succeeded',clock_timestamp()+interval '1 day')
		ON CONFLICT (id) DO NOTHING`, ref.ProviderID, kind, endpoint, credential, mode)
	route := routeGateway
	if kind == providerManager {
		route = routeNodeDirect
	}
	releaseExec(t, db, `INSERT INTO gateway_provider_models (provider_id,model_id,routes) VALUES ($1,$2,ARRAY[$3]::text[])`,
		ref.ProviderID, ref.ModelID, route)
	for _, workspace := range workspaces {
		releaseExec(t, db, `INSERT INTO gateway_provider_grants (workspace_id,provider_id,enabled)
			VALUES ($1,$2,true) ON CONFLICT DO NOTHING`, workspace, ref.ProviderID)
	}
}

func releaseFixtureAgent(id string) CompanyAgent {
	return CompanyAgent{ID: id, companyAgentConfig: companyAgentConfig{
		Name: id, Enabled: true, Capability: "work", ProviderID: releaseFixtureProvider, ModelID: "assist",
		ModelRoute: routeNodeDirect, ModelRequests: 1, Pricing: AgentPricing{Kind: "free"},
	}}
}

func seedReleaseFixtureModel(t *testing.T, db *sql.DB, workspaces ...string) {
	t.Helper()
	seedReleaseProvider(t, db, ProviderModelRef{ProviderID: releaseFixtureProvider, ModelID: "assist"},
		providerManager, "", nil, workspaces...)
}

func TestPostgresEA2WorkspaceReleaseAuthorization(t *testing.T) {
	const platform, reviewer, auditor = "release-root", "release-reviewer", "release-auditor"
	projectScope := Scope{WorkspaceID: "alpha"}
	f := newPostgresFixture(t)
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		platform: {{Role: workbenchSuperadmin}},
		reviewer: {{Role: workbenchWorkspaceAdmin, Scope: projectScope}},
		auditor:  {{Role: workbenchAudit, Scope: projectScope}},
	})
	server := httptest.NewUnstartedServer(nil)
	t.Cleanup(server.Close)
	origin := "http://" + server.Listener.Addr().String()
	provider := newEnterpriseOIDCProvider(t, origin+oidcCallbackPath)
	admin.OIDC = &OIDCConfig{
		Issuer: provider.issuer.String(), ClientID: testOIDCClient, ClientSecret: testOIDCSecret, RedirectURL: provider.callback,
	}
	app := openEnterprise(t, f.config, admin)
	seedGroupAssignments(t, app, map[string][]RoleAssignment{
		"notes-qa":   {{Role: workbenchWorkspaceAdmin, Scope: projectScope}},
		"notes-demo": {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "beta"}}},
	})
	server.Config.Handler = app.Handler()
	server.Start()
	f.base = origin
	db := f.releaseDB()

	policy := basicPolicy()
	qa := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	ops := Scope{WorkspaceID: "alpha", ProjectID: "ops"}
	betaQA := Scope{WorkspaceID: "beta", ProjectID: "qa"}
	createReleaseWorkspace(f, qa.WorkspaceID)
	createReleaseWorkspace(f, betaQA.WorkspaceID)
	for _, scope := range []Scope{qa, ops, betaQA} {
		createReleaseProject(f, scope, policy)
	}
	seedReleaseFixtureModel(t, db, qa.WorkspaceID, betaQA.WorkspaceID)
	a := releaseFixtureAgent(testAgent)
	a.Tools, a.Skills = []string{"records.read"}, []string{"review", "summarize"}
	catalog := companyAgentCatalogPath + "/" + testAgent
	alpha := releaseProjectPath(qa) + "/agents/" + testAgent
	beta := releaseProjectPath(betaQA) + "/agents/" + testAgent
	sibling := releaseProjectPath(ops) + "/agents/" + testAgent
	governance := releaseProjectPath(qa) + "/release-governance"
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
	for _, p := range []string{alpha, beta} {
		f.want(200, "PUT", p, testAdmin, "", map[string]bool{"allow_project_customization": true})
	}
	f.want(200, "PATCH", alpha, testAdmin, "", map[string]any{"skills": []string{"review"}})
	checkFault(t, f.want(403, "PUT", governance, testAdmin, "", map[string]bool{"enabled": true}), "forbidden")
	f.releaseWant(200, "PUT", governance, platform, map[string]bool{"enabled": true})
	siblingGovernance := unpack[releaseGovernance](t,
		f.releaseWant(200, "GET", releaseProjectPath(ops)+"/release-governance", platform, nil))
	if siblingGovernance.Enabled {
		t.Fatal("enabling release governance affected a sibling Project")
	}
	checkFault(t, f.want(409, "PATCH", catalog, testAdmin, "", map[string]string{"name": "Bypass"}), "invalid_state")
	checkFault(t, f.want(409, "DELETE", catalog, testAdmin, "", nil), "invalid_state")
	checkFault(t, f.want(409, "PATCH", alpha, testAdmin, "", map[string]string{"domain_instructions": "Bypass"}), "invalid_state")
	checkFault(t, f.want(409, "PUT", alpha, testAdmin, "", map[string]bool{"allow_project_customization": false}), "invalid_state")
	checkFault(t, f.want(409, "DELETE", alpha, testAdmin, "", nil), "invalid_state")
	f.want(200, "PATCH", beta, testAdmin, "", map[string]string{"domain_instructions": "beta-only"})
	if _, err := db.Exec("UPDATE gateway_company_agents SET name='direct update' WHERE id=$1", testAgent); err == nil {
		t.Fatal("a direct update bypassed Project governance")
	}

	client := enterpriseBrowserClient(t)
	callback := beginTestOIDC(t, client, f.base)
	enterpriseRequest(t, client, "GET", callback, nil, 303)
	auth := func(code int, method, path string, body any) wireResponse {
		t.Helper()
		_, out := enterpriseRequest(t, client, method, f.base+"/v1"+path, body, code)
		return out
	}
	who := unpack[adminSessionView](t, auth(200, "GET", "/admin/session", nil))
	if who.Actor.Kind != "human" || who.Actor.Role != workbenchWorkspaceAdmin || len(who.Assignments) != 2 {
		t.Fatalf("expected E1 multi-grant OIDC session: %+v", who)
	}
	auth(403, "GET", governance, nil)
	type historyPage struct {
		Revisions         []ReleaseRevision `json:"revisions"`
		GovernanceEnabled bool              `json:"governance_enabled"`
		Next              int64             `json:"next_before_revision"`
	}
	visible := unpack[historyPage](t, auth(200, "GET", alpha+"/revisions", nil))
	if !visible.GovernanceEnabled || len(visible.Revisions) != 2 || visible.Revisions[0].Revision != 2 {
		t.Fatalf("workspace-only pilot projection: %+v", visible)
	}
	undelegate := releaseAssignmentSettings{}
	checkFault(t, auth(403, "POST", alpha+"/drafts", releaseBody(2, "undelegate", undelegate)), "forbidden")
	auth(201, "POST", beta+"/drafts", releaseBody(2, "beta-draft", releaseAssignmentSettings{
		AllowProjectCustomization: true, Customization: AgentCustomization{DomainInstructions: "beta draft"},
	}))
	auth(403, "GET", catalog+"/drafts", nil)
	empty := unpack[historyPage](t, auth(200, "GET", alpha+"-missing/revisions", nil))
	if !empty.GovernanceEnabled || len(empty.Revisions) != 0 {
		t.Fatalf("governance and empty history mismatch: %+v", empty)
	}

	const sensitive = "fixture-sensitive-workspace-instructions"
	candidate := releaseAssignmentSettings{AllowProjectCustomization: true, Customization: AgentCustomization{DomainInstructions: sensitive}}
	d := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", alpha+"/drafts", platform, releaseBody(2, "expand_skills", candidate)))
	draftPath := alpha + "/drafts/" + d.DraftID
	checkFault(t, f.releaseWant(404, "GET", beta+"/drafts/"+d.DraftID, platform, nil), "not_found")
	checkFault(t, f.releaseWant(404, "GET", sibling+"/drafts/"+d.DraftID, reviewer, nil), "not_found")
	checkFault(t, f.releaseWant(404, "GET", sibling+"/revisions/1", reviewer, nil), "not_found")
	checkFault(t, f.releaseWant(403, "GET", draftPath, auditor, nil), "forbidden")
	preview := unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draftPath+"/preflight", platform, releaseExpected(1)))
	if !preview.ApprovalRequired || preview.Blocked || len(preview.WorkspaceChecks) != 1 ||
		preview.WorkspaceChecks[0].After.ModelRoute != routeNodeDirect ||
		preview.WorkspaceChecks[0].After.ProviderID != releaseFixtureProvider || preview.WorkspaceChecks[0].After.Pricing.Kind != "free" {
		t.Fatalf("assignment preview: %+v", preview)
	}
	f.releaseWant(200, "POST", draftPath+"/reject", reviewer, releaseExpected(1))
	fault := unpack[map[string]apiError](t, f.releaseWant(409, "POST", draftPath+"/publish", platform, releaseExpected(1)))["error"]
	if fault.Code != "invalid_state" || fault.Message != "Draft version was rejected" {
		t.Fatalf("rejection allowed publishing: %+v", fault)
	}
	f.releaseWant(200, "PATCH", draftPath, platform, map[string]any{"expected_draft_version": 1, "change_reason_code": "resubmit"})
	f.releaseWant(200, "POST", draftPath+"/preflight", platform, releaseExpected(2))
	review := unpack[ReleaseReview](t, auth(200, "POST", draftPath+"/approve", releaseExpected(2)))
	if review.ActorID != who.Actor.ID || review.ActorRole != workbenchWorkspaceAdmin || review.Scope != projectScope {
		t.Fatalf("review used unrelated platform grant: %+v", review)
	}
	f.want(204, "PUT", "/admin/actors/"+who.Actor.ID+"/grant-revocations", testAdmin, "", map[string]any{
		"permission": workbenchPublish, "scope": qa, "revoked": true, "reason": "fixture revocation",
	})
	auth(403, "GET", draftPath, nil)
	auth(200, "GET", beta+"/drafts", nil)
	checkFault(t, f.releaseWant(409, "POST", draftPath+"/publish", platform, releaseExpected(2)), "invalid_state")
	preview = unpack[ReleasePreflight](t, f.releaseWant(200, "POST", draftPath+"/preflight", platform, releaseExpected(2)))
	if preview.DraftVersion != 3 {
		t.Fatalf("revoked approval survived preview refresh: %+v", preview)
	}
	f.releaseWant(200, "POST", draftPath+"/approve", reviewer, releaseExpected(3))
	published := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", draftPath+"/publish", platform, releaseExpected(3)))
	if published.Revision != 3 || published.Review == nil || published.Review.ActorID != reviewer {
		t.Fatalf("wrong assignment publication: %+v", published)
	}
	visibleAuditor := f.releaseWant(200, "GET", alpha+"/revisions?limit=1", auditor, nil)
	page := unpack[historyPage](t, visibleAuditor)
	if len(page.Revisions) != 1 || page.Next != 3 || page.Revisions[0].Settings != nil ||
		strings.Contains(string(visibleAuditor.body), sensitive) || strings.Contains(string(visibleAuditor.body), "domain_instructions") {
		t.Fatalf("auditor observed private assignment settings: %s", visibleAuditor.body)
	}
	f.releaseWant(404, "GET", beta+"/revisions/2", auditor, nil)
	page = unpack[historyPage](t, f.releaseWant(200, "GET", alpha+"/revisions?before_revision=3&limit=2", auditor, nil))
	if len(page.Revisions) != 2 || page.Revisions[0].Revision != 2 || page.Revisions[1].Revision != 1 || page.Next != 0 {
		t.Fatalf("wrong scoped history page: %+v", page)
	}

	restore := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", alpha+"/revisions/2/restore", platform, createReleaseRequest{
		BaseRevision: &published.Revision, ChangeReasonCode: "restore_selection",
	}))
	restorePath := alpha + "/drafts/" + restore.DraftID
	f.releaseWant(200, "POST", restorePath+"/preflight", platform, releaseExpected(1))
	restored := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", restorePath+"/publish", platform, releaseExpected(1)))
	if restored.Revision != 4 || restored.RestoredFromRevision != 2 || restored.PreviousRevision != 3 {
		t.Fatalf("wrong assignment restore: %+v", restored)
	}
	snapshot := releaseTaskSnapshot(t, db, qa, testAgent)
	if len(snapshot.Skills) != 1 || snapshot.Skills[0] != "review" || snapshot.AssignmentRevision != 4 {
		t.Fatalf("restored assignment did not apply to new snapshots: %+v", snapshot)
	}
	const taskID = "before-revoke"
	seedReleaseTask(t, db, qa, taskID, &snapshot)
	revocation := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", alpha+"/drafts", platform, releaseBody(4, "revoke_assignment", nil)))
	revokePath := alpha + "/drafts/" + revocation.DraftID
	f.releaseWant(200, "POST", revokePath+"/preflight", platform, releaseExpected(1))
	deleted := unpack[ReleaseRevision](t, f.releaseWant(200, "POST", revokePath+"/publish", platform, releaseExpected(1)))
	if !deleted.Deleted || deleted.Revision != 5 {
		t.Fatalf("assignment removal was not versioned: %+v", deleted)
	}
	var status, reason string
	if err := db.QueryRow("SELECT status,reason_code FROM gateway_tasks WHERE id=$1", taskID).Scan(&status, &reason); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" || reason != "policy_revoked" {
		t.Fatalf("assignment revocation did not stop the queued task: %s (%s)", status, reason)
	}

	f.releaseWant(200, "PUT", "/admin/release-governance", platform, map[string]bool{"enabled": true})
	checkFault(t, f.want(409, "POST", companyAgentCatalogPath, testAdmin, "", CompanyAgent{
		ID: "new-agent", companyAgentConfig: a.companyAgentConfig,
	}), "invalid_state")
	checkFault(t, f.want(409, "DELETE", beta, testAdmin, "", nil), "invalid_state")
}

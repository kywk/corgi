package gateway

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"
)

const ga9LeakPath = "/admin/security/leaked-tokens"

func ga9Exchange(f fixture, want int, method, path, credential, user string, body any, configure ...func(*http.Request)) wireResponse {
	f.t.Helper()
	result, err := f.exchange(method, path, credential, user, body, configure...)
	if err != nil || result.code != want {
		f.t.Fatalf("GA9 %s %s returned %d, want %d", method, path, result.code, want)
	}
	return result
}

func TestPostgresGA9KeyLeak(t *testing.T) {
	var logs bytes.Buffer
	logOutput := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(logOutput)

	f := newPostgresFixture(t)
	start := time.Now().UTC()
	admin := AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		if r.Header.Get("X-Fixture-Scope") == "other-project" {
			return AdminIdentity{Actor: Actor{Kind: "human", ID: "scope-fixture"},
				Grants: []Grant{{Role: RolePlatformAdmin, Scope: Scope{ProjectID: "other-project"}}}}, nil
		}
		return AdminIdentity{}, nil
	}}
	f, app := startConsumerLineageFixture(f, admin, func() time.Time { return start })
	p := basicPolicy("qa")
	f.project("alpha", p, p)
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", testAgent)
	issue := func(role Role, workspaces ...string) issuedKey {
		return unpack[issuedKey](t, ga9Exchange(f, 201, "POST", "/admin/projects/alpha/keys", testAdmin, "",
			map[string]any{"name": "fixture", "role": role, "workspace_ids": workspaces}))
	}
	issued := issue(RoleProject, "qa")
	projectAdmin := issue(RoleProjectAdmin)
	if !validProjectKeyV2(issued.Token) || !validProjectKeyV2(projectAdmin.Token) {
		t.Fatal("issued Keys do not pass v2 validation")
	}
	f.backfillKeyForRotation("/admin/projects/alpha/keys/" + issued.Key.ID)
	rotated := unpack[issuedKey](t, ga9Exchange(f, 201, "POST", "/admin/projects/alpha/keys/"+issued.Key.ID+"/rotate", testAdmin, "", nil))
	if !validProjectKeyV2(rotated.Token) || rotated.Key.LineageID != issued.Key.LineageID {
		t.Fatal("rotation changed the lineage or issued an invalid v2 Key")
	}

	const legacyID = "ga9-legacy-key"
	legacy, err := randomID(projectKeyPrefix)
	if err != nil {
		t.Fatal("generate legacy fixture")
	}
	if _, err := app.db.Exec(`INSERT INTO gateway_keys (id, project_id, name, role, workspace_ids, token_hash, created_at)
		VALUES ($1, 'alpha', 'fixture', 'project', '{qa}', $2, $3)`, legacyID, tokenHash(legacy), start); err != nil {
		t.Fatal("insert legacy fixture")
	}
	id := f.submit(issued.Token, taskInput("leak-running"))
	worker := f.node("ga9-worker", "self_managed", "alpha")
	attempt := f.claim(200, "ga9-worker", worker, "leak-attempt")
	if attempt.TaskID != id {
		t.Fatal("worker did not claim the task created by the reported Key")
	}
	legacyTask := f.submit(legacy, taskInput("leak-legacy"))

	var frozen struct {
		LeakReports []keyLeakResult `json:"leak_reports"`
		Errors      []struct {
			Case   string
			Status int
			Error  apiError
		}
	}
	fixtureJSON, err := os.ReadFile("../../contracts/fixtures/consumer-governance/http.json")
	if err != nil || json.Unmarshal(fixtureJSON, &frozen) != nil || len(frozen.LeakReports) != 2 {
		t.Fatal("read frozen GA9 cases")
	}
	var deniedStatus int
	var deniedCode string
	for _, example := range frozen.Errors {
		if example.Case == "leak-report-without-grant" {
			deniedStatus, deniedCode = example.Status, example.Error.Code
		}
	}
	if deniedStatus != 403 || deniedCode != "forbidden" {
		t.Fatal("missing frozen denial case")
	}

	const source = "synthetic-scan"
	request := func(credential, source string) map[string]string {
		return map[string]string{"token": credential, "source": source}
	}
	denied := ga9Exchange(f, deniedStatus, "POST", ga9LeakPath, projectAdmin.Token, "", request(issued.Token, source))
	if unpack[map[string]apiError](t, denied)["error"].Code != deniedCode {
		t.Fatal("report denial did not use the frozen error code")
	}
	ga9Exchange(f, 404, "POST", ga9LeakPath, "", "", request(issued.Token, source), func(r *http.Request) {
		r.Header.Set("X-Fixture-Scope", "other-project")
	})
	tampered := corruptProjectKeyChecksum(issued.Token)
	unknown, err := newProjectKeyToken()
	if err != nil {
		t.Fatal("generate unissued fixture")
	}
	otherFormat, err := randomID("fixture-")
	if err != nil {
		t.Fatal("generate non-Key fixture")
	}
	for _, candidate := range []string{tampered, unknown, worker, otherFormat} {
		miss := ga9Exchange(f, 200, "POST", ga9LeakPath, testAdmin, "", request(candidate, source))
		if string(bytes.TrimSpace(miss.body)) != `{"matched":false}` || unpack[keyLeakResult](t, miss) != frozen.LeakReports[0] {
			t.Fatal("a non-match did not use the frozen response shape")
		}
	}
	ga9Exchange(f, 401, "GET", "/tasks/"+id, tampered, "alice", nil)
	ga9Exchange(f, 200, "GET", "/tasks/"+id, issued.Token, "alice", nil)

	match := ga9Exchange(f, 200, "POST", ga9LeakPath, testAdmin, "", request(issued.Token, source))
	matched := frozen.LeakReports[1]
	matched.KeyID, matched.ProjectID = issued.Key.ID, issued.Key.ProjectID
	if unpack[keyLeakResult](t, match) != matched {
		t.Fatal("report did not identify the revoked Key")
	}
	ga9Exchange(f, 401, "GET", "/tasks/"+id, issued.Token, "alice", nil)
	if task := f.task(rotated.Token, id); task.Status != "cancelling" || task.ReasonCode != "policy_revoked" {
		t.Fatal("report did not initiate cancellation of the running task")
	}
	f.finish(200, "ga9-worker", worker, attempt, "cancelled", "")
	if f.task(rotated.Token, id).Status != "cancelled" {
		t.Fatal("worker could not acknowledge cancellation")
	}
	if f.task(legacy, legacyTask).Status != "queued" {
		t.Fatal("report affected a task submitted by another Key")
	}
	replay := ga9Exchange(f, 200, "POST", ga9LeakPath, testAdmin, "", request(issued.Token, source))
	if unpack[keyLeakResult](t, replay) != matched {
		t.Fatal("a repeated report did not identify the matched Key")
	}
	legacyMatch := ga9Exchange(f, 200, "POST", ga9LeakPath, testAdmin, "", request(legacy, source+" "+legacy))
	if unpack[keyLeakResult](t, legacyMatch) != (keyLeakResult{true, legacyID, "alpha"}) {
		t.Fatal("report did not match a legacy Key")
	}
	ga9Exchange(f, 401, "GET", "/tasks/"+legacyTask, legacy, "alice", nil)

	var count int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_event_outbox WHERE event_type='key.leaked'`).Scan(&count); err != nil || count != 2 {
		t.Fatal("expected one event per revoked Key")
	}
	var reason, primarySource, legacySource string
	if err := app.db.QueryRow(`SELECT reason FROM gateway_audit WHERE action=$1 AND reason_code='leaked' AND credential_id=$2 ORDER BY id LIMIT 1`,
		PermissionKeyLeakReport, issued.Key.ID).Scan(&reason); err != nil {
		t.Fatal("missing leak audit and reason code")
	}
	hashPrefix := hex.EncodeToString(tokenHash(issued.Token)[:4])
	var metadata map[string]string
	if json.Unmarshal([]byte(reason), &metadata) != nil || len(metadata) != 2 ||
		metadata["source"] != source || metadata["token_hash_prefix"] != hashPrefix {
		t.Fatal("audit should contain only the source and eight-character hash prefix in its reason")
	}
	eventSource := `SELECT payload #>> '{data,source}'
		FROM (SELECT convert_from(body,'UTF8')::jsonb AS payload FROM gateway_event_outbox WHERE event_type='key.leaked') events
		WHERE payload #>> '{subject,id}'=$1`
	if app.db.QueryRow(eventSource, issued.Key.ID).Scan(&primarySource) != nil || primarySource != source ||
		app.db.QueryRow(eventSource, legacyID).Scan(&legacySource) != nil || legacySource != "[redacted]" {
		t.Fatal("event did not preserve a safe report source")
	}

	var stored []byte
	if err := app.db.QueryRow(`SELECT json_build_array(
		(SELECT json_agg(a) FROM gateway_audit a),
		(SELECT json_agg(convert_from(body,'UTF8')::jsonb) FROM gateway_event_outbox),
		(SELECT json_agg(k) FROM gateway_keys k), (SELECT json_agg(t) FROM gateway_tasks t))`).Scan(&stored); err != nil {
		t.Fatal("read data for credential scan")
	}
	log.SetOutput(logOutput)
	for _, candidate := range []string{issued.Token, rotated.Token, projectAdmin.Token, legacy, worker, tampered, unknown, otherFormat} {
		if bytes.Contains(stored, []byte(hex.EncodeToString([]byte(candidate)))) {
			t.Fatal("a raw credential was present in a binary database field")
		}
		for _, sink := range [][]byte{logs.Bytes(), stored, denied.body, match.body, replay.body, legacyMatch.body} {
			if bytes.Contains(sink, []byte(candidate)) {
				t.Fatal("a raw credential was present in stored data, a response, or logs")
			}
		}
	}
}

func TestPostgresGA9KeyLeakAssignments(t *testing.T) {
	f := newPostgresFixture(t)
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	t.Cleanup(server.Close)
	origin := "http://" + server.Listener.Addr().String()
	idp := newEnterpriseOIDCProvider(t, origin+oidcCallbackPath)
	legacyScope := Scope{ProjectID: "ga9-project", WorkspaceID: "qa"}
	app := openEnterprise(t, f.config, AdminConfig{OIDC: &OIDCConfig{
		Issuer: idp.issuer.String(), ClientID: testOIDCClient, ClientSecret: testOIDCSecret, RedirectURL: idp.callback,
		GroupGrants: map[string][]Grant{
			"legacy-reporters": {{Role: RoleAuditor, Scope: legacyScope, Permissions: []string{PermissionAuditExport, PermissionKeyLeakReport}}},
		},
	}})
	mux.Handle("/v1/", app)
	server.Start()
	f.base = origin
	p := basicPolicy("qa", "restricted")
	f.project(legacyScope.ProjectID, p, p)
	p = basicPolicy("qa")
	f.project("ga9-other-project", p, p)
	if _, err := app.db.Exec(`INSERT INTO gateway_workbench_workspaces (id) VALUES ('ga9-workspace'),('ga9-other-workspace');
		INSERT INTO gateway_workbench_projects (id,workspace_id) VALUES
			('ga9-canonical-project','ga9-workspace'),('ga9-canonical-other','ga9-other-workspace');
		INSERT INTO gateway_workbench_scope_mappings (legacy_project_id,legacy_workspace_id,project_id,workspace_id,source,confirmed_by) VALUES
			('ga9-project','qa','ga9-canonical-project','ga9-workspace','fixture','validation'),
			('ga9-other-project','qa','ga9-canonical-other','ga9-other-workspace','fixture','validation');`); err != nil {
		t.Fatal("prepare GA9 scope mappings")
	}

	login := func(subject string, groups []string) (*http.Client, adminSessionView) {
		t.Helper()
		idp.workbenchIdentity(subject, groups)
		client := enterpriseBrowserClient(t)
		enterpriseRequest(t, client, "GET", beginTestOIDC(t, client, origin), nil, 303)
		_, session := enterpriseRequest(t, client, "GET", origin+"/v1/admin/session", nil, 200)
		return client, unpack[adminSessionView](t, session)
	}
	const assignments = "/admin/workbench/role-assignments/"
	const subject = "ga9-auditor"
	assign := func(want int, id, role string, permissions ...string) wireResponse {
		return ga9Exchange(f, want, "PUT", assignments+id, testAdmin, "", map[string]any{
			"role": role, "scope": workbenchScope{WorkspaceID: "ga9-workspace"}, "subject": subject,
			"permissions": permissions, "reason": "GA9 fixture",
		})
	}
	report := func(client *http.Client, want int, key issuedKey) {
		t.Helper()
		response := ga9Exchange(f, want, "POST", ga9LeakPath, "", "", map[string]string{"token": key.Token, "source": "synthetic-scan"},
			func(r *http.Request) {
				r.Header.Set("Origin", origin)
				for _, cookie := range client.Jar.Cookies(r.URL) {
					r.AddCookie(cookie)
				}
			})
		if bytes.Contains(response.body, []byte(key.Token)) {
			t.Fatal("audit role report echoed private credential material")
		}
		if want == 200 {
			result := unpack[keyLeakResult](t, response)
			if result != (keyLeakResult{true, key.Key.ID, key.Key.ProjectID}) {
				t.Fatal("authorized reporter did not match the Key")
			}
		}
	}

	assign(201, "ga9-audit", workbenchAudit)
	assign(400, "ga9-invalid", workbenchBusinessManager, PermissionKeyLeakReport)
	auditor, _ := login(subject, nil)
	scopedKey := f.key(legacyScope.ProjectID, RoleProject, "qa")
	report(auditor, 403, scopedKey)
	assign(201, "ga9-report-only", workbenchAudit, PermissionKeyLeakReport)
	enterpriseRequest(t, auditor, "GET", origin+"/v1/admin/workbench/effective-permissions?action=audit.export&workspace_id=ga9-workspace", nil, 403)
	otherProject := f.key("ga9-other-project", RoleProject, "qa")
	mixed := f.key(legacyScope.ProjectID, RoleProject, "qa", "restricted")
	projectWide := f.key(legacyScope.ProjectID, RoleProjectAdmin)
	for _, candidate := range []issuedKey{otherProject, mixed, projectWide} {
		report(auditor, 404, candidate)
		var revoked bool
		if err := app.db.QueryRow(`SELECT revoked_at IS NOT NULL FROM gateway_keys WHERE id=$1`, candidate.Key.ID).Scan(&revoked); err != nil || revoked {
			t.Fatal("cross-scope report affected a Key")
		}
	}
	report(auditor, 200, scopedKey)
	assign(201, "ga9-report-and-export", workbenchAudit, PermissionKeyLeakReport, PermissionAuditExport)
	combined := unpack[workbenchAssignment](t, assign(200, "ga9-report-and-export", workbenchAudit, PermissionAuditExport, PermissionKeyLeakReport))
	if !slices.Equal(combined.Permissions, []string{PermissionAuditExport, PermissionKeyLeakReport}) {
		t.Fatal("the assignment did not preserve both permissions")
	}
	for _, id := range []string{"ga9-report-only", "ga9-report-and-export"} {
		ga9Exchange(f, 204, "POST", assignments+id+"/revoke", testAdmin, "", map[string]string{"reason": "GA9 fixture"})
	}
	report(auditor, 403, scopedKey)

	legacyAuditor, session := login("ga9-legacy-auditor", []string{"legacy-reporters"})
	legacyAllowedKey := f.key(legacyScope.ProjectID, RoleProject, "qa")
	report(legacyAuditor, 200, legacyAllowedKey)
	for _, revoked := range []bool{true, false} {
		ga9Exchange(f, 204, "PUT", "/admin/actors/"+session.Actor.ID+"/grant-revocations", testAdmin, "", map[string]any{
			"role": RoleAuditor, "scope": legacyScope, "permission": PermissionKeyLeakReport, "revoked": revoked,
		})
		if revoked {
			report(legacyAuditor, 403, legacyAllowedKey)
			_, wire := enterpriseRequest(t, legacyAuditor, "GET", origin+"/v1/admin/session", nil, 200)
			grants := unpack[adminSessionView](t, wire).Grants
			if len(grants) != 1 || !slices.Equal(grants[0].Permissions, []string{PermissionAuditExport}) {
				t.Fatal("revoking the report permission changed the audit export grant")
			}
		} else {
			report(legacyAuditor, 200, legacyAllowedKey)
		}
	}
}

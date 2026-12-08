package gateway

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const rudyPair = "provider_id=atlas&model_id=summary-v1"

func rudyPath(workspace, query string) string {
	return "/admin/workbench/workspaces/" + workspace + "/rudy/model-diagnosis?" + query
}

type rudyDiagnosisFixture struct {
	fixture
	app      *Gateway
	idp      *enterpriseOIDCProvider
	upstream *providerTestSource
	attempt  string
}

func newRudyFixture(t *testing.T, adminUI http.Handler) rudyDiagnosisFixture {
	t.Helper()
	f := newPostgresFixture(t)
	mux := http.NewServeMux()
	server := httptest.NewUnstartedServer(mux)
	origin := "http://" + server.Listener.Addr().String()
	idp := newEnterpriseOIDCProvider(t, origin+oidcCallbackPath)
	app := openEnterprise(t, f.config, AdminConfig{OIDC: &OIDCConfig{
		Issuer: idp.issuer.String(), ClientID: testOIDCClient, ClientSecret: testOIDCSecret, RedirectURL: idp.callback,
	}})
	mux.Handle("/v1/", app)
	if adminUI != nil {
		mux.Handle("/", adminUI)
	}
	server.Start()
	t.Cleanup(server.Close)
	f.base = origin
	var mappings []WorkbenchScopeMapping
	for _, name := range []string{"notes", "records", "private"} {
		policy := basicPolicy("qa")
		f.project(name, policy, policy)
		mappings = append(mappings, WorkbenchScopeMapping{
			LegacyScope: Scope{ProjectID: name, WorkspaceID: "qa"},
			Scope:       Scope{WorkspaceID: "ws-" + name, ProjectID: "pr-" + name}, Source: "fixture", ConfirmedBy: "test",
		})
	}
	if _, err := BackfillWorkbenchScopes(context.Background(), app.db, mappings, time.Time{}); err != nil {
		t.Fatal(err)
	}
	for _, assignment := range []struct{ id, subject, role, workspace string }{
		{"rudy-notes", "rudy-reader", workbenchBusinessManager, "ws-notes"},
		{"rudy-records", "rudy-reader", workbenchBusinessManager, "ws-records"},
		{"rudy-ai", "rudy-ai", workbenchAIManager, "ws-notes"},
		{"rudy-audit", "rudy-auditor", workbenchAudit, "ws-notes"},
	} {
		f.want(201, "PUT", "/admin/workbench/role-assignments/"+assignment.id, testAdmin, "", map[string]any{
			"subject": assignment.subject, "role": assignment.role, "scope": workbenchScope{WorkspaceID: assignment.workspace}, "reason": "Rudy fixture",
		})
	}
	upstream := &providerTestSource{}
	provider := httptest.NewServer(upstream)
	t.Cleanup(provider.Close)
	f.want(200, "PUT", providerAdminPath+"/atlas", testAdmin, "", map[string]any{
		"kind": providerOpenAI, "name": "Atlas", "endpoint": provider.URL + "/v1", "enabled": true,
		"expected_version": 0, "credential": providerTestCredential,
	})
	if synced := unpack[workbenchProvider](t, f.want(200, "POST", providerAdminPath+"/atlas/sync", testAdmin, "", nil)); !synced.Available {
		t.Fatalf("fixture Provider unavailable: %+v", synced)
	}
	f.want(200, "PUT", "/admin/workbench/workspaces/ws-records/provider-grants/atlas", testAdmin, "", map[string]bool{"enabled": true})
	for _, project := range []string{"notes", "records"} {
		f.want(200, "PUT", "/admin/projects/"+project+"/models/assist", testAdmin, "", map[string]any{
			"name": "Assist", "enabled": true, "provider_model": ProviderModelRef{ProviderID: "atlas", ModelID: "summary-v1"},
		})
	}
	f.want(200, "PUT", "/admin/projects/notes/models/preview", testAdmin, "", map[string]any{
		"name": "Preview", "enabled": false, "provider_model": ProviderModelRef{ProviderID: "atlas", ModelID: "summary-preview"},
	})
	return rudyDiagnosisFixture{fixture: f, app: app, idp: idp, upstream: upstream, attempt: seedRudyTask(t, f, app)}
}

func seedRudyTask(t *testing.T, f fixture, app *Gateway) string {
	t.Helper()
	f.node("statistics-node", "managed", "notes")
	at := time.Now().UTC().Add(-time.Hour)
	seedAdminTask(t, app.db, Task{ID: "rudy-task", ProjectID: "notes", Status: "failed", ReasonCode: "policy_revoked",
		CreatedAt: at, ResultRef: "private-result"}, "assist", 1)
	seedAdminTask(t, app.db, Task{ID: "older-task", ProjectID: "notes", Status: "failed", CreatedAt: at}, "assist", 1)
	attempt := seedStatisticsAttempt(t, app.db, "rudy-task", 1, at.Add(time.Second), routeGateway)
	ea3Exec(t, app.db, `UPDATE gateway_tasks SET agent_id='backup',
		agent_snapshot='{"agent_id":"backup","model_id":"assist","policy_version":1}' WHERE id='rudy-task';
		INSERT INTO gateway_workbench_dispatches
		(task_id,workspace_id,project_id,target_type,target_id,publication_revision,strategy,candidate_ids,candidate_index,
		 provider_id,provider_model_id,model_version,initial_snapshot)
		VALUES ('rudy-task','ws-notes','pr-notes','group','summarizers',3,'ordered',ARRAY['primary','backup'],1,
		 'atlas','summary-v1',1,'{"agent_snapshot":{"agent_id":"primary","model_id":"preview","policy_version":1}}')`)
	ea3Exec(t, app.db, `INSERT INTO gateway_workbench_dispatch_attempts
		(attempt_id,task_id,candidate_index,provider_id,provider_model_id,model_version,agent_snapshot,outcome,reason_code)
		VALUES ($1,'rudy-task',0,'atlas','summary-preview',2,
		 '{"agent_id":"primary","model_id":"preview","policy_version":1,"harness":"private-snapshot"}',
		 'not_sent','provider_connect_failed')`, attempt)
	return attempt
}

func (f rudyDiagnosisFixture) login(t *testing.T, subject string) *http.Client {
	t.Helper()
	f.idp.workbenchIdentity(subject, nil)
	client := enterpriseBrowserClient(t)
	enterpriseRequest(t, client, "GET", beginTestOIDC(t, client, f.base), nil, 303)
	return client
}

func TestPostgresRudyModelDiagnosis(t *testing.T) {
	f := newRudyFixture(t, nil)
	reader := f.login(t, "rudy-reader")
	ai := f.login(t, "rudy-ai")
	auditor := f.login(t, "rudy-auditor")
	request := func(client *http.Client, status int, method, path string, body any) wireResponse {
		t.Helper()
		_, wire := enterpriseRequest(t, client, method, f.base+"/v1"+path, body, status)
		return wire
	}
	read := func(client *http.Client, path string) rudyModelDiagnosis {
		t.Helper()
		wire := request(client, 200, "GET", path, nil)
		for _, hidden := range []string{providerTestCredential, "endpoint", "credential", "fixture-user", "private-input", "private-result", "private-snapshot", "ws-private"} {
			if bytes.Contains(wire.body, []byte(hidden)) {
				t.Fatalf("diagnosis included %q: %s", hidden, wire.body)
			}
		}
		return unpack[rudyModelDiagnosis](t, wire)
	}
	notes := rudyPath("ws-notes", "project_id=pr-notes&"+rudyPair)
	if got := read(reader, notes); got.Status != "blocked" || !slices.Equal(got.Blockers, []string{"workspace_grant_missing"}) ||
		len(got.Actions) != 0 || got.Model == nil || !got.Model.ProviderAvailable || got.Model.ProviderVersion != 1 ||
		got.Model.LastSyncSuccessAt == nil || got.Project == nil || got.Project.PolicyVersion != 1 || got.Project.ModelAlias != "assist" {
		t.Fatalf("readonly diagnosis: %+v", got)
	}
	if got := read(ai, notes); !slices.Equal(got.Actions, []string{"workspace_provider_grants"}) {
		t.Fatalf("AI manager actions: %+v", got)
	}
	if got := read(reader, rudyPath("ws-records", "project_id=pr-records&"+rudyPair)); got.Status != "eligible" || got.Model.WorkspaceGrant != "granted" {
		t.Fatalf("other Workspace's legitimate diagnosis: %+v", got)
	}
	task := "task_id=rudy-task"
	if got := read(reader, rudyPath("ws-notes", task)); got.Scope.ProjectID != "pr-notes" || got.Task == nil || got.Task.ReasonCode != "policy_revoked" ||
		got.Task.PublicationRevision != 3 || got.Task.ModelVersion != 1 || got.Model == nil || got.Model.ModelID != "summary-v1" {
		t.Fatalf("task diagnosis: %+v", got)
	}
	if got := read(reader, rudyPath("ws-notes", task+"&attempt_id="+url.QueryEscape(f.attempt))); got.Task == nil || got.Task.AttemptID != f.attempt ||
		got.Task.ReasonCode != "provider_connect_failed" || got.Task.ModelVersion != 2 || got.Model == nil || got.Model.ModelID != "summary-preview" ||
		!slices.Contains(got.Blockers, "project_model_alias_disabled") || !slices.Contains(got.Blockers, "project_model_policy_denied") {
		t.Fatalf("attempt diagnosis after fallback: %+v", got)
	}
	if got := read(reader, rudyPath("ws-notes", "task_id=older-task")); got.Status != "unverified" || got.Model != nil || got.Task == nil {
		t.Fatalf("legacy task diagnosis: %+v", got)
	}
	checkFault(t, request(enterpriseBrowserClient(t), 401, "GET", notes, nil), "unauthenticated")
	checkFault(t, request(auditor, 403, "GET", notes, nil), "forbidden")
	checkFault(t, request(ai, 403, "GET", rudyPath("ws-notes", task), nil), "forbidden")
	for _, foreign := range []string{
		rudyPath("ws-private", rudyPair), rudyPath("ws-notes", "project_id=pr-records&"+rudyPair),
		rudyPath("ws-records", task), rudyPath("ws-notes", "task_id=older-task&attempt_id="+url.QueryEscape(f.attempt)),
		rudyPath("ws-notes", "provider_id=atlas&model_id=unknown"),
	} {
		checkFault(t, request(reader, 404, "GET", foreign, nil), "not_found")
	}
	for _, invalidQuery := range []string{"provider_id=atlas", rudyPair + "&workspace_id=ws-records", rudyPair + "&model_id=other",
		rudyPair + "&project_id=", rudyPair + "&task_id=rudy-task", "attempt_id=attempt"} {
		checkFault(t, request(reader, 400, "GET", rudyPath("ws-notes", invalidQuery), nil), "invalid_request")
	}
	grantPath := "/admin/workbench/workspaces/ws-notes/provider-grants/atlas"
	checkFault(t, request(reader, 403, "PUT", grantPath, map[string]bool{"enabled": true}), "forbidden")
	checkFault(t, request(reader, 403, "PUT", providerAdminPath+"/atlas/models/summary-v1", map[string]bool{"enabled": false}), "forbidden")
	checkFault(t, request(reader, 404, "POST", notes, nil), "not_found")
	request(ai, 200, "PUT", grantPath, map[string]bool{"enabled": true})
	if got := read(reader, notes); got.Status != "eligible" || len(got.Blockers) != 0 {
		t.Fatalf("diagnosis after grant: %+v", got)
	}
	request(ai, 200, "PUT", grantPath, map[string]bool{"enabled": false})
	f.upstream.openAIMode.Store(1)
	f.want(200, "POST", providerAdminPath+"/atlas/sync", testAdmin, "", nil)
	f.want(200, "PUT", providerAdminPath+"/atlas/models/summary-v1", testAdmin, "", map[string]bool{"enabled": false})
	if got := read(reader, notes); !slices.Equal(got.Blockers, []string{"provider_unavailable", "model_disabled", "workspace_grant_revoked"}) ||
		got.Model.SyncErrorCode != "provider_authentication_failed" {
		t.Fatalf("diagnosis after provider and grant changed: %+v", got)
	}
	if calls := f.upstream.modelCalls.Load(); calls != 0 {
		t.Fatalf("diagnosis made %d model calls", calls)
	}
	f.want(204, "POST", "/admin/workbench/role-assignments/rudy-notes/revoke", testAdmin, "", map[string]string{"reason": "Rudy fixture"})
	checkFault(t, request(reader, 404, "GET", notes, nil), "not_found")
	checkFault(t, request(reader, 404, "GET", rudyPath("ws-notes", task), nil), "not_found")
	request(reader, 200, "GET", rudyPath("ws-records", rudyPair), nil)
}

func TestPostgresRudyBrowser(t *testing.T) {
	python := os.Getenv("RUDY_BROWSER_PYTHON")
	if python == "" {
		t.Skip("set RUDY_BROWSER_PYTHON to a Python executable with Playwright")
	}
	const dist = "../../ui/admin/dist"
	if _, err := os.Stat(filepath.Join(dist, "index.html")); err != nil {
		t.Fatalf("build the production UI first: %v", err)
	}
	f := newRudyFixture(t, http.FileServer(http.Dir(dist)))
	f.idp.workbenchIdentity("rudy-reader", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "-I", "../../ui/scripts/rudy_model_diagnosis.py", f.base)
	cmd.Stdin = strings.NewReader(testAdmin)
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("RUDY-01 browser test: %v\n%s", err, output)
	}
	t.Logf("%s", output)
}

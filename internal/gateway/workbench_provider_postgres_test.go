package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lib/pq"
)

const providerAdminPath = "/admin/workbench/providers"

type providerAcceptanceFixture struct {
	Providers map[string]struct {
		Kind    string          `json:"kind"`
		Enabled bool            `json:"enabled"`
		Models  map[string]bool `json:"models"`
	} `json:"providers"`
	Grants   map[string][]string               `json:"grants"`
	Revoke   workbenchProviderGrant            `json:"revoke"`
	Eligible map[string]map[string][][2]string `json:"eligible_models"`
	Bindings map[string]ProviderModelRef       `json:"bindings"`
}

func loadProviderAcceptance(t *testing.T) providerAcceptanceFixture {
	t.Helper()
	raw, err := os.ReadFile("../../contracts/fixtures/project-workbench/api/dispatch.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Proposal providerAcceptanceFixture `json:"proposal"`
	}
	if err := json.Unmarshal(raw, &frozen); err != nil {
		t.Fatal(err)
	}
	return frozen.Proposal
}

type providerTestSource struct {
	openAIMode   atomic.Int32
	managerMode  atomic.Int32
	modelCalls   atomic.Int32
	managerCalls atomic.Int32
}

func (s *providerTestSource) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Header.Get("Authorization") != "Bearer "+providerTestCredential {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/v1/models":
		switch s.openAIMode.Load() {
		case 1:
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprint(w, `{"error":"fixture-provider-secret"}`)
		case 2:
			fmt.Fprint(w, `{"data":[{"id":"summary-v1"}]}`)
		default:
			fmt.Fprint(w, `{"data":[{"id":"summary-v1"},{"id":"summary-preview"}]}`)
		}
	case "/v1/chat/completions":
		s.modelCalls.Add(1)
		var body map[string]json.RawMessage
		if json.NewDecoder(r.Body).Decode(&body) != nil || string(body["model"]) != `"summary-v1"` {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fmt.Fprint(w, `{"id":"fixture-completion","choices":[],"usage":{"prompt_tokens":2,"completion_tokens":1}}`)
	case "/mcp":
		s.manager(w, r)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *providerTestSource) manager(w http.ResponseWriter, r *http.Request) {
	var req managerTestRequest
	if json.NewDecoder(r.Body).Decode(&req) != nil || r.Header.Get("Mcp-Method") != req.Method {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var result map[string]any
	switch req.Method {
	case "server/discover":
		result = managerFixtureOffer("boreal")
	case "corgi/models/list":
		models := []string{"summary-v1"}
		switch s.managerMode.Load() {
		case 1:
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		case 2:
			models = []string{"replacement"}
		}
		result = map[string]any{"resultType": "complete", "manager_id": "boreal", "revision": 1, "models": models}
	case "corgi/models/chat":
		if req.Params.ManagerID != "boreal" || req.Params.Revision != 1 || req.Params.Request.Model != "summary-v1" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		s.managerCalls.Add(1)
		result = map[string]any{"resultType": "complete", "manager_id": "boreal", "revision": 1,
			"response": map[string]any{"choices": []string{}, "usage": map[string]int{"prompt_tokens": 2, "completion_tokens": 1}}}
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	fmt.Fprint(w, managerFixtureReply(req.ID, result))
}

func TestPostgresWorkbenchProviderLifecycle(t *testing.T) {
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = 30*time.Second, 2*time.Minute
	ctx := context.Background()
	g, err := Open(ctx, f.config)
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	server := httptest.NewServer(g.Handler())
	defer server.Close()
	f.base = server.URL
	db := f.releaseDB()
	frozen := loadProviderAcceptance(t)
	source := &providerTestSource{}
	upstream := httptest.NewServer(source)
	defer upstream.Close()
	policy := basicPolicy("qa", "unconfirmed")
	policy.ModelRequestBudget = 20
	policy.ModelIDs = append(policy.ModelIDs, "boreal-assist")
	for _, project := range []string{"pw01-alpha", "pw01-beta"} {
		f.project(project, policy, policy)
	}
	if _, err := BackfillWorkbenchScopes(ctx, db, []WorkbenchScopeMapping{
		{LegacyScope: Scope{ProjectID: "pw01-alpha", WorkspaceID: "qa"}, Scope: Scope{ProjectID: "pw01-alpha", WorkspaceID: "pw01-team-a"},
			Source: "pw01/dispatch", ConfirmedBy: "fixture"},
		{LegacyScope: Scope{ProjectID: "pw01-beta", WorkspaceID: "qa"}, Scope: Scope{ProjectID: "pw01-beta", WorkspaceID: "pw01-team-b"},
			Source: "pw01/dispatch", ConfirmedBy: "fixture"},
	}, time.Time{}); err != nil {
		t.Fatal(err)
	}

	anonymous, err := f.exchange("GET", providerAdminPath, "", "", nil, func(r *http.Request) {
		r.Header.Del("X-Test-Host-Session")
	})
	if err != nil || anonymous.code != 401 {
		t.Fatalf("provider catalog without credentials returned %d, %v", anonymous.code, err)
	}
	checkFault(t, anonymous, "unauthenticated")
	projectAdmin := f.key("pw01-alpha", RoleProjectAdmin).Token
	checkFault(t, f.want(403, "GET", providerAdminPath, projectAdmin, "", nil), "forbidden")
	checkFault(t, f.want(404, "GET", "/admin/workbench/workspaces/unknown/models", testAdmin, "", nil), "not_found")

	settings := func(id string, version int64, enabled bool, sendCredential bool) map[string]any {
		endpoint := upstream.URL + "/v1"
		if frozen.Providers[id].Kind == providerManager {
			endpoint = upstream.URL + "/mcp"
		}
		body := map[string]any{"kind": frozen.Providers[id].Kind, "name": id, "endpoint": endpoint, "enabled": enabled,
			"expected_version": version}
		if sendCredential {
			body["credential"] = providerTestCredential
		}
		return body
	}
	syncProvider := func(id string) workbenchProvider {
		t.Helper()
		res := f.want(200, "POST", providerAdminPath+"/"+id+"/sync", testAdmin, "", nil)
		if bytes.Contains(res.body, []byte(providerTestCredential)) {
			t.Fatal("sync exposed Provider credential")
		}
		return unpack[workbenchProvider](t, res)
	}
	listProviderModels := func(id string) []workbenchProviderModel {
		t.Helper()
		return unpack[map[string][]workbenchProviderModel](t, f.want(200, "GET", providerAdminPath+"/"+id+"/models", testAdmin, "", nil))["models"]
	}
	lastSuccess := make(map[string]time.Time)
	for id, provider := range frozen.Providers {
		out := f.want(200, "PUT", providerAdminPath+"/"+id, testAdmin, "", settings(id, 0, provider.Enabled, true))
		p := unpack[workbenchProvider](t, out)
		if p.Version != 1 || !p.CredentialConfigured || p.Available || bytes.Contains(out.body, []byte(providerTestCredential)) {
			t.Fatalf("provider initial projection: %+v", p)
		}
		p = syncProvider(id)
		if p.SyncStatus != "succeeded" || p.LastSyncSuccessAt == nil || !p.Available {
			t.Fatalf("provider catalog: %+v", p)
		}
		lastSuccess[id] = *p.LastSyncSuccessAt
		for modelID, enabled := range provider.Models {
			f.want(200, "PUT", providerAdminPath+"/"+id+"/models/"+modelID, testAdmin, "", map[string]bool{"enabled": enabled})
		}
	}
	checkFault(t, f.want(409, "PUT", providerAdminPath+"/atlas", testAdmin, "", settings("atlas", 0, true, false)), "version_conflict")

	source.openAIMode.Store(1)
	p := syncProvider("atlas")
	if p.SyncStatus != "failed" || p.SyncErrorCode != "provider_authentication_failed" ||
		p.LastSyncSuccessAt == nil || !p.LastSyncSuccessAt.Equal(lastSuccess["atlas"]) || p.Available ||
		len(listProviderModels("atlas")) != 2 {
		t.Fatalf("last successful OpenAI catalog was not retained: %+v", p)
	}
	source.openAIMode.Store(2)
	syncProvider("atlas")
	preview := listProviderModels("atlas")[0]
	if preview.ModelID != "summary-preview" || preview.Present || preview.Enabled {
		t.Fatalf("removed model: %+v", preview)
	}
	source.openAIMode.Store(0)
	syncProvider("atlas")
	if preview := listProviderModels("atlas")[0]; !preview.Present || preview.Enabled {
		t.Fatalf("resync lost a manual disable: %+v", preview)
	}

	for mode, reason := range map[int32]string{1: "manager_discovery_failed", 2: "manager_revision_conflict"} {
		source.managerMode.Store(mode)
		p := syncProvider("boreal")
		if p.Available || p.SyncErrorCode != reason ||
			p.LastSyncSuccessAt == nil || !p.LastSyncSuccessAt.Equal(lastSuccess["boreal"]) ||
			!slices.Equal(listProviderModels("boreal"), []workbenchProviderModel{
				{ProviderModelRef: frozen.Bindings["pw01-backup"], Enabled: true, Present: true},
			}) {
			t.Fatalf("bad Manager update changed the catalog: %+v", p)
		}
	}
	source.managerMode.Store(0)
	if manager := syncProvider("boreal"); !manager.Available || manager.ManagerRevision == nil || *manager.ManagerRevision != 1 {
		t.Fatalf("Manager failed to reconnect: %+v", manager)
	}

	grant := func(workspaceID, providerID string, enabled bool) {
		t.Helper()
		f.want(200, "PUT", "/admin/workbench/workspaces/"+workspaceID+"/provider-grants/"+providerID,
			testAdmin, "", map[string]bool{"enabled": enabled})
	}
	eligible := func(workspaceID string, want [][2]string) {
		t.Helper()
		out := f.want(200, "GET", "/admin/workbench/workspaces/"+workspaceID+"/models", testAdmin, "", nil)
		got := unpack[map[string][]ProviderModelRef](t, out)["models"]
		if len(got) != len(want) {
			t.Fatalf("%s eligible models: %s", workspaceID, out.body)
		}
		for i, pair := range want {
			if got[i] != (ProviderModelRef{ProviderID: pair[0], ModelID: pair[1]}) {
				t.Fatalf("%s eligible models: %s", workspaceID, out.body)
			}
		}
	}
	eligible("pw01-team-a", nil)
	for workspaceID, providers := range frozen.Grants {
		for _, id := range providers {
			grant(workspaceID, id, true)
		}
	}
	for workspaceID, models := range frozen.Eligible["before"] {
		eligible(workspaceID, models)
	}

	f.want(200, "PUT", providerAdminPath+"/atlas", testAdmin, "", settings("atlas", 1, false, false))
	eligible("pw01-team-a", [][2]string{{"boreal", "summary-v1"}})
	eligible("pw01-team-b", nil)
	f.want(200, "PUT", providerAdminPath+"/atlas", testAdmin, "", settings("atlas", 2, true, false))
	if _, err := db.Exec(`UPDATE gateway_workbench_providers SET available_until=now()-interval '1 second' WHERE id='boreal'`); err != nil {
		t.Fatal(err)
	}
	eligible("pw01-team-a", [][2]string{{"atlas", "summary-v1"}})
	syncProvider("boreal")
	eligible("pw01-team-a", frozen.Eligible["before"]["pw01-team-a"])

	alias := func(projectID, modelID string, ref ProviderModelRef) {
		t.Helper()
		res := f.want(200, "PUT", "/admin/projects/"+projectID+"/models/"+modelID, testAdmin, "",
			map[string]any{"name": modelID, "enabled": true, "provider_model": ref})
		m := unpack[Model](t, res)
		if m.ProviderModel == nil || *m.ProviderModel != ref || !m.CredentialConfigured || !slices.Equal(m.Routes, []string{routeGateway}) {
			t.Fatalf("model alias: %+v", m)
		}
	}
	alias("pw01-alpha", "assist", frozen.Bindings["pw01-summary"])
	alias("pw01-beta", "assist", frozen.Bindings["pw01-summary"])
	alias("pw01-alpha", "boreal-assist", frozen.Bindings["pw01-backup"])
	f.addAgent("pw01-summary", "work", routeGateway, 2)
	f.addAgent("pw01-backup", "work", routeGateway, 1)
	f.want(200, "PATCH", "/admin/company-agents/pw01-backup", testAdmin, "", map[string]string{"model_id": "boreal-assist"})
	for _, id := range []string{"pw01-summary", "pw01-backup"} {
		f.assignAgent("pw01-alpha", "qa", id)
	}
	f.assignAgent("pw01-beta", "qa", "pw01-summary")
	checkFault(t, f.want(403, "PUT", "/admin/projects/pw01-alpha/workspaces/unconfirmed/agents/pw01-summary",
		testAdmin, "", map[string]bool{"allow_project_customization": false}), "policy_denied")

	alpha := f.key("pw01-alpha", RoleProject, "qa").Token
	beta := f.key("pw01-beta", RoleProject, "qa").Token
	node := f.node("provider-worker", "managed", "pw01-alpha", "pw01-beta")
	f.want(200, "POST", "/nodes/provider-worker/heartbeat", node, "", map[string][]string{"ready_model_ids": {"assist", "boreal-assist"}})
	doModelCall := func(status int, work assignment, id string) wireResponse {
		t.Helper()
		return f.want(status, "POST", "/nodes/provider-worker/attempts/"+work.AttemptID+"/model", node, "",
			modelCall{Version: work.LeaseVersion, RequestID: id, Request: json.RawMessage(`{"messages":[{"role":"user","content":"fixture"}]}`)})
	}
	input := taskInput("manager-task")
	input.AgentID = "pw01-backup"
	f.submit(alpha, input)
	managerWork := f.claim(200, "provider-worker", node, "manager")
	doModelCall(200, managerWork, "manager-call")
	f.finish(200, "provider-worker", node, managerWork, "succeeded", "ref:manager")
	if source.managerCalls.Load() != 1 {
		t.Fatal("Manager did not receive the bound task model")
	}

	input = taskInput("atlas-running")
	input.AgentID = "pw01-summary"
	f.submit(alpha, input)
	running := f.claim(200, "provider-worker", node, "before-revoke")
	doModelCall(200, running, "allowed")
	call := modelCall{Version: running.LeaseVersion, RequestID: "reserved-before-revoke",
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"fixture"}]}`)}
	r := httptest.NewRequest("POST", "/v1/nodes/provider-worker/attempts/"+running.AttemptID+"/model", nil)
	r.SetPathValue("node_id", "provider-worker")
	r.SetPathValue("attempt_id", running.AttemptID)
	r.Header.Set("Authorization", "Bearer "+node)
	var prepared *modelDispatch
	var actor principal
	_, err = g.execute(r, roleNode, "model.request", func(op *operation) (reply, error) {
		actor = op.actor
		out, dispatch, err := op.prepareModel(call)
		prepared = dispatch
		return out, err
	})
	if err != nil || prepared == nil {
		t.Fatalf("model reservation before revoke: %v", err)
	}
	input.IdempotencyKey = "atlas-queued"
	queued := f.submit(alpha, input)
	grant(frozen.Revoke.WorkspaceID, frozen.Revoke.ProviderID, false)
	if _, _, err := g.dispatchModelRoute(r, call, prepared, actor); err != errPolicy {
		t.Fatalf("stale reservation crossed the dispatch gate: %v", err)
	}
	var state, outcome string
	if err := db.QueryRow(`SELECT state,outcome FROM gateway_model_ledger WHERE attempt_id=$1 AND request_id=$2`,
		running.AttemptID, call.RequestID).Scan(&state, &outcome); err != nil || state != ledgerReleased || outcome != modelNotSent {
		t.Fatalf("revoked hold: %s/%s, %v", state, outcome, err)
	}
	for workspaceID, models := range frozen.Eligible["after"] {
		eligible(workspaceID, models)
	}
	f.addAgent("pw05-new-binding", "work", routeGateway, 1)
	checkFault(t, f.want(403, "PUT", "/admin/projects/pw01-alpha/workspaces/qa/agents/pw05-new-binding",
		testAdmin, "", map[string]bool{"allow_project_customization": false}), "policy_denied")
	checkFault(t, f.want(403, "POST", "/tasks", alpha, "alice", input), "policy_denied")
	input.IdempotencyKey = "post-revoke"
	checkFault(t, f.want(403, "POST", "/tasks", alpha, "alice", input), "policy_denied")
	checkFault(t, doModelCall(403, running, "never-sent"), "policy_denied")
	if source.modelCalls.Load() != 1 {
		t.Fatalf("revocation allowed an additional provider send: %d", source.modelCalls.Load())
	}
	f.claim(204, "provider-worker", node, "after-revoke")
	if task := f.task(alpha, queued); task.Status != "cancelled" || task.ReasonCode != "policy_revoked" {
		t.Fatalf("revoked queued work: %+v", task)
	}
	f.finish(200, "provider-worker", node, running, "cancelled", "")
	expected := f.submit(beta, input)
	work := f.claim(200, "provider-worker", node, "other-workspace")
	if work.TaskID != expected {
		t.Fatalf("other Workspace could not claim its task: %+v", work)
	}
	doModelCall(200, work, "other-allowed")
	if source.modelCalls.Load() != 2 {
		t.Fatal("other Workspace could not send a model request")
	}

	tx, now, err := g.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	ref := frozen.Bindings["pw01-summary"]
	if err := op.requireProviderModel(Scope{ProjectID: "pw01-alpha", WorkspaceID: "pw01-team-a"}, ref); err != errPolicy {
		t.Fatalf("PW06 revoked binding: %v", err)
	}
	if err := op.requireProviderModel(Scope{ProjectID: "pw01-beta", WorkspaceID: "pw01-team-b"}, ref); err != nil {
		t.Fatalf("PW06 other Workspace: %v", err)
	}
	if err := op.requireProviderModel(Scope{ProjectID: "pw01-alpha", WorkspaceID: "pw01-team-b"}, ref); err != errNotFound {
		t.Fatalf("PW06 false parent: %v", err)
	}
	var count int
	if err := op.row(`SELECT count(*) FROM gateway_audit WHERE action='provider.grant.write'
		AND workspace_id='pw01-team-a' AND resource_id='atlas' AND reason_code='revoked' AND actor_id<>''`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("revocation audit count %d, error %v", count, err)
	}
}

func TestPostgresWorkbenchProviderMigration030(t *testing.T) {
	f := newPostgresFixture(t)
	db := f.releaseDB()
	raw, err := os.ReadFile("../../contracts/fixtures/project-workbench/scope/scope.json")
	if err != nil {
		t.Fatal(err)
	}
	seedPW02Scope(t, db, raw)
	before := pw02SourceHistory(t, db)
	ctx := context.Background()
	g := &Gateway{db: db}
	for i := 0; i < 2; i++ {
		if err := g.migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if !bytes.Equal(before, pw02SourceHistory(t, db)) {
		t.Fatal("migration changed v1 task, attempt, release, receipt or audit history")
	}
	pw02CheckExpiryBackfill(t, db, raw)
	var migrationsApplied, oldModels int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_schema_migrations WHERE version=30`).Scan(&migrationsApplied); err != nil ||
		migrationsApplied != 1 {
		t.Fatalf("migration 030 count %d, error %v", migrationsApplied, err)
	}
	err = db.QueryRow(`SELECT count(*) FROM gateway_models WHERE id='model-notes' AND provider_id IS NULL
		AND model='notes' AND encode(credential,'escape')='fixture'`).Scan(&oldModels)
	if err != nil || oldModels != 2 {
		t.Fatalf("legacy model rows %d, error %v", oldModels, err)
	}
	_, err = db.Exec(`UPDATE gateway_models SET provider_model_id='invalid' WHERE id='model-notes'`)
	var fault *pq.Error
	if !errors.As(err, &fault) || fault.Code != "23503" {
		t.Fatalf("partial Provider binding did not fail the composite foreign key: %v", err)
	}
}

// A replacement attempt or settings write cannot be undone by stale network I/O.
func TestPostgresWorkbenchProviderStaleSync(t *testing.T) {
	f := postgresFixture(t)
	db := f.releaseDB()
	g := &Gateway{db: db}
	settings := map[string]any{"kind": providerOpenAI, "name": "Atlas", "endpoint": "https://provider.invalid/v1",
		"enabled": true, "expected_version": 0, "credential": providerTestCredential}
	f.want(200, "PUT", providerAdminPath+"/atlas", testAdmin, "", settings)
	if _, err := db.Exec(`UPDATE gateway_workbench_providers SET sync_sequence=2 WHERE id='atlas'`); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	result := providerCatalog{models: []string{"summary-v1"}}
	job := providerSyncJob{id: "atlas", kind: providerOpenAI, version: 1, sequence: 1}
	if _, err := g.finishProviderSync(ctx, job, result); err != errVersion {
		t.Fatalf("older sequence was not rejected: %v", err)
	}
	job.sequence = 2
	if _, err := g.finishProviderSync(ctx, job, result); err != nil {
		t.Fatal(err)
	}
	settings["expected_version"], settings["endpoint"] = 1, "https://replacement.invalid/v1"
	delete(settings, "credential")
	if p := unpack[workbenchProvider](t, f.want(200, "PUT", providerAdminPath+"/atlas", testAdmin, "", settings)); p.Available || p.CredentialConfigured || p.LastSyncSuccessAt == nil {
		t.Fatalf("endpoint change reused a credential or discarded the success timestamp: %+v", p)
	}
	if _, err := g.finishProviderSync(ctx, job, result); err != errVersion {
		t.Fatalf("older configuration was not rejected: %v", err)
	}
}

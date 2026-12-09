package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

const providerAdminPath = "/admin/providers"

type providerAcceptanceFixture struct {
	Workspaces map[string][]string `json:"workspaces"`
	Providers  map[string]struct {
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
	raw, err := os.ReadFile("../../contracts/fixtures/single-track/dispatch.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen providerAcceptanceFixture
	if err := json.Unmarshal(raw, &frozen); err != nil {
		t.Fatal(err)
	}
	return frozen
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

func stSubmitTask(t *testing.T, g *Gateway, key ProjectKey, agentID, capability string,
	ref ProviderModelRef, modelRoute string, requests int64, pricing AgentPricing, idempKey string) (string, error) {
	t.Helper()
	return seedAgentTask(t, g, key, CompanyAgentSnapshot{
		AgentID: agentID, Capability: capability, ProviderID: ref.ProviderID, ModelID: ref.ModelID, ModelRoute: modelRoute,
		ModelRequests: requests, Tools: []string{}, Pricing: pricing,
	}, idempKey)
}

func stNodeWithReady(f fixture, id, modelRoute string, readyModels []string, projects ...NodeProject) string {
	f.t.Helper()
	wire := f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": id, "name": id, "kind": "worker", "mode": "managed", "model_route": modelRoute,
		"pool_id": "shared", "capacity": 1, "projects": projects,
	})
	token := unpack[map[string]json.RawMessage](f.t, wire)["token"]
	var value string
	if err := json.Unmarshal(token, &value); err != nil {
		f.t.Fatal(err)
	}
	f.want(200, "POST", "/nodes/"+id+"/register", value, "", map[string]any{
		"kind": "worker", "model_route": modelRoute, "capabilities": []string{"work"}, "ready_model_ids": readyModels,
		"agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	})
	return value
}

func TestPostgresWorkbenchProviderLifecycle(t *testing.T) {
	f := newPostgresFixture(t).withResourceHosts(routeGateway, []Scope{
		{WorkspaceID: "ws-notes", ProjectID: "pr-notes"},
		{WorkspaceID: "ws-records", ProjectID: "pr-records"},
	}, "provider-worker")
	f.config.HeartbeatInterval, f.config.LeaseTTL = 30*time.Second, 2*time.Minute
	ctx := context.Background()
	g, err := OpenWithAdmin(ctx, f.config, f.adminConfig())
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

	policy := Policy{
		Capabilities: []string{"work"}, Tools: []string{"records.read"},
		ResourcePools: []string{"shared"}, MaxConcurrency: 2, ModelRequestBudget: 20, ModelIDs: []string{"summary-v1"},
	}
	for wsID, projectIDs := range frozen.Workspaces {
		f.want(201, "POST", "/admin/workspaces", testAdmin, "", map[string]string{"id": wsID, "name": wsID})
		for _, projectID := range projectIDs {
			f.want(201, "POST", "/admin/workspaces/"+wsID+"/projects", testAdmin, "", map[string]any{
				"id": projectID, "name": projectID, "background": "frozen context", "policy": policy, "limits": policy,
			})
		}
	}
	f.want(201, "POST", "/admin/workspaces", testAdmin, "", map[string]string{"id": "unconfirmed", "name": "unconfirmed"})
	f.want(201, "POST", "/admin/workspaces/unconfirmed/projects", testAdmin, "", map[string]any{
		"id": "pr-unconfirmed", "name": "pr-unconfirmed", "background": "frozen context", "policy": policy, "limits": policy,
	})

	anonymous, err := f.exchange("GET", providerAdminPath, "", "", nil, func(r *http.Request) {
		r.Header.Del("X-Test-Host-Session")
	})
	if err != nil || anonymous.code != 401 {
		t.Fatalf("provider catalog without credentials returned %d, %v", anonymous.code, err)
	}
	checkFault(t, anonymous, "unauthenticated")
	checkFault(t, f.want(404, "GET", "/admin/workspaces/unknown/models", testAdmin, "", nil), "not_found")

	notesKey := f.key("ws-notes", "pr-notes").Key
	recordsKey := f.key("ws-records", "pr-records").Key
	workspaceAdmin := f.workspaceAdmin("ws-notes")
	checkFault(t, f.want(403, "GET", providerAdminPath, workspaceAdmin, "", nil), "forbidden")
	checkFault(t, f.want(404, "GET", "/admin/workspaces/ws-records/models", workspaceAdmin, "", nil), "not_found")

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
			m := unpack[workbenchProviderModel](t, f.want(200, "PUT", providerAdminPath+"/"+id+"/models/"+modelID,
				testAdmin, "", map[string]bool{"enabled": enabled}))
			if m.Version != 1 || !slices.Equal(m.Routes, []string{routeGateway}) {
				t.Fatalf("unexpected provider model version/routes: %+v", m)
			}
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

	wantBoreal := []workbenchProviderModel{{
		ProviderModelRef: frozen.Bindings["backup"], Enabled: true, Present: true, Version: 1, Routes: []string{routeGateway},
	}}
	for mode, reason := range map[int32]string{1: "manager_discovery_failed", 2: "manager_revision_conflict"} {
		source.managerMode.Store(mode)
		p := syncProvider("boreal")
		if p.Available || p.SyncErrorCode != reason ||
			p.LastSyncSuccessAt == nil || !p.LastSyncSuccessAt.Equal(lastSuccess["boreal"]) ||
			!reflect.DeepEqual(listProviderModels("boreal"), wantBoreal) {
			t.Fatalf("bad Manager update changed the catalog: %+v", p)
		}
	}
	source.managerMode.Store(0)
	if manager := syncProvider("boreal"); !manager.Available || manager.ManagerRevision == nil || *manager.ManagerRevision != 1 {
		t.Fatalf("Manager failed to reconnect: %+v", manager)
	}

	grant := func(workspaceID, providerID string, enabled bool) {
		t.Helper()
		f.want(200, "PUT", "/admin/workspaces/"+workspaceID+"/provider-grants/"+providerID,
			testAdmin, "", map[string]bool{"enabled": enabled})
	}
	eligible := func(workspaceID string, want [][2]string) {
		t.Helper()
		out := f.want(200, "GET", "/admin/workspaces/"+workspaceID+"/models", testAdmin, "", nil)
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
	eligible("ws-notes", nil)
	for workspaceID, providers := range frozen.Grants {
		for _, id := range providers {
			grant(workspaceID, id, true)
		}
	}
	for workspaceID, models := range frozen.Eligible["before"] {
		eligible(workspaceID, models)
	}

	f.want(200, "PUT", providerAdminPath+"/atlas", testAdmin, "", settings("atlas", 1, false, false))
	eligible("ws-notes", [][2]string{{"boreal", "summary-v1"}})
	eligible("ws-records", nil)
	f.want(200, "PUT", providerAdminPath+"/atlas", testAdmin, "", settings("atlas", 2, true, false))
	if _, err := db.Exec(`UPDATE gateway_providers SET available_until=now()-interval '1 second' WHERE id='boreal'`); err != nil {
		t.Fatal(err)
	}
	eligible("ws-notes", [][2]string{{"atlas", "summary-v1"}})
	syncProvider("boreal")
	eligible("ws-notes", frozen.Eligible["before"]["ws-notes"])
	for provider, rate := range map[string]string{"atlas": "2", "boreal": "3"} {
		for _, model := range listProviderModels(provider) {
			if model.ModelID == "summary-v1" {
				ea5Price(t, f, model, routeGateway, primaryModelRoute, "TWD", "", 1, time.Now().Add(-time.Hour), rate, rate, 5)
			}
		}
	}

	node := stNodeWithReady(f, "provider-worker", routeGateway, []string{"summary-v1"},
		NodeProject{WorkspaceID: "ws-notes", ProjectID: "pr-notes"}, NodeProject{WorkspaceID: "ws-records", ProjectID: "pr-records"})
	doModelCall := func(status int, work assignment, id string) wireResponse {
		t.Helper()
		return f.want(status, "POST", "/nodes/provider-worker/attempts/"+work.AttemptID+"/model", node, "",
			modelCall{Version: work.LeaseVersion, RequestID: id, Request: json.RawMessage(`{"messages":[{"role":"user","content":"fixture"}]}`)})
	}

	// Both models are available. The fixed binding selects Boreal.
	if _, err := stSubmitTask(t, g, notesKey, "backup", "work", frozen.Bindings["backup"], routeGateway, 1, AgentPricing{Kind: "free"}, "manager-task"); err != nil {
		t.Fatal(err)
	}
	managerWork := f.claimLoaded("provider-worker", node, "manager")
	doModelCall(200, managerWork, "manager-call")
	f.finish(200, "provider-worker", node, managerWork, "succeeded", "ref:manager")
	if source.managerCalls.Load() != 1 {
		t.Fatal("Manager did not receive the bound task model")
	}

	// Bind work to Atlas and revoke its grant mid-flight.
	if _, err := stSubmitTask(t, g, notesKey, "summary", "work", frozen.Bindings["summary"], routeGateway, 2, AgentPricing{Kind: "free"}, "atlas-running"); err != nil {
		t.Fatal(err)
	}
	running := f.claimLoaded("provider-worker", node, "before-revoke")
	doModelCall(200, running, "allowed")
	call := modelCall{Version: running.LeaseVersion, RequestID: "reserved-before-revoke",
		Request: json.RawMessage(`{"messages":[{"role":"user","content":"fixture"}]}`)}
	r := httptest.NewRequest("POST", "/v1/nodes/provider-worker/attempts/"+running.AttemptID+"/model", nil)
	r.SetPathValue("node_id", "provider-worker")
	r.SetPathValue("attempt_id", running.AttemptID)
	r.Header.Set("Authorization", "Bearer "+node)
	var prepared *modelDispatch
	var actor principal
	_, err = g.execute(r, gateNode, "model.request", func(op *operation) (reply, error) {
		actor = op.actor
		out, dispatch, err := op.prepareModel(call)
		prepared = dispatch
		return out, err
	})
	if err != nil || prepared == nil {
		t.Fatalf("model reservation before revoke: %v", err)
	}
	queued, err := stSubmitTask(t, g, notesKey, "summary", "work", frozen.Bindings["summary"], routeGateway, 2, AgentPricing{Kind: "free"}, "atlas-queued")
	if err != nil {
		t.Fatal(err)
	}
	grant(frozen.Revoke.WorkspaceID, frozen.Revoke.ProviderID, false)
	if _, _, err := g.dispatchModelRoute(r, call, prepared, actor); err != errPolicy {
		t.Fatalf("stale reservation crossed the dispatch gate: %v", err)
	}
	var state, outcome string
	if err := db.QueryRow(`SELECT state,outcome FROM gateway_model_ledger WHERE attempt_id=$1 AND request_id=$2`,
		running.AttemptID, call.RequestID).Scan(&state, &outcome); err != nil || state != ledgerReleased || outcome != modelNotSent {
		t.Fatalf("revoked hold: %s/%s, %v", state, outcome, err)
	}
	if _, err := stSubmitTask(t, g, notesKey, "summary", "work", frozen.Bindings["summary"], routeGateway, 2, AgentPricing{Kind: "free"}, "post-revoke"); err != errPolicy {
		t.Fatalf("ungranted workspace submission returned %v, want errPolicy", err)
	}
	checkFault(t, doModelCall(403, running, "never-sent"), "policy_denied")
	if source.modelCalls.Load() != 1 {
		t.Fatalf("revocation allowed an additional provider send: %d", source.modelCalls.Load())
	}
	f.claim(204, "provider-worker", node, "after-revoke")
	modelCosts := ea5Costs(t, f, "workspace_id=ws-notes&project_id=pr-notes&source=managed_model")
	if len(modelCosts.ByPriceVersion) != 2 || modelCosts.ByPriceVersion[0].ProviderID != "atlas" ||
		modelCosts.ByPriceVersion[1].ProviderID != "boreal" {
		t.Fatalf("same-name Provider models shared a price aggregate: %+v", modelCosts.ByPriceVersion)
	}
	ea5Value(t, modelCosts.ByPriceVersion[0].EstimatedCost, "6")
	ea5Value(t, modelCosts.ByPriceVersion[1].EstimatedCost, "9")
	var qStatus, qReason string
	if err := db.QueryRow(`SELECT status,reason_code FROM gateway_tasks WHERE id=$1`, queued).Scan(&qStatus, &qReason); err != nil ||
		qStatus != "cancelled" || qReason != "policy_revoked" {
		t.Fatalf("revoked queued work: status=%q reason=%q err=%v", qStatus, qReason, err)
	}
	f.finish(200, "provider-worker", node, running, "cancelled", "")

	// The eligible catalog and the other Workspace still honor their own grants.
	for workspaceID, models := range frozen.Eligible["after"] {
		eligible(workspaceID, models)
	}
	expected, err := stSubmitTask(t, g, recordsKey, "summary", "work", frozen.Bindings["summary"], routeGateway, 1, AgentPricing{Kind: "free"}, "other-workspace")
	if err != nil {
		t.Fatal(err)
	}
	work := f.claimLoaded("provider-worker", node, "other-workspace")
	if work.TaskID != expected {
		t.Fatalf("other Workspace could not claim its task: %+v", work)
	}
	doModelCall(200, work, "other-allowed")
	if source.modelCalls.Load() != 2 {
		t.Fatal("other Workspace could not send a model request")
	}
	f.finish(200, "provider-worker", node, work, "succeeded", "ref:records")

	tx, now, err := g.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: g}
	ref := frozen.Bindings["summary"]
	if err := op.requireProviderModel(Scope{ProjectID: "pr-notes", WorkspaceID: "ws-notes"}, ref); err != errPolicy {
		t.Fatalf("revoked grant requireProviderModel: %v", err)
	}
	if err := op.requireProviderModel(Scope{ProjectID: "pr-unconfirmed", WorkspaceID: "unconfirmed"}, ref); err != errPolicy {
		t.Fatalf("unconfirmed workspace requireProviderModel: %v", err)
	}
	if err := op.requireProviderModel(Scope{ProjectID: "pr-records", WorkspaceID: "ws-records"}, ref); err != nil {
		t.Fatalf("active grant requireProviderModel: %v", err)
	}
	if err := op.requireProviderModel(Scope{ProjectID: "pr-notes", WorkspaceID: "ws-records"}, ref); err != errNotFound {
		t.Fatalf("mismatched scope requireProviderModel: %v", err)
	}
	var count int
	if err := op.row(`SELECT count(*) FROM gateway_audit WHERE action='provider.grant.write'
		AND workspace_id='ws-notes' AND resource_id='atlas' AND reason_code='revoked' AND actor_id<>''`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("revocation audit count %d, error %v", count, err)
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
	if _, err := db.Exec(`UPDATE gateway_providers SET sync_sequence=2 WHERE id='atlas'`); err != nil {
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

package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProviderModelChangeInput(t *testing.T) {
	const valid = `{"preview_id":"p","items":[{"model_id":"org/model","enabled":false,"observed_version":1,"idempotency_key":"k"}]}`
	for _, raw := range []string{valid, strings.Replace(valid, `"enabled":false,`, "", 1), strings.Replace(valid, `"enabled":false`, `"enabled":null`, 1), strings.Replace(valid, `"observed_version":1`, `"observed_version":0`, 1), strings.Replace(valid, `"enabled":false`, `"routes":[],"enabled":false`, 1)} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(raw))
		r.Header.Set("Content-Type", "application/json")
		var body modelApplyRequest
		ok := decode(r, &body, false) == nil && body.validate() == nil
		if ok != (raw == valid) {
			t.Fatalf("unexpected validation for %s", raw)
		}
	}
	var body modelApplyRequest
	if err := json.Unmarshal([]byte(valid), &body); err != nil {
		t.Fatal(err)
	}
	body.Items = append(body.Items, body.Items[0])
	body.Items[1].ModelID = "second"
	if body.validate() == nil {
		t.Fatal("accepted duplicate key")
	}
	body.Items[1].Key = "other"
	if body.validate() != nil {
		t.Fatal("rejected distinct items")
	}
	body.Items[1].ModelID = body.Items[0].ModelID
	if body.validate() == nil {
		t.Fatal("accepted duplicate model")
	}
	if validateModelChanges(nil) == nil || validateModelChanges(make([]modelChange, 101)) == nil {
		t.Fatal("invalid batch size")
	}
}

func TestProviderModelChangeReadiness(t *testing.T) {
	m := modelImpact{Enabled: true, Present: true}
	p := workbenchProvider{ConnectionMode: providerInbound, ConnectionState: "disconnected", Available: true, SyncStatus: "succeeded"}
	if !m.ready(p, true) {
		t.Fatal("inbound requires no session")
	}
	p.ConnectionMode = providerOutbound
	if m.ready(p, true) {
		t.Fatal("disconnected outbound enabled during grace period")
	}
	p.ConnectionState = "connected"
	if !m.ready(p, true) {
		t.Fatal("connected outbound unavailable")
	}
	p.SyncStatus = "failed"
	if m.ready(p, true) || !m.ready(p, false) {
		t.Fatal("stale catalog or direct route misclassified")
	}
	m.Enabled = false
	if !m.ready(p, true) {
		t.Fatal("failed sync blocked disable")
	}
}

func TestProviderModelChangeCoverage(t *testing.T) {
	op := operation{actor: principal{AdminIdentity: AdminIdentity{Assignments: []RoleAssignment{bootstrapAssignment()}}}}
	if !op.fullModelImpactAccess() {
		t.Fatal("missing global coverage")
	}
	for _, action := range []string{workbenchAgentWrite, workbenchSettingsRead, workbenchProviderGrantWrite, workbenchProviderSettingsWrite, workbenchPlatformPolicyWrite} {
		op.actor.actionRevocations = []actionRevocation{{Action: action, Scope: Scope{WorkspaceID: "hidden", ProjectID: fixtureMissing}}}
		if op.fullModelImpactAccess() {
			t.Fatalf("ignored scoped revocation of %s", action)
		}
	}
	op.actor.actionRevocations = nil
	op.actor.Assignments = []RoleAssignment{{Role: workbenchAIManager}}
	if op.fullModelImpactAccess() {
		t.Fatal("reader has full access")
	}
}

const modelChangeAdmin = testAdminPrefix + workbenchSuperadmin + "|"

func TestPostgresProviderModelChangeImpact(t *testing.T) {
	s := newOutboundScenario(t)
	f := s.f
	const path = providerAdminPath + "/boreal/model-changes/"
	const reader = testAdminPrefix + workbenchAIManager + "|"
	body := map[string]any{"items": []any{map[string]any{"model_id": "summary-v1", "enabled": false}}}
	f.want(403, "POST", path+"preview", testAdmin, "", body)
	f.want(403, "POST", path+"preview", f.workspaceAdmin("pw01-team-a"), "", body)
	f.want(403, "POST", path+"apply", reader, "", body)
	partial := unpack[modelPreview](t, f.want(200, "POST", path+"preview", reader, "", body)).Items[0]
	if partial.Complete || partial.CanApply || len(partial.Dependencies) != 1 || partial.Dependencies[0].Kind != "grant" {
		t.Fatalf("hidden impact leaked: %+v", partial)
	}
	preview := unpack[modelPreview](t, f.want(200, "POST", path+"preview", modelChangeAdmin, "", body))
	m := preview.Items[0]
	if !m.CanApply || !m.Complete || len(m.Dependencies) != 4 || m.Dependencies[0].AgentID != "pw01-backup" || m.Dependencies[1].ProjectID != fixturePw01Alpha || m.Dependencies[3].UserID != "alice" {
		t.Fatalf("impact: %+v", m)
	}
	req := modelApplyRequest{ID: preview.ID, Items: []modelApplyItem{{modelChange: modelChange{ModelID: m.ModelID, Enabled: &m.Enabled}, ObservedVersion: m.ObservedVersion, Key: "one"}}}
	f.want(200, "PUT", "/admin/workspaces/pw01-team-a/provider-grants/boreal", testAdmin, "", map[string]bool{"enabled": false})
	got := unpack[map[string][]modelChangeResult](t, f.want(200, "POST", path+"apply", modelChangeAdmin, "", req))["items"][0]
	if got.Reason != "impact_changed" {
		t.Fatalf("revoked grant: %+v", got)
	}
	f.grantProvider("pw01-team-a", "boreal")
	got = unpack[map[string][]modelChangeResult](t, f.want(200, "POST", path+"apply", modelChangeAdmin, "", req))["items"][0]
	if got.Reason != "impact_changed" {
		t.Fatalf("reused invalid preview: %+v", got)
	}
	for _, action := range []string{workbenchAgentWrite, workbenchSettingsRead} {
		f.revokeFixtureAction(s.db, "test-superadmin-", action, Scope{WorkspaceID: "pw01-team-a", ProjectID: fixturePw01Alpha})
	}
	hidden := f.want(200, "POST", path+"preview", modelChangeAdmin, "", body)
	if strings.Contains(string(hidden.body), fixturePw01Alpha) || strings.Contains(string(hidden.body), "alice") || unpack[modelPreview](t, hidden).Items[0].Complete {
		t.Fatal("revoked project leaked")
	}
	got = unpack[map[string][]modelChangeResult](t, f.want(200, "POST", path+"apply", modelChangeAdmin, "", req))["items"][0]
	if got.Status != "not_executed" || got.Reason != "forbidden" {
		t.Fatalf("ignored revocation: %+v", got)
	}
	if got := s.provider.open(2, 4, 0, s.provider.token); got.code != 400 {
		t.Fatalf("credential echo accepted: %d", got.code)
	}
}

func TestPostgresProviderModelChangeBatch(t *testing.T) {
	f := postgresFixture(t)
	db := f.releaseDB()
	seedScope(t, db, "team", fixtureApp)
	for _, model := range []string{"a", "b", "c"} {
		seedConsumerModel(t, db, "team", ProviderModelRef{ProviderID: "atlas", ModelID: model})
	}
	const base = providerAdminPath + "/atlas"
	const path = base + "/model-changes/"
	off, on := false, true
	preview := func(items ...modelChange) modelApplyRequest {
		t.Helper()
		p := unpack[modelPreview](t, f.want(200, "POST", path+"preview", modelChangeAdmin, "", map[string]any{"items": items}))
		req := modelApplyRequest{ID: p.ID}
		for i, m := range p.Items {
			req.Items = append(req.Items, modelApplyItem{modelChange: items[i], ObservedVersion: m.ObservedVersion, Key: p.ID + "-" + m.ModelID})
		}
		return req
	}
	apply := func(req modelApplyRequest) []modelChangeResult {
		t.Helper()
		return unpack[map[string][]modelChangeResult](t, f.want(200, "POST", path+"apply", modelChangeAdmin, "", req))["items"]
	}
	put := func(model string, enabled bool) {
		f.want(200, "PUT", base+"/models/"+model, testAdmin, "", map[string]bool{"enabled": enabled})
	}
	put("b", false)
	req := preview(modelChange{"a", &off}, modelChange{"b", &on}, modelChange{"c", &off})
	put("c", false)
	put("c", true)
	req.Items = append(req.Items, modelApplyItem{modelChange: modelChange{"missing", &off}, ObservedVersion: 1, Key: "other"})
	got := apply(req)
	if len(got) != 4 || got[0].Status != "succeeded" || got[0].Version != 2 || got[1].Reason != "model_unavailable" || got[2].Reason != "version_conflict" || got[3].Status != "not_executed" {
		t.Fatalf("partial batch: %+v", got)
	}
	releaseExec(t, db, `UPDATE gateway_providers SET sync_status='succeeded' WHERE id='atlas'`)
	retry := req
	retry.Items = req.Items[1:2]
	if result := apply(retry)[0]; result.Status != "succeeded" || result.Replayed {
		t.Fatalf("retry: %+v", result)
	}
	req.Items = req.Items[:1]
	releaseExec(t, db, `UPDATE gateway_model_changes SET expires_at=now()-interval '1 minute' WHERE preview_id=$1`, req.ID)
	if result := apply(req)[0]; !result.Replayed || result.Version != 2 {
		t.Fatalf("receipt: %+v", result)
	}
	req.Items[0].Enabled = &on
	if result := apply(req)[0]; result.Reason != "idempotency_conflict" {
		t.Fatalf("changed replay: %+v", result)
	}
	stale := preview(modelChange{"a", &on})
	releaseExec(t, db, `UPDATE gateway_model_changes SET expires_at=now()-interval '1 minute' WHERE preview_id=$1`, stale.ID)
	if result := apply(stale)[0]; result.Reason != "preview_expired" {
		t.Fatalf("expired preview: %+v", result)
	}
	concurrent := preview(modelChange{"a", &on})
	replies := make(chan wireResponse, 2)
	for range 2 {
		go func() {
			res, err := f.exchange("POST", path+"apply", modelChangeAdmin, "", concurrent)
			if err != nil {
				t.Error(err)
			}
			replies <- res
		}()
	}
	replayed := 0
	for range 2 {
		res := <-replies
		if res.code != 200 {
			t.Fatalf("concurrent HTTP %d", res.code)
		}
		item := unpack[map[string][]modelChangeResult](t, res)["items"][0]
		if item.Status != "succeeded" || item.Version != 3 {
			t.Fatalf("concurrent: %+v", item)
		}
		if item.Replayed {
			replayed++
		}
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='provider.model.apply' AND request_id=$1`, concurrent.Items[0].Key).Scan(&count); err != nil || count != 1 || replayed != 1 {
		t.Fatalf("audit=%d replay=%d err=%v", count, replayed, err)
	}
}

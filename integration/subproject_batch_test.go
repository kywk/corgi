package integration

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/whippet/corgi/internal/gateway"
)

type spBatchRow struct {
	Index     *int
	ProjectID string
	Result    *struct {
		Revision             int
		PreviewHash, AuditID string
		Activated            *bool
	}
	Error *struct{ Code, Message string }
}

func spBatchCall(t *testing.T, owner api, items []object, id string) (string, []spBatchRow) {
	t.Helper()
	return spBatchIn(t, owner, workspace, items, id)
}
func spBatchIn(t *testing.T, owner api, w string, items []object, id string) (string, []spBatchRow) {
	t.Helper()
	body := object{"items": items}
	path := "/preview"
	if id != "" {
		path = "/apply"
		body["batchId"] = id
	}
	out := readJSON[struct {
		BatchID string
		Results []spBatchRow
	}](t, owner.want(t, 200, "POST", spBindingsPath(w)+path, body))
	if out.BatchID == "" || id != "" && id != out.BatchID || len(out.Results) != len(items) {
		t.Fatal("invalid batch envelope")
	}
	for i, row := range out.Results {
		if row.Index == nil || *row.Index != i || row.ProjectID != items[i]["projectId"] || (row.Result == nil) == (row.Error == nil) {
			t.Fatalf("invalid result row %d", i)
		}
		if row.Error != nil && (row.Error.Code == "" || row.Error.Message == "") {
			t.Fatalf("missing error details at %d", i)
		}
	}
	return out.BatchID, out.Results
}

func spBatchPreview(t *testing.T, owner api, items []object) string {
	t.Helper()
	id, rows := spBatchCall(t, owner, items, "")
	for i, row := range rows {
		if row.Result == nil || row.Result.PreviewHash == "" || row.Result.Revision != items[i]["revision"] || row.Result.Activated == nil || *row.Result.Activated {
			t.Fatalf("unexpected preview %d: %+v %+v", i, row.Result, row.Error)
		}
		items[i]["previewHash"] = row.Result.PreviewHash
	}
	return id
}

func TestSubprojectAC13Batch(t *testing.T) {
	f := newSPExecutionFixture(t)
	f.owner.want(t, 200, "PATCH", "/v1/admin/workspaces/"+workspace+"/access-clients/"+spSource+"/subproject-policy", object{"revision": 1, "rateLimit": 20})
	const revoked, stale = 3, 12
	items := make([]object, 20)
	children := make([]project, len(items))
	for i := range items {
		p := f.create(t, fmt.Sprintf("batch-%02d", i))
		children[i] = p
		f.hosts = append(f.hosts, fixtureResourceHost(p, spWorker(p), "gateway"))
	}
	// Share one Gateway and connection pool for all twenty worker approvals.
	h := openHarness(t, f.h.cfg, "", f.hosts...)
	f.owner = spControlAdmins(t, h.cfg, f.hosts...)("owner")
	for i, p := range children {
		policy := fixturePolicy(p.pool, []string{modelID}, nil)
		h.admin.want(t, 200, "PUT", projectPath(workspace, p.id)+"/policy", object{"expected_version": 1, "limits": policy, "policy": policy})
		h.assignAgent(t, p, "writer")
		h.assignAgent(t, p, "reviewer")
		h.publish(t, p, "writer", "reviewer")
		f.workers[p.id] = registerGatewayFixtureNode(t, h, p, spWorker(p))
		items[i] = object{"projectId": p.id, "revision": 1, "activate": i != 0, "bindings": []object{f.proposal(t, p, "writer", "writer", true)}}
	}
	f.renew(t)
	batch := spBatchPreview(t, f.owner, items)
	// Exercise both mutations through the Gateway after all snapshots exist.
	f.mutate(t, `INSERT INTO gateway_admin_actors(id,issuer,subject) VALUES('owner','fixture','owner')`)
	revoke := func(on bool) {
		f.h.admin.want(t, 204, "PUT", "/v1/admin/actors/owner/grant-revocations", object{"permission": "binding.manage", "scope": gateway.Scope{WorkspaceID: workspace, ProjectID: children[revoked].id}, "revoked": on, "reason": "AC13"})
	}
	revoke(true)
	f.configure(t, children[stale], "reviewer", "reviewer", false)
	_, rows := spBatchCall(t, f.owner, items, batch)
	for i, row := range rows {
		outcome := "ok"
		revision, pins, enabled := 2, 1, 1
		if i == 0 {
			enabled = 0
		}
		switch i {
		case revoked:
			outcome, revision, pins, enabled = "project_inaccessible", 1, 0, 0
		case stale:
			outcome, enabled = "revision_conflict", 0
		}
		if outcome == "ok" {
			if row.Result == nil || row.Result.AuditID == "" || row.Result.Revision != revision || row.Result.Activated == nil || *row.Result.Activated != (enabled == 1) {
				t.Fatalf("apply %d: %+v %+v", i, row.Result, row.Error)
			}
		} else if row.Error == nil || row.Error.Code != outcome {
			t.Fatalf("apply %d: want %s, got %+v", i, outcome, row.Error)
		}
		spBatchState(t, f, row.ProjectID, revision, pins, enabled)
		var matches int
		var auditID string
		err := f.db.QueryRowContext(t.Context(), `SELECT count(*),coalesce(max(id)::text,'') FROM gateway_audit
 WHERE workspace_id=$1 AND project_id=$2 AND resource_id=$2 AND actor_id='owner' AND action='subproject.bindings.apply'
 AND outcome=$3 AND request_id=$4 AND strpos(reason,$4)>0 AND ($3<>'ok' OR (previous_revision=1 AND revision=2))`, workspace, row.ProjectID, outcome, batch).Scan(&matches, &auditID)
		if err != nil || matches != 1 || row.Result != nil && row.Result.AuditID != auditID {
			t.Fatalf("audit mismatch %d: count=%d err=%v", i, matches, err)
		}
	}
	t.Log("20 rows reconciled: 18 applied, 1 revoked, 1 revision conflict")
	revoke(false)
	// Restoring access does not revive a failed confirmation.
	_, old := spBatchCall(t, f.owner, []object{items[revoked]}, batch)
	if old[0].Error == nil || old[0].Error.Code != "revision_conflict" {
		t.Fatal("reused failed preview")
	}
	retry := []object{items[revoked], items[stale]}
	retry[1]["revision"] = 2
	for _, item := range retry {
		delete(item, "previewHash")
	}
	next := spBatchPreview(t, f.owner, retry)
	if next == batch {
		t.Fatal("retry reused batch ID")
	}
	_, retried := spBatchCall(t, f.owner, retry, next)
	for i, row := range retried {
		if row.Result == nil || row.Result.Revision != i+2 {
			t.Fatalf("retry %d: %+v", i, row.Error)
		}
		spBatchState(t, f, row.ProjectID, i+2, i+1, 1)
	}
	var total, successful int
	if err := f.db.QueryRowContext(t.Context(), `SELECT count(*),count(*) FILTER(WHERE outcome='ok') FROM gateway_audit
 WHERE action='subproject.bindings.apply' AND request_id=$1`, next).Scan(&total, &successful); err != nil || total != 2 || successful != 2 {
		t.Fatalf("retry audits %d/%d: %v", successful, total, err)
	}
	for i, p := range children {
		if i != revoked && i != stale {
			spBatchState(t, f, p.id, 2, 1, min(i, 1))
		}
	}
}

func spBatchState(t *testing.T, f *spExecutionFixture, id string, revision, pins, enabled int) {
	t.Helper()
	var rev, count, on int
	var activated, active bool
	err := f.db.QueryRowContext(t.Context(), `SELECT s.revision,s.activated,p.status='active',count(x.binding_id),
 count(*) FILTER(WHERE b.status='enabled' AND b.is_default)
 FROM gateway_subprojects s JOIN gateway_projects p ON (p.workspace_id,p.id)=(s.workspace_id,s.project_id)
 LEFT JOIN gateway_subproject_bindings x ON (x.workspace_id,x.project_id)=(s.workspace_id,s.project_id)
 LEFT JOIN gateway_binding_revisions b ON (b.workspace_id,b.project_id,b.access_client_id,b.binding_id,b.revision)=
 (x.workspace_id,x.project_id,x.local_access_client_id,x.binding_id,x.binding_revision)
 WHERE s.workspace_id=$1 AND s.project_id=$2 GROUP BY s.revision,s.activated,p.status`, workspace, id).Scan(&rev, &activated, &active, &count, &on)
	if err != nil || rev != revision || count != pins || on != enabled || active != (enabled > 0) || activated != active {
		t.Fatalf("project %s: rev=%d pins=%d enabled=%d activated=%t active=%t err=%v", id, rev, count, on, activated, active, err)
	}
}

func TestSubprojectBatchConfirmation(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "confirmation")
	f.prepare(t, p, "writer")
	app, err := gateway.OpenWithAdmin(gateway.WithEventLoopbackHTTP(t.Context()), f.h.cfg, gateway.AdminConfig{AgentResourcePolicyHostApprovals: f.hosts, Identity: func(*http.Request) (gateway.AdminIdentity, error) {
		return gateway.AdminIdentity{Actor: gateway.Actor{Kind: "human", ID: "second"}, Assignments: []gateway.RoleAssignment{{ID: "second", Role: "workspace admin", Scope: gateway.Scope{WorkspaceID: workspace}}}}, nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	s := httptest.NewTLSServer(app.Handler())
	defer s.Close()
	other := api{base: s.URL, client: s.Client()}
	item := object{"projectId": p.id, "revision": 1, "activate": true, "bindings": []object{f.proposal(t, p, "writer", "writer", true)}}
	items := []object{item}
	anonymous := f.owner
	anonymous.actor = ""
	wantError(t, anonymous, 401, "unauthenticated", "POST", spBindingPath+"/preview", object{"items": items})
	wantError(t, f.h.admin, 403, "forbidden", "POST", spBindingPath+"/preview", object{"items": items})
	id := spBatchPreview(t, f.owner, items)
	conflict := func(a api) {
		t.Helper()
		_, rows := spBatchCall(t, a, items, id)
		if rows[0].Error == nil || rows[0].Error.Code != "revision_conflict" {
			t.Fatalf("unexpected confirmation: %+v", rows[0])
		}
	}
	conflict(other)
	original := id
	id = spBatchPreview(t, f.owner, []object{{"projectId": p.id, "revision": 1, "activate": true, "bindings": []object{}}})
	conflict(f.owner)
	id = original
	item["activate"] = false
	conflict(f.owner)
	spBatchState(t, f, p.id, 1, 0, 0)
	delete(item, "previewHash")
	item["activate"] = true
	id = spBatchPreview(t, f.owner, items)
	_, rows := spBatchCall(t, f.owner, items, id)
	if rows[0].Result == nil {
		t.Fatalf("apply: %+v", rows[0].Error)
	}
	conflict(f.owner)
	spBatchState(t, f, p.id, 2, 1, 1)
}

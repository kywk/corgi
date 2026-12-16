package integration

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

const spCollection = "/v1/projects/testing/subprojects"

func spGrantPath(p project) string { return projectPath(workspace, p.id) + "/subproject-access" }

func (f *spExecutionFixture) creatorGrant(t *testing.T, p project) object {
	t.Helper()
	page := readJSON[struct{ Grants []object }](t, f.owner.want(t, 200, "GET", spGrantPath(p), nil))
	for _, g := range page.Grants {
		if g["accessClient"] == spSource && g["sourceWorkspaceId"] == workspace && g["derived"] == true && g["projectId"] == p.id && g["grantId"] != "" {
			return g
		}
	}
	t.Fatal("missing derived grant")
	return nil
}

func spGrantChange(g object, independent, deny, rename, archive bool) object {
	return object{"revision": g["revision"], "independent": independent, "denied": deny, "rename": rename, "archive": archive, "reason": "integration review"}
}

func (f *spExecutionFixture) changeGrant(t *testing.T, p project, g object, change object) object {
	t.Helper()
	path := spGrantPath(p) + "/" + g["grantId"].(string)
	got := readJSON[object](t, f.owner.want(t, 200, "PATCH", path, change))
	spCheckFields(t, got, object{"grantId": g["grantId"], "revision": g["revision"].(float64) + 1, "independent": change["independent"], "denied": change["denied"], "rename": change["rename"], "archive": change["archive"]})
	return got
}

func TestSubprojectAC10Governance(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "private")
	sibling := f.create(t, "derived")
	f.enable(t, p, "writer")
	pin := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	g := f.creatorGrant(t, p)
	change := spGrantChange(g, true, false, false, false)
	path := spGrantPath(p) + "/" + g["grantId"].(string)
	as := spControlAdmins(t, f.h.cfg)
	as("reader").want(t, 403, "PATCH", path, change)
	as("outside").want(t, 404, "GET", spGrantPath(p), nil)
	g = f.changeGrant(t, p, g, change)
	wantError(t, f.owner, 409, "revision_conflict", "PATCH", path, change)
	admin := f.h.admin
	parent := projectPath(workspace, f.parent.id)
	f.owner.want(t, 200, "PATCH", parent+"/subproject-policy", object{"revision": 2, "accessClient": spSource, "createSubproject": false})
	rotated := readJSON[consumerEventKey](t, admin.want(t, 201, "POST", workspaceKeys(workspace)+"/"+f.lineage+"/rotate", object{"revision": admin.revision(t, workspace), "overlapDays": 1}))
	f.caller.token = rotated.Token
	f.caller.want(t, 200, "GET", spDetail(sibling), nil)
	g = f.changeGrant(t, p, g, spGrantChange(g, true, true, false, false))
	f.caller.want(t, 404, "GET", spDetail(p), nil)
	f.reject(t, p, pin, "denied-even-with-both")
	for _, target := range []string{"writer", "team"} {
		f.caller.want(t, 404, "POST", p.agentPath(target)+"/a2a", object{"jsonrpc": "2.0", "id": 1, "method": "SendMessage", "params": noteMessage("denied")})
		f.caller.want(t, 404, "POST", p.httpPath(target)+"/message:send", noteMessage("denied"))
	}
	batch := spCollection + "/status-query"
	query := func(ids []string) object { return object{"externalProjectIds": ids} }
	for _, ids := range [][]string{{}, {"bad/id"}, strings.Split(strings.Repeat("x", 101), "")} {
		wantError(t, f.caller, 400, "invalid_request", "POST", batch, query(ids))
	}
	result := readJSON[struct{ Results []object }](t, f.caller.want(t, 200, "POST", batch, query([]string{"derived", "private", "missing", "derived"})))
	if len(result.Results) != 4 {
		t.Fatal("lost batch rows")
	}
	for i, row := range result.Results {
		expect(t, "batch index", row["index"], any(float64(i)))
		if i == 0 || i == 3 {
			expect(t, "visible child", row["subproject"].(map[string]any)["id"], any(sibling.id))
		} else if !reflect.DeepEqual(row, object{"index": float64(i), "error": map[string]any{"code": "project_inaccessible", "message": "Project inaccessible"}}) {
			t.Fatalf("information leak: %+v", row)
		}
	}
	g = f.changeGrant(t, p, g, spGrantChange(g, true, false, false, false))
	impact := readJSON[struct{ Results []object }](t, f.owner.want(t, 200, "GET", parent+"/subproject-access/impact?accessClient="+spSource, nil))
	if len(impact.Results) != 2 {
		t.Fatal("missing revocation impact")
	}
	for _, row := range impact.Results {
		spCheckFields(t, row, object{"derived": true, "independent": row["projectId"] == p.id, "denied": false})
	}
	admin.want(t, 200, "PUT", "/v1/admin/workspaces/"+workspace+"/access-clients/"+spSource, object{"name": spSource, "enabled": true, "revision": admin.revision(t, workspace), "grants": []object{}})
	f.caller.want(t, 404, "GET", spCollection, nil)
	f.caller.want(t, 404, "GET", spRoot(sibling)+"/availability", nil)
	f.caller.want(t, 200, "GET", spRoot(p)+"/availability", nil)
	id := f.send(t, p, pin, "independent")
	f.finish(t, p, id)
	task := p.httpPath("writer") + "/tasks/" + id
	f.caller.want(t, 200, "GET", task, nil)
	admin.want(t, 200, "PATCH", workspaceKeys(workspace)+"/"+f.lineage, object{"revision": admin.revision(t, workspace), "grants": []object{}})
	f.caller.want(t, 404, "GET", task, nil)
	f.caller.want(t, 404, "GET", spRoot(p)+"/availability", nil)
	f.changeGrant(t, p, g, spGrantChange(g, false, false, false, false))
	f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1, Receipts: 1})
}

func TestSubprojectAC11ArchiveSettlement(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "history")
	f.enable(t, p, "writer")
	pin := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	parent := projectPath(workspace, f.parent.id)
	archive := object{"status": "archived", "reason": "integration end"}
	wantError(t, f.owner, 409, "invalid_state", "PUT", parent+"/status", archive)
	g := f.creatorGrant(t, p)
	detail := func() object { return readJSON[object](t, f.caller.want(t, 200, "GET", spDetail(p), nil)) }
	rev := detail()["revision"]
	rename := object{"revision": rev, "name": "更新後"}
	f.caller.want(t, 403, "PATCH", spDetail(p), rename)
	f.caller.want(t, 403, "POST", spDetail(p)+"/archive", object{"revision": rev, "reason": "closed"})
	f.changeGrant(t, p, g, spGrantChange(g, false, false, true, true))
	renamed := readJSON[object](t, f.caller.want(t, 200, "PATCH", spDetail(p), rename))
	wantError(t, f.caller, 409, "revision_conflict", "PATCH", spDetail(p), rename)
	create := spControlCase{Body: object{"externalProjectId": "history", "name": "history"}, Headers: map[string]string{"Idempotency-Key": "create-history"}}
	replay := create.post(t, f.caller, spCollection, 200, "")
	spCheckFields(t, replay, object{"id": p.id, "name": "更新後", "revision": renamed["revision"]})
	create.Headers["Idempotency-Key"] = "different"
	create.post(t, f.caller, spCollection, 409, "external_project_id_conflict")
	id := f.send(t, p, pin, "before-archive")
	node := f.workers[p.id]
	work := claimFixtureTask(t, node, spWorker(p), id)
	f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1, Reservations: 1})
	body := object{"revision": renamed["revision"], "reason": "closed"}
	for range 2 {
		got := readJSON[object](t, f.caller.want(t, 200, "POST", spDetail(p)+"/archive", body))
		spCheckFields(t, got, object{"id": p.id, "status": "ARCHIVED", "revision": renamed["revision"].(float64) + 1})
	}
	view := readJSON[spAdminView](t, f.owner.want(t, 200, "GET", parent+"/subprojects", nil))
	expect(t, "released quota", view.ActiveCount, 0)
	create.post(t, f.caller, spCollection, 409, "invalid_state")
	f.reject(t, p, pin, "after-archive")
	finishFixtureTask(t, node, spWorker(p), work, "succeeded")
	task := fmt.Sprintf("%s/tasks/%s", p.httpPath("writer"), id)
	f.caller.want(t, 200, "GET", task, nil)
	f.other.want(t, 404, "GET", task, nil)
	f.owner.want(t, 200, "PUT", parent+"/status", archive)
	f.caller.want(t, 200, "GET", task, nil)
	f.verifyTask(t, p, pin, id, gatewayProviderID)
	f.checkCounts(t, p, spExecutionCounts{Tasks: 1, Dispatches: 1, Receipts: 1})
	assertTaskCharge(t, f.h.admin, id, 1, priceMinor, priceCurrency)
}

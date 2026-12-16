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
	g = f.changeGrant(t, p, g, spGrantChange(g, false, false, true, true))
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
	queued := f.send(t, p, pin, "queued-before-archive")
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
	f.finish(t, p, queued)
	assertTaskCharge(t, f.h.admin, queued, 1, priceMinor, priceCurrency)
	task := fmt.Sprintf("%s/tasks/%s", p.httpPath("writer"), id)
	f.caller.want(t, 200, "GET", task, nil)
	f.other.want(t, 404, "GET", task, nil)
	f.owner.want(t, 200, "PUT", parent+"/status", archive)
	history := readJSON[struct {
		ContextID string
		Artifacts []struct {
			Parts []struct{ Data struct{ Summary string } }
		}
	}](t, f.caller.want(t, 200, "GET", task, nil))
	if history.ContextID == "" || len(history.Artifacts) != 1 || len(history.Artifacts[0].Parts) != 1 || history.Artifacts[0].Parts[0].Data.Summary != "fixture result" {
		t.Fatal("lost original context or artifact")
	}
	wantError(t, f.owner, 409, "invalid_state", "PATCH", spGrantPath(p)+"/"+g["grantId"].(string), spGrantChange(g, true, false, false, false))
	f.changeGrant(t, p, g, spGrantChange(g, false, true, false, false))
	f.caller.want(t, 404, "GET", task, nil)
	f.verifyTask(t, p, pin, id, gatewayProviderID)
	f.checkCounts(t, p, spExecutionCounts{Tasks: 2, Dispatches: 2, Receipts: 2})
	assertTaskCharge(t, f.h.admin, id, 1, priceMinor, priceCurrency)
}

// A second source may approve the same name. Neither the declaration,
// the publication pin nor the principal can be borrowed from the creator.
func TestSubprojectAC10IndependentSource(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "shared")
	f.enable(t, p, "writer")
	original := f.state(t, p, "PARTIALLY_AVAILABLE", 1, 1, "writer", "reviewer")["writer"]
	parent := f.parent
	parent.consumer = f.other
	f.h.assignDefault(t, parent, "writer")
	add := spGrantChange(object{"revision": 2}, true, false, false, false)
	add["accessClient"], add["sourceWorkspaceId"] = "ac_audit", otherWorkspace
	wantError(t, f.owner, 404, "project_inaccessible", "POST", spGrantPath(p), add)
	add["sourceWorkspaceId"] = workspace
	grant := readJSON[object](t, f.owner.want(t, 200, "POST", spGrantPath(p), add))
	spCheckFields(t, grant, object{"independent": true, "derived": false, "accessClient": "ac_audit"})
	peer := &spExecutionFixture{caller: f.other, parent: f.parent, db: f.db, workers: f.workers, h: f.h}
	peer.state(t, p, "PENDING_CONFIGURATION", 0, 0, "writer")
	peer.reject(t, p, original, "borrowed")
	peer.caller.want(t, 403, "PATCH", spDetail(p), object{"name": "replace", "revision": 3})
	body := object{"projectId": p.id, "accessClient": "ac_audit", "revision": 3, "bindings": []object{f.proposal(t, p, "writer", "writer", true)}}
	preview := func() {
		delete(body, "previewHash")
		out := readJSON[object](t, f.owner.want(t, 200, "POST", spBindingPath+"/preview", body))
		body["previewHash"] = out["previewHash"]
	}
	preview()
	grant = f.changeGrant(t, p, grant, spGrantChange(grant, true, true, false, false))
	wantError(t, f.owner, 404, "project_inaccessible", "POST", spBindingPath+"/apply", body)
	grant = f.changeGrant(t, p, grant, spGrantChange(grant, true, false, false, false))
	wantError(t, f.owner, 409, "revision_conflict", "POST", spBindingPath+"/apply", body)
	preview()
	f.owner.want(t, 200, "POST", spBindingPath+"/apply", body)
	pin := peer.state(t, p, "AVAILABLE", 1, 1, "writer")["writer"]
	if pin.BindingID == original.BindingID {
		t.Fatal("shared private binding")
	}
	peer.reject(t, p, original, "borrowed-after")
	id := peer.send(t, p, pin, "own")
	peer.finish(t, p, id)
	f.caller.want(t, 404, "GET", p.httpPath("writer")+"/tasks/"+id, nil)
	peer.caller.want(t, 200, "GET", p.httpPath("writer")+"/tasks/"+id, nil)
	f.changeGrant(t, p, grant, spGrantChange(grant, false, false, false, false))
	peer.caller.want(t, 404, "GET", p.httpPath("writer")+"/tasks/"+id, nil)
	f.finish(t, p, f.send(t, p, original, "creator"))
	f.checkCounts(t, p, spExecutionCounts{Tasks: 2, Dispatches: 2, Receipts: 2})
}

func TestSubprojectAC11ConcurrentControl(t *testing.T) {
	f := newSPExecutionFixture(t)
	p := f.create(t, "parallel")
	grant := f.creatorGrant(t, p)
	f.changeGrant(t, p, grant, spGrantChange(grant, false, false, true, true))
	peer := openHarness(t, f.h.cfg, "", f.hosts...).serviceKey(f.token)
	type result struct {
		response
		err error
	}
	race := func(method, path string, left, right object) [2]response {
		t.Helper()
		start := make(chan struct{})
		done := make(chan result, 2)
		for i, a := range []api{peer, f.caller} {
			go func() {
				<-start
				response, err := a.request(t.Context(), method, path, []object{left, right}[i])
				done <- result{response, err}
			}()
		}
		close(start)
		var out [2]response
		for i := range out {
			r := <-done
			if r.err != nil {
				t.Fatal(r.err)
			}
			out[i] = r.response
		}
		return out
	}
	changes := race("PATCH", spDetail(p), object{"revision": 1, "name": "A"}, object{"revision": 1, "name": "B"})
	if changes[0].status != 200 {
		changes[0], changes[1] = changes[1], changes[0]
	}
	expect(t, "one rename", changes[0].status, 200)
	expect(t, "rejected stale rename", changes[1].status, 409)
	conflict := readJSON[struct{ Error struct{ Code string } }](t, changes[1])
	expect(t, "conflict code", conflict.Error.Code, "revision_conflict")
	name := readJSON[struct{ Name string }](t, changes[0]).Name
	if name != "A" && name != "B" {
		t.Fatal("lost rename")
	}
	body := object{"revision": 2, "reason": "concurrent closure"}
	for _, r := range race("POST", spDetail(p)+"/archive", body, body) {
		expect(t, "archive replay", r.status, 200)
		spCheckFields(t, readJSON[object](t, r), object{"name": name, "revision": float64(3), "status": "ARCHIVED"})
	}
	for _, action := range []string{"subproject.rename", "subproject.archive"} {
		var writes int
		if err := f.db.QueryRowContext(t.Context(), `SELECT count(*) FROM gateway_audit WHERE resource_id=$1 AND action=$2 AND outcome='ok' AND revision=previous_revision+1`, p.id, action).Scan(&writes); err != nil {
			t.Fatal(err)
		}
		expect(t, action, writes, 1)
	}
}

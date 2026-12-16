package gateway

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestSP31Lifecycle(t *testing.T) {
	g := keyFixture(t)
	g.subprojectRoutes()
	const route = "/v1/admin/workspaces/{workspace_id}/projects/{project_id}"
	g.route("PUT "+route+"/availability", workbenchProjectWrite, "project.availability.update", projectAvailability)
	g.route("PUT "+route+"/status", workbenchProjectWrite, "project.status.update", setProjectStatus)
	const admin = "/v1/admin/workspaces/one/projects/"
	const parent = "/v1/projects/alpha/subprojects"
	const create = `{"externalProjectId":"WS-001","name":"原名"}`
	const next = `{"externalProjectId":"WS-002","name":"次案"}`
	const rename = `{"revision":1,"name":"更名"}`
	const archive = `{"revision":2,"reason":"完成"}`
	const closeParent = `{"status":"archived","reason":"完成"}`
	const batch = `{"externalProjectIds":["WS-001","hidden","WS-001"]}`
	body := strings.ReplaceAll(keyIssueBody, `"invoke"`, `"discover","invoke"`)
	body = strings.Replace(body, `"read"`, `"discover","read"`, 1)
	token := keyCall(t, g, "alice", "POST", keyPath, body, 201)["token"].(string)
	full := token
	client := resolvePA12(t, g, full, "alpha", "/", nil).accessClientID
	restrictedBody := strings.Replace(keyIssueBody, `"revision":0`, `"revision":1,"accessClient":"`+client+`"`, 1)
	restricted := keyCall(t, g, "alice", "POST", keyPath, restrictedBody, 201)["token"].(string)
	otherBody := strings.Replace(body, `"revision":0`, `"revision":2`, 1)
	other := keyCall(t, g, "alice", "POST", keyPath, otherBody, 201)["token"].(string)
	otherClient := resolvePA12(t, g, other, "alpha", "/", nil).accessClientID
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET create_subproject=true WHERE project_id=$1 AND access_client_id=$2`, projectA, client)
	releaseExec(t, g.db, `UPDATE gateway_projects SET subproject_limit=1 WHERE id=$1`, projectA)
	call := func(method, path, body, key string, want int) crObject {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		r.Header.Set("Content-Type", "application/json")
		if key != "" {
			r.Header.Set("Idempotency-Key", key)
		}
		w := httptest.NewRecorder()
		g.mux.ServeHTTP(w, r)
		var got crObject
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != want {
			t.Fatalf("%s %s got %d want %d error %v", method, path, w.Code, want, got["error"])
		}
		return got
	}
	child := call("POST", parent, create, "first", 201)["id"].(string)
	c := parent + "/" + child
	keyCall(t, g, "alice", "PUT", admin+projectA+"/status", closeParent, 409)
	call("POST", parent, next, "next", 409)
	call("PATCH", c, rename, "", 403)
	call("POST", c+"/archive", archive, "", 403)
	call("PATCH", strings.Replace(c, "alpha", "beta", 1), rename, "", 404)

	for _, bad := range []string{
		`{}`, `{"externalProjectIds":[]}`, `{"externalProjectIds":[1]}`,
		`{"externalProjectIds":["..","a/b"]}`, `{"externalProjectIds":["x"],"extra":true}`,
		`{"externalProjectIds":[` + strings.Repeat(`"x",`, 100) + `"x"]}`,
	} {
		call("POST", parent+"/status-query", bad, "", 400)
	}
	rows := array(call("POST", parent+"/status-query", batch, "", 200), "results")
	if len(rows) != 3 || rows[0].(crObject)["index"] != float64(0) || rows[2].(crObject)["index"] != float64(2) ||
		!reflect.DeepEqual(rows[0].(crObject)["subproject"], rows[2].(crObject)["subproject"]) || rows[0].(crObject)["subproject"].(crObject)["id"] != child {
		t.Fatal(rows)
	}
	hidden := rows[1].(crObject)["error"]
	if !reflect.DeepEqual(hidden, crObject{"code": "project_inaccessible", "message": "Project inaccessible"}) {
		t.Fatal(hidden)
	}
	var unused bool
	if err := g.db.QueryRow("SELECT last_used_at IS NULL FROM gateway_subprojects WHERE project_id=$1", child).Scan(&unused); err != nil || !unused {
		t.Fatalf("status query marked child used: %v", err)
	}
	token = other
	call("PATCH", c, rename, "", 404)
	releaseExec(t, g.db, `INSERT INTO gateway_subproject_access(source_workspace_id,access_client_id,project_id,independent)
 VALUES ('one',$1,$2,true)`, otherClient, child)
	call("PATCH", c, rename, "", 404)
	if err := g.evaluationTx(t.Context(), func(op *operation) error { return op.ensureSubprojectMapping("one", otherClient, child) }); err != nil {
		t.Fatal(err)
	}
	call("PATCH", c, rename, "", 403)
	token = full
	releaseExec(t, g.db, `UPDATE gateway_subproject_access SET denied=true,independent=true,can_rename=true,can_archive=true WHERE project_id=$1 AND access_client_id=$2`, child, client)
	for _, row := range array(call("POST", parent+"/status-query", batch, "", 200), "results") {
		if !reflect.DeepEqual(row.(crObject)["error"], hidden) || len(row.(crObject)) != 2 {
			t.Fatal(row)
		}
	}
	call("PATCH", c, rename, "", 404)
	call("POST", c+"/archive", archive, "", 404)
	call("POST", parent, create, "first", 404)
	releaseExec(t, g.db, `UPDATE gateway_subproject_access SET denied=false WHERE project_id=$1`, child)
	token = restricted
	call("POST", parent+"/status-query", batch, "", 403)
	call("PATCH", c, rename, "", 403)
	call("POST", c+"/archive", archive, "", 403)
	token = full
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET create_subproject=false WHERE project_id=$1`, projectA)
	call("POST", parent, create, "first", 403)
	renamed := call("PATCH", c, rename, "", 200)
	if renamed["name"] != "更名" || renamed["revision"] != float64(2) || renamed["permissions"].(crObject)["archive"] != true {
		t.Fatal(renamed)
	}
	if got := call("PATCH", c, rename, "", 409)["error"].(crObject)["code"]; got != "revision_conflict" {
		t.Fatal(got)
	}
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET create_subproject=true WHERE project_id=$1`, projectA)
	if got := call("POST", parent, create, "first", 200); !reflect.DeepEqual(got, renamed) {
		t.Fatal(got)
	}
	call("POST", parent, create, "other", 409)
	call("POST", parent, strings.Replace(create, "原名", "更名", 1), "other", 200)
	releaseExec(t, g.db, `UPDATE gateway_access_clients SET subproject_rate_limit=1 WHERE NOT subproject_local`)
	call("POST", c+"/archive", `{"reason":"stale","revision":1}`, "", 409)
	closed := call("POST", c+"/archive", archive, "", 200)
	if closed["status"] != "ARCHIVED" || closed["revision"] != float64(3) || closed["permissions"].(crObject)["archive"] != false || closed["permissions"].(crObject)["rename"] != false {
		t.Fatal(closed)
	}
	if !reflect.DeepEqual(closed, call("POST", c+"/archive", archive, "", 200)) {
		t.Fatal("archive replay changed result")
	}
	call("POST", parent, create, "first", 409)
	call("POST", parent, create, "fresh", 409)
	call("POST", parent, next, "next", 429)
	releaseExec(t, g.db, `UPDATE gateway_access_clients SET subproject_rate_limit=2 WHERE NOT subproject_local`)
	child2 := call("POST", parent, next, "next", 201)["id"].(string)
	path := admin + child2 + "/subproject"
	keyCall(t, g, "manager", "PATCH", path, rename, 403)
	for _, foreign := range []string{strings.Replace(path, "/one/", "/two/", 1), admin + projectB + "/subproject"} {
		if got := keyCall(t, g, "alice", "PATCH", foreign, rename, 404)["error"]; !reflect.DeepEqual(got, hidden) {
			t.Fatal(got)
		}
	}
	keyCall(t, g, "alice", "PATCH", path, rename, 200)
	keyCall(t, g, "alice", "POST", path+"/archive", archive, 200)
	keyCall(t, g, "alice", "PUT", admin+projectA+"/status", closeParent, 200)
	var rev int64
	if err := g.db.QueryRow("SELECT availability_revision FROM gateway_workspaces WHERE id='one'").Scan(&rev); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{child, child2, projectA} {
		want := 404
		if id == projectA {
			want = 409
		}
		keyCall(t, g, "alice", "PUT", admin+id+"/availability", fmt.Sprintf(`{"enabled":true,"revision":%d}`, rev), want)
	}
	var count int
	if err := g.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='subproject.archive' AND outcome='ok' AND previous_revision=2 AND revision=3 AND project_id=$1`, projectA).Scan(&count); err != nil || count != 2 {
		t.Fatalf("archive events %d %v", count, err)
	}
}

func TestSP31LifecycleInput(t *testing.T) {
	for _, tc := range []struct{ method, body string }{
		{"PATCH", `{"name":"x","name":"y","revision":1}`},
		{"PATCH", `{"name":"x","revision":1,"enabled":true}`},
		{"PATCH", `{"name":"x","revision":1.1}`},
		{"PATCH", `{"name":"x","revision":9007199254740992}`},
		{"PATCH", `{"name":"\ud800","revision":1}`},
		{"PATCH", `{"reason":"x","revision":1}`},
		{"POST", `{"name":"x","revision":1}`},
		{"POST", `{"reason":" ","revision":1}`},
		{"POST", `{"reason":"done","revision":0}`},
	} {
		r := httptest.NewRequest(tc.method, "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		if _, err := parseSubprojectChange(r); err == nil {
			t.Error(tc)
		}
	}
}

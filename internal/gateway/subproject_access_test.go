package gateway

import (
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
)

const spAccessPatchBody = `{"revision":1,"independent":true,"denied":false,"rename":false,"archive":false,"reason":"review"}`

var spAccessPostBody = `{"sourceWorkspaceId":"one","accessClient":"ac_other",` + spAccessPatchBody[1:]

func TestSpAccessDecode(t *testing.T) {
	for _, tc := range []struct {
		method, body string
		valid        bool
	}{
		{"POST", spAccessPostBody, true},
		{"PATCH", spAccessPatchBody, true},
		{"PATCH", spAccessPostBody, false},
		{"POST", spAccessPatchBody, false},
		{"POST", strings.Replace(spAccessPostBody, "ac_other", "other", 1), false},
		{"PATCH", strings.Replace(spAccessPatchBody, "review", " ", 1), false},
		{"PATCH", strings.Replace(spAccessPatchBody, "1", "0", 1), false},
		{"PATCH", strings.Replace(spAccessPatchBody, `"archive":false,`, "", 1), false},
		{"PATCH", strings.Replace(spAccessPatchBody, "true", "null", 1), false},
		{"PATCH", strings.Replace(spAccessPatchBody, "denied", "Denied", 1), false},
		{"PATCH", strings.Replace(spAccessPatchBody, `"denied"`, `"denied":true,"denied"`, 1), false},
	} {
		r := httptest.NewRequest(tc.method, "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		if _, err := decodeSpAccess(r); (err == nil) != tc.valid {
			t.Errorf("%s %s: %v", tc.method, tc.body, err)
		}
	}
}

func TestSpAccessPostgres(t *testing.T) {
	g := keyFixture(t)
	g.subprojectAccessRoutes()
	releaseExec(t, g.db, `INSERT INTO gateway_access_clients(workspace_id,id,name,enabled)
 VALUES ('one','ac_creator','Creator',true),('one','ac_other','Other',true),('two','ac_other','Other',true),('one','ac_unrelated','Unrelated',true);
 INSERT INTO gateway_access_client_projects(workspace_id,project_id,access_client_id,enabled,actions)
 VALUES ('one','`+projectA+`','ac_creator',true,'{discover}'),('one','`+projectA+`','ac_other',true,'{discover}');
 UPDATE gateway_projects SET status='suspended' WHERE workspace_id='one' AND id='`+projectB+`';
 INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
 VALUES ('one','`+projectB+`','one','`+projectA+`','WS-001','ac_creator')`)
	const base = "/v1/admin/workspaces/one/projects/"
	const path = base + projectB + "/subproject-access"
	const parent = base + projectA + "/subproject-access"
	const impact = parent + "/impact?accessClient="
	call := func(method, path, body string, status int) map[string]any {
		t.Helper()
		return keyCall(t, g, "alice", method, path, body, status)
	}
	count := func(query string, want int) {
		t.Helper()
		var n int
		if err := g.db.QueryRow(query).Scan(&n); err != nil || n != want {
			t.Fatalf("got %d want %d: %v (%s)", n, want, err, query)
		}
	}
	keyCall(t, g, "manager", "POST", path, spAccessPostBody, 403)
	if got := call("GET", "/v1/admin/workspaces/two/projects/"+projectD+"/subproject-access", "", 404)["error"].(map[string]any)["code"]; got != "project_inaccessible" {
		t.Fatal(got)
	}
	releaseExec(t, g.db, `INSERT INTO gateway_admin_actors(id,issuer,subject) VALUES('restricted','fixture','restricted')`)
	releaseExec(t, g.db, `INSERT INTO gateway_admin_grant_revocations(actor_id,permission,workspace_id,project_id)
 VALUES('restricted',$1,'one',$2),('restricted',$3,'one',$4)`, workbenchSettingsRead, projectB, workbenchProjectWrite, projectA)
	if got := keyCall(t, g, "restricted", "GET", impact+"ac_creator", "", 200)["results"].([]any); len(got) != 0 {
		t.Fatal(got)
	}
	keyCall(t, g, "restricted", "POST", path, spAccessPostBody, 404)
	call("GET", parent, "", 404)
	call("GET", impact+"ac_other&accessClient=ac_creator", "", 400)
	if got := call("GET", impact+"ac_other", "", 200)["results"].([]any); len(got) != 0 {
		t.Fatal(got)
	}
	creator := call("GET", path, "", 200)["grants"].([]any)[0].(map[string]any)
	if creator["derived"] != true || creator["accessClient"] != "ac_creator" || creator["grantId"] == "" || len(creator) != 10 {
		t.Fatal(creator)
	}
	if _, err := g.db.Exec("UPDATE gateway_subproject_access SET grant_id='changed'"); err == nil {
		t.Fatal("mutable grant identity")
	}
	for _, body := range []string{strings.Replace(spAccessPostBody, "one", "two", 1), strings.Replace(spAccessPostBody, "ac_other", "ac_unrelated", 1)} {
		if got := call("POST", path, body, 404)["error"].(map[string]any)["code"]; got != "project_inaccessible" {
			t.Fatal(got)
		}
	}
	const mappings = "SELECT count(*) FROM gateway_subproject_mappings WHERE source_workspace_id='one' AND access_client_id='ac_other'"
	deny := strings.Replace(spAccessPostBody, `"denied":false`, `"denied":true`, 1)
	grant := call("POST", path, deny, 200)
	if grant["derived"] != false || grant["sourceWorkspaceId"] != "one" || grant["projectId"] != projectB || grant["independent"] != true || grant["denied"] != true || grant["revision"] != float64(1) {
		t.Fatal(grant)
	}
	count(mappings, 0)
	call("POST", path, deny, 409)
	call("POST", path, strings.Replace(deny, "1", "2", 1), 409)
	id := grant["grantId"].(string)
	patch := path + "/" + id
	call("PATCH", parent+"/"+id, spAccessPatchBody, 404)
	rename := strings.Replace(spAccessPatchBody, `"rename":false`, `"rename":true`, 1)
	call("PATCH", patch, rename, 400)
	updated := call("PATCH", patch, spAccessPatchBody, 200)
	if updated["revision"] != float64(2) || updated["denied"] != false || updated["grantId"] != id {
		t.Fatal(updated)
	}
	count(mappings, 1)
	if got := call("PATCH", patch, spAccessPatchBody, 409)["error"].(map[string]any)["code"]; got != "revision_conflict" {
		t.Fatal(got)
	}
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET enabled=false WHERE access_client_id='ac_other'`)
	for i, allowed := range []bool{false, true} {
		body := fmt.Sprintf(`{"revision":%d,"independent":%t,"denied":false,"rename":false,"archive":false,"reason":"review"}`, 2+i, allowed)
		call("PATCH", patch, body, 200)
		got := call("GET", impact+"ac_other", "", 200)["results"].([]any)[0].(map[string]any)
		if len(got) != 4 || got["independent"] != allowed || got["derived"] != false || got["projectId"] != projectB {
			t.Fatal(got)
		}
		count(mappings, 1)
	}
	creatorPatch := strings.Replace(rename, `"archive":false`, `"archive":true`, 1)
	result := call("PATCH", path+"/"+creator["grantId"].(string), creatorPatch, 200)
	if result["derived"] != true || result["rename"] != true || result["archive"] != true {
		t.Fatal(result)
	}
	count("SELECT revision FROM gateway_subprojects", 2)
	count(`SELECT count(*) FROM gateway_audit WHERE action='subproject.access.create' AND outcome='ok'
 AND previous_revision=0 AND revision=1 AND target_actor_id='ac_other' AND reason LIKE '%denied=true%'`, 1)
	count(`SELECT count(*) FROM gateway_audit WHERE action='subproject.access.update' AND outcome='ok'
 AND workspace_id='one' AND project_id='`+projectB+`' AND actor_id='alice' AND target_actor_id='ac_other'
 AND previous_revision=1 AND revision=2 AND request_id<>'' AND resource_id='`+id+`' AND reason LIKE '%review%'`, 1)
	count(`SELECT count(*) FROM gateway_audit WHERE action='subproject.access.update' AND outcome='revision_conflict'`, 1)
}

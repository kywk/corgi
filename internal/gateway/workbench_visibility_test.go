package gateway

import (
	"fmt"
	"slices"
	"testing"
)

func TestSP4AdminVisibility(t *testing.T) {
	g := keyFixture(t)
	g.scopeRoutes()
	g.taskRoutes()
	g.accessClientRoutes()
	g.subprojectAdminRoutes()
	g.route("GET /v1/admin/session", gateSession, "", session)
	g.route("GET /v1/admin/effective-permissions", gateSession, "", getEffectivePermission)
	g.route("GET /v1/admin/workspaces/{workspace_id}/projects/{project_id}/availability", availabilityRead, "", projectAvailability)
	releaseExec(t, g.db, `INSERT INTO gateway_access_clients(workspace_id,id,name,enabled) VALUES ('one','ac_erp','ERP',true);
 INSERT INTO gateway_access_client_projects(workspace_id,project_id,access_client_id,enabled,actions)
 VALUES ('one','`+projectA+`','ac_erp',true,'{discover}'),('one','`+projectB+`','ac_erp',false,'{}');
 INSERT INTO gateway_admin_actors(id,issuer,subject) VALUES('restricted','fixture','restricted');
 INSERT INTO gateway_admin_grant_revocations(actor_id,permission,workspace_id,project_id)
 VALUES('restricted','settings.read','one','`+projectB+`');
 UPDATE gateway_projects SET status='suspended' WHERE workspace_id='one' AND id='`+projectB+`';
 INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
 VALUES ('one','`+projectB+`','one','`+projectA+`','WS-001','ac_erp')`)
	move := func(w string, epoch int) {
		t.Helper()
		releaseExec(t, g.db, fmt.Sprintf(`UPDATE gateway_subprojects SET workspace_id='%[1]s',epoch=%[2]d,revision=revision+1 WHERE project_id='%[3]s';
 UPDATE gateway_subproject_epochs SET ended_at=now() WHERE project_id='%[3]s' AND ended_at IS NULL;
 INSERT INTO gateway_subproject_epochs(workspace_id,project_id,epoch,started_at,actor_id)
 VALUES ('%[1]s','%[3]s',%[2]d,now(),'admin')`, w, epoch, projectB))
	}
	check := func(current string) {
		t.Helper()
		session := keyCall(t, g, "root", "GET", "/v1/admin/session", "", 200)
		seen := 0
		for _, item := range session["workspaces"].([]any) {
			ws := item.(map[string]any)
			w := ws["id"].(string)
			if slices.Contains(ws["project_ids"].([]any), any(projectB)) {
				seen++
				if w != current {
					t.Fatalf("stale session project in %s", w)
				}
			}
			code := 404
			if w == current {
				code = 200
			}
			path := "/v1/admin/workspaces/" + w + "/projects/" + projectB
			keyCall(t, g, "root", "GET", path, "", code)
			keyCall(t, g, "root", "GET", path+"/availability", "", code)
			keyCall(t, g, "root", "GET", "/v1/admin/effective-permissions?action=settings.read&workspace_id="+w+"&project_id="+projectB, "", code)
		}
		if seen != 1 {
			t.Fatalf("session exposed child %d times", seen)
		}
		page := keyCall(t, g, "alice", "GET", "/v1/admin/workspaces/one/projects/"+projectA+"/subprojects", "", 200)
		want := 0
		if current == "one" {
			want = 1
		}
		if len(page["subprojects"].([]any)) != want || page["activeCount"] != float64(1) {
			t.Fatal(page)
		}
		restricted := keyCall(t, g, "restricted", "GET", "/v1/admin/workspaces/one/projects/"+projectA+"/subprojects", "", 200)
		if len(restricted["subprojects"].([]any)) != 0 {
			t.Fatal("revoked child appeared in parent search data")
		}
		clients := keyCall(t, g, "alice", "GET", "/v1/admin/workspaces/one/access-clients", "", 200)
		grants := clients["items"].([]any)[0].(map[string]any)["grants"].([]any)
		if len(grants) != 1 || grants[0].(map[string]any)["projectId"] != projectA {
			t.Fatal("stale direct child grant", grants)
		}
	}
	check("one")
	releaseExec(t, g.db, `INSERT INTO gateway_projects(workspace_id,id,slug,name,background,policy,policy_version,limits,status)
 SELECT 'two',id,slug,name,background,policy,policy_version,limits,status FROM gateway_projects WHERE workspace_id='one' AND id='`+projectB+`'`)
	move("two", 2)
	check("two")
	const history = "/v1/admin/tasks?workspace_id=one&project_id=" + projectB
	keyCall(t, g, "alice", "GET", history, "", 200)
	keyCall(t, g, "restricted", "GET", history, "", 403)
	keyCall(t, g, "alice", "GET", "/v1/admin/workspaces/two/projects/"+projectB, "", 404)
	move("one", 3)
	check("one")
}

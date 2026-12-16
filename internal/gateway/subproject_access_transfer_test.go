package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The child has moved from one to two. Both workspaces have ac_other,
// but only the original parent's client is eligible for a grant.
func spMovedFixture(t *testing.T) (*Gateway, string, string) {
	t.Helper()
	g := keyFixture(t)
	g.subprojectRoutes()
	g.subprojectAccessRoutes()
	g.route("PUT /v1/admin/workspaces/{workspace_id}/projects/{project_id}/status", workbenchProjectWrite, "project.status.update", setProjectStatus)
	identity := g.adminIdentity
	g.adminIdentity = func(r *http.Request) (AdminIdentity, error) {
		a, err := identity(r)
		switch a.Actor.ID {
		case "bob":
			a.Assignments[0].Scope.WorkspaceID = "two"
		case "both":
			a.Assignments = append(a.Assignments, RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "two"}})
		}
		return a, err
	}
	body := strings.Replace(keyIssueBody, ","+grantB, "", 1)
	body = strings.Replace(body, `"invoke"`, `"discover","invoke"`, 1)
	token := keyCall(t, g, "alice", "POST", keyPath, body, 201)["token"].(string)
	client := resolvePA12(t, g, token, "alpha", "/", nil).accessClientID
	releaseExec(t, g.db, `UPDATE gateway_access_client_projects SET create_subproject=true WHERE project_id=$1 AND access_client_id=$2`, projectA, client)
	releaseExec(t, g.db, `UPDATE gateway_projects SET subproject_limit=1 WHERE id=$1`, projectA)
	releaseExec(t, g.db, `INSERT INTO gateway_access_clients(workspace_id,id,name,enabled)
 VALUES ('one','ac_other','Other',true),('two','ac_other','Other',true),('one','ac_unrelated','Unrelated',true);
 INSERT INTO gateway_access_client_projects(workspace_id,project_id,access_client_id,enabled,actions)
 VALUES ('one','`+projectA+`','ac_other',true,'{discover}'),('two','`+projectD+`','ac_other',true,'{discover}'),
 ('one','`+projectB+`','ac_unrelated',true,'{discover}')`)
	child := spMovedCall(t, g, token, "POST", "/v1/projects/alpha/subprojects", `{"externalProjectId":"first","name":"First"}`, 201)["id"].(string)
	releaseExec(t, g.db, `INSERT INTO gateway_projects(workspace_id,id,name,background,policy,policy_version,limits,status)
 VALUES ('two','`+child+`','First','','{}',1,'{}','suspended');
 UPDATE gateway_subprojects SET workspace_id='two',epoch=2,revision=2;
 UPDATE gateway_subproject_epochs SET ended_at=now() WHERE ended_at IS NULL;
 INSERT INTO gateway_subproject_epochs(workspace_id,project_id,epoch,started_at,actor_id)
 VALUES ('two','`+child+`',2,now(),'bob');
 UPDATE gateway_subproject_access SET revision=2,can_rename=false,can_archive=false`)
	spMovedCall(t, g, token, "PATCH", "/v1/projects/alpha/subprojects/"+child, `{"revision":2,"name":"Missing"}`, 404)
	if err := g.evaluationTx(t.Context(), func(op *operation) error { return op.ensureSubprojectMapping("one", client, child) }); err != nil {
		t.Fatal(err)
	}
	return g, child, token
}

func spMovedCall(t *testing.T, g *Gateway, token, method, path, body string, want int) map[string]any {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Authorization", "Bearer "+token)
	r.Header.Set("Content-Type", "application/json")
	if method == "POST" && strings.HasSuffix(path, "/subprojects") {
		r.Header.Set("Idempotency-Key", textSHA256(body))
	}
	w := httptest.NewRecorder()
	g.mux.ServeHTTP(w, r)
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || w.Code != want {
		t.Fatalf("%s %s got %d want %d: %v", method, path, w.Code, want, result["error"])
	}
	return result
}

const spSourceProjects = "/v1/admin/workspaces/one/projects/"
const spTargetProjects = "/v1/admin/workspaces/two/projects/"

func TestSP41MovedAccess(t *testing.T) {
	g, child, _ := spMovedFixture(t)
	path := spTargetProjects + child + "/subproject-access"
	old := spSourceProjects + child + "/subproject-access"
	keyCall(t, g, "alice", "GET", old, "", 404)
	keyCall(t, g, "alice", "GET", path, "", 404)
	grant := keyCall(t, g, "bob", "GET", path, "", 200)["grants"].([]any)[0].(map[string]any)
	if grant["sourceWorkspaceId"] != "one" || grant["derived"] != true {
		t.Fatal(grant)
	}
	id := "/" + grant["grantId"].(string)
	keyCall(t, g, "alice", "PATCH", old+id, spAccessPatchBody, 404)
	keyCall(t, g, "bob", "PATCH", path+id, spAccessPatchBody, 409)
	create := strings.Replace(spAccessPostBody, `"revision":1`, `"revision":2`, 1)
	for _, bad := range []string{strings.Replace(create, "one", "two", 1), strings.Replace(create, "ac_other", "ac_unrelated", 1)} {
		keyCall(t, g, "bob", "POST", path, bad, 404)
	}
	deny := strings.Replace(create, `"denied":false`, `"denied":true`, 1)
	other := keyCall(t, g, "bob", "POST", path, deny, 200)
	impact := spSourceProjects + projectA + "/subproject-access/impact?accessClient=ac_other"
	if got := keyCall(t, g, "alice", "GET", impact, "", 200)["results"].([]any); len(got) != 0 {
		t.Fatal(got)
	}
	got := keyCall(t, g, "both", "GET", impact, "", 200)["results"].([]any)
	if len(got) != 1 || got[0].(map[string]any)["denied"] != true || got[0].(map[string]any)["projectId"] != child {
		t.Fatal(got)
	}
	keyCall(t, g, "bob", "PATCH", path+"/"+other["grantId"].(string), `{"revision":1,"independent":false,"denied":true,"rename":false,"archive":false,"reason":"deny"}`, 200)
}

func TestSP41MovedMapping(t *testing.T) {
	g, child, _ := spMovedFixture(t)
	path := spTargetProjects + child + "/subproject-access"
	create := strings.Replace(spAccessPostBody, `"revision":1`, `"revision":2`, 1)
	keyCall(t, g, "bob", "POST", path, create, 200)
	var n int
	if err := g.db.QueryRow(`SELECT count(*) FROM gateway_subproject_mappings WHERE source_workspace_id='one' AND workspace_id='two' AND access_client_id='ac_other' AND epoch=2 AND project_id=$1`, child).Scan(&n); err != nil || n != 1 {
		t.Fatalf("local mappings %d: %v", n, err)
	}
}

func TestSP41MovedRestrictions(t *testing.T) {
	g, child, token := spMovedFixture(t)
	const parent = "/v1/projects/alpha/subprojects"
	const closeParent = `{"status":"archived","reason":"done"}`
	const next = `{"externalProjectId":"second","name":"Second"}`
	const rename = `{"revision":2,"name":"Updated"}`
	const archive = `{"revision":2,"reason":"done"}`
	current := spTargetProjects + child + "/subproject"
	old := spSourceProjects + child + "/subproject"
	childPath := parent + "/" + child
	keyCall(t, g, "alice", "PUT", spSourceProjects+projectA+"/status", closeParent, 409)
	if code := spMovedCall(t, g, token, "POST", parent, next, 409)["error"].(map[string]any)["code"]; code != "subproject_limit_exceeded" {
		t.Fatal(code)
	}
	keyCall(t, g, "alice", "PATCH", old, rename, 404)
	keyCall(t, g, "alice", "POST", old+"/archive", archive, 404)
	spMovedCall(t, g, token, "PATCH", childPath, rename, 403)
	spMovedCall(t, g, token, "POST", childPath+"/archive", archive, 403)
	keyCall(t, g, "bob", "PATCH", current, `{"revision":1,"name":"stale"}`, 409)
}

func TestSP41MovedLifecycle(t *testing.T) {
	g, child, token := spMovedFixture(t)
	const parent = "/v1/projects/alpha/subprojects"
	const closeParent = `{"status":"archived","reason":"done"}`
	const next = `{"externalProjectId":"second","name":"Second"}`
	const rename = `{"revision":2,"name":"Updated"}`
	const archive = `{"revision":2,"reason":"done"}`
	current := spTargetProjects + child + "/subproject"
	childPath := parent + "/" + child
	grant := keyCall(t, g, "bob", "GET", current+"-access", "", 200)["grants"].([]any)[0].(map[string]any)
	patch := current + "-access/" + grant["grantId"].(string)
	keyCall(t, g, "bob", "PATCH", patch, `{"revision":2,"independent":false,"denied":false,"rename":true,"archive":true,"reason":"approved"}`, 200)
	renamed := spMovedCall(t, g, token, "PATCH", childPath, rename, 200)
	if renamed["revision"] != float64(3) || renamed["name"] != "Updated" {
		t.Fatal(renamed)
	}
	var name string
	if err := g.db.QueryRow(`SELECT name FROM gateway_projects WHERE workspace_id='one' AND id=$1`, child).Scan(&name); err != nil || name != "First" {
		t.Fatalf("old projection %q: %v", name, err)
	}
	keyCall(t, g, "bob", "PATCH", current, `{"revision":3,"name":"Final"}`, 200)
	releaseExec(t, g.db, `INSERT INTO gateway_subproject_transfers(transfer_id,project_id,source_workspace_id,target_workspace_id,epoch,revision,requested_by,status,reason,requirements,running_tasks,idempotency_key,accept_immediately)
 VALUES ('tr_pending',$1,'two','one',2,4,'bob','pending','return',0,0,'return',false)`, child)
	keyCall(t, g, "bob", "POST", current+"/archive", archive, 409)
	var ok bool
	if err := g.db.QueryRow(`SELECT status='pending' AND decided_at IS NULL FROM gateway_subproject_transfers WHERE project_id=$1`, child).Scan(&ok); err != nil || !ok {
		t.Fatalf("stale archive changed transfer: %v", err)
	}
	closed := keyCall(t, g, "bob", "POST", current+"/archive", `{"revision":4,"reason":"done"}`, 200)
	if closed["status"] != "ARCHIVED" {
		t.Fatal(closed)
	}
	spMovedCall(t, g, token, "POST", childPath+"/archive", archive, 200)
	if err := g.db.QueryRow(`SELECT status='cancelled' AND decided_by='bob' AND decided_at IS NOT NULL AND decision_reason='subproject_archived' FROM gateway_subproject_transfers WHERE project_id=$1`, child).Scan(&ok); err != nil || !ok {
		t.Fatalf("archive cancellation: %v", err)
	}
	var destinations int
	if err := g.db.QueryRow(`SELECT count(DISTINCT workspace_id) FROM gateway_audit WHERE resource_id='tr_pending' AND action='subproject.transfer.cancel' AND reason_code='cancelled' AND actor_id='bob'`).Scan(&destinations); err != nil || destinations != 2 {
		t.Fatalf("archive audit destinations=%d err=%v", destinations, err)
	}
	keyCall(t, g, "bob", "PATCH", patch, `{"revision":3,"independent":false,"denied":true,"rename":false,"archive":false,"reason":"closed"}`, 200)
	spMovedCall(t, g, token, "POST", childPath+"/archive", archive, 404)
	second := spMovedCall(t, g, token, "POST", parent, next, 201)["id"].(string)
	keyCall(t, g, "alice", "POST", spSourceProjects+second+"/subproject/archive", `{"revision":1,"reason":"done"}`, 200)
	keyCall(t, g, "alice", "PUT", spSourceProjects+projectA+"/status", closeParent, 200)
}

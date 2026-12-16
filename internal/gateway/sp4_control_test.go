package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

const (
	transferPath   = "/v1/admin/workspaces/one/projects/" + projectB + "/transfers"
	transferSource = "/v1/admin/workspaces/one/transfers"
	transferTarget = "/v1/admin/workspaces/two/transfers"
	transferBody   = `{"targetWorkspaceId":"two","epoch":1,"revision":1,"reason":"移交","acceptImmediately":false}`
	decisionBody   = `{"epoch":1,"revision":1,"reason":"確認"}`
)

func TestSP4ControlInput(t *testing.T) {
	for _, tc := range []struct {
		body string
		ok   bool
	}{
		{transferBody, true},
		{strings.Replace(transferBody, "移交", strings.Repeat("移", 500), 1), true},
		{strings.Replace(transferBody, "移交", strings.Repeat("移", 501), 1), false},
		{strings.Replace(transferBody, "移交", " ", 1), false},
		{strings.Replace(transferBody, "two", "one", 1), false},
		{strings.Replace(transferBody, "false", "null", 1), false},
		{strings.Replace(transferBody, "1", "9007199254740992", 1), false},
		{strings.Replace(transferBody, "1", "1.1", 1), false},
		{strings.Replace(transferBody, "1", `1,"epoch":1`, 1), false},
		{strings.Replace(transferBody, "epoch", "Epoch", 1), false},
		{strings.Replace(transferBody, "}", `,"status":"accepted"}`, 1), false},
	} {
		r := httptest.NewRequest("POST", transferPath, strings.NewReader(tc.body))
		r.SetPathValue("workspace_id", "one")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Idempotency-Key", "move")
		if _, err := decodeTransfer(r, true); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.body, err)
		}
	}
}

func transferFixture(t *testing.T) *Gateway {
	t.Helper()
	g := keyFixture(t)
	g.subprojectAdminRoutes()
	releaseExec(t, g.db, `INSERT INTO gateway_workspaces(id,name,status) VALUES ('closed','Closed','archived');
 INSERT INTO gateway_access_clients(workspace_id,id,name,enabled) VALUES ('one','ac_creator','Creator',true);
 INSERT INTO gateway_access_client_projects(workspace_id,project_id,access_client_id,enabled,actions)
 VALUES ('one','`+projectA+`','ac_creator',true,'{discover}');
 UPDATE gateway_projects SET status='suspended' WHERE workspace_id='one' AND id='`+projectB+`';
 INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
 VALUES ('one','`+projectB+`','one','`+projectA+`','child','ac_creator')`)
	host := g.adminIdentity
	g.adminIdentity = func(r *http.Request) (AdminIdentity, error) {
		a, err := host(r)
		switch a.Actor.ID {
		case "bob":
			a.Assignments[0].Scope.WorkspaceID = "two"
		case "both":
			a.Assignments = append(a.Assignments, RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "two"}})
		}
		return a, err
	}
	g.lookupIdentity = func(ctx context.Context, id string) (AdminIdentity, error) {
		r := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
		r.Header.Set("X-Actor", id)
		return g.adminIdentity(r)
	}
	return g
}

func transferPost(t *testing.T, g *Gateway, actor, path, body, key string, status int, code string) map[string]any {
	t.Helper()
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Actor", actor)
	if key != "" {
		r.Header.Set("Idempotency-Key", key)
	}
	w := httptest.NewRecorder()
	g.ServeHTTP(w, r)
	var out map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || w.Code != status {
		t.Fatalf("%s got %d want %d: %s", path, w.Code, status, w.Body.String())
	}
	if code != "" && out["error"].(map[string]any)["code"] != code {
		t.Fatal(out)
	}
	return out
}

func TestSP4ControlTransfer(t *testing.T) {
	g := transferFixture(t)
	for _, actor := range []string{"manager", "root"} {
		keyCall(t, g, actor, "GET", transferPath, "", 403)
	}
	keyCall(t, g, "bob", "GET", transferPath, "", 404)
	keyCall(t, g, "alice", "GET", transferTarget, "", 404)
	preview := keyCall(t, g, "alice", "GET", transferPath, "", 200)
	if len(preview) != 6 || !reflect.DeepEqual(preview["targets"], []any{"two"}) || len(preview["canAcceptImmediately"].([]any)) != 0 {
		t.Fatal(preview)
	}
	if got := keyCall(t, g, "both", "GET", transferPath, "", 200); !reflect.DeepEqual(got["canAcceptImmediately"], []any{"two"}) {
		t.Fatal(got)
	}
	request := func(body, key string, status int, code string) map[string]any {
		t.Helper()
		return transferPost(t, g, "alice", transferPath, body, key, status, code)
	}
	request(transferBody, "", 400, "invalid_request")
	request(strings.Replace(transferBody, "two", "closed", 1), "closed", 404, "project_inaccessible")
	request(strings.Replace(transferBody, "false", "true", 1), "single", 404, "project_inaccessible")
	request(strings.Replace(transferBody, "1", "2", 1), "stale", 409, "revision_conflict")
	pending := request(transferBody, "move", 200, "")
	if len(pending) != 11 || pending["status"] != "pending" || pending["decisionReason"] != "" || !reflect.DeepEqual(pending, request(transferBody, "move", 200, "")) {
		t.Fatal(pending)
	}
	request(strings.Replace(transferBody, "移交", "different", 1), "move", 409, "idempotency_conflict")
	request(transferBody, "again", 409, "invalid_state")
	keyCall(t, g, "alice", "GET", transferPath, "", 200)
	list := keyCall(t, g, "bob", "GET", transferTarget, "", 200)
	if !reflect.DeepEqual(list["transfers"], []any{pending}) {
		t.Fatal(list)
	}
	id := pending["transferId"].(string)
	accept := transferTarget + "/" + id + "/accept"
	transferPost(t, g, "both", transferSource+"/"+id+"/accept", decisionBody, "", 404, "project_inaccessible")
	transferPost(t, g, "bob", accept, strings.Replace(decisionBody, "1", "2", 1), "", 409, "revision_conflict")
	lookup := g.lookupIdentity
	g.lookupIdentity = nil
	transferPost(t, g, "bob", accept, decisionBody, "", 404, "project_inaccessible")
	g.lookupIdentity = func(ctx context.Context, id string) (AdminIdentity, error) {
		a, err := lookup(ctx, id)
		a.Assignments[0].Role = workbenchWorkspaceManager
		return a, err
	}
	transferPost(t, g, "bob", accept, decisionBody, "", 404, "project_inaccessible")
	g.lookupIdentity = lookup
	releaseExec(t, g.db, `INSERT INTO gateway_admin_actors(id,issuer,subject) VALUES ('alice','fixture','alice');
 INSERT INTO gateway_admin_grant_revocations(actor_id,permission,workspace_id,project_id) VALUES('alice','project.write','one','`+projectB+`')`)
	transferPost(t, g, "bob", accept, decisionBody, "", 404, "project_inaccessible")
	releaseExec(t, g.db, `DELETE FROM gateway_admin_grant_revocations WHERE actor_id='alice'`)
	accepted := transferPost(t, g, "bob", accept, decisionBody, "", 200, "")
	if accepted["status"] != "accepted" || accepted["decisionReason"] != "確認" || !reflect.DeepEqual(accepted, transferPost(t, g, "bob", accept, decisionBody, "", 200, "")) {
		t.Fatal(accepted)
	}
	transferPost(t, g, "both", accept, decisionBody, "", 409, "invalid_state")
	transferPost(t, g, "bob", accept, strings.Replace(decisionBody, "確認", "更改", 1), "", 409, "invalid_state")
	keyCall(t, g, "alice", "GET", transferPath, "", 404)
	back := strings.Replace(transferPath, "/one/", "/two/", 1)
	if got := keyCall(t, g, "bob", "GET", back, "", 200); got["epoch"] != float64(2) || got["revision"] != float64(2) {
		t.Fatal(got)
	}
	body := `{"targetWorkspaceId":"one","epoch":2,"revision":2,"reason":"移回","acceptImmediately":true}`
	moved := transferPost(t, g, "both", back, body, "back", 200, "")
	if moved["status"] != "accepted" || moved["decisionReason"] != "移回" || !reflect.DeepEqual(moved, transferPost(t, g, "both", back, body, "back", 200, "")) {
		t.Fatal(moved)
	}
	if got := keyCall(t, g, "alice", "GET", transferPath, "", 200); got["epoch"] != float64(3) {
		t.Fatal(got)
	}
	var audits, distinct int
	err := g.db.QueryRow(`SELECT count(*),count(DISTINCT (workspace_id,action,request_id)) FROM gateway_audit
 WHERE action LIKE 'subproject.transfer.%' AND outcome='ok' AND project_id=$1 AND request_id=resource_id`, projectB).Scan(&audits, &distinct)
	if err != nil || audits != 8 || distinct != 8 {
		t.Fatalf("audit %d distinct %d: %v", audits, distinct, err)
	}
}

func TestSP4ControlReplaceStaleRequest(t *testing.T) {
	g := transferFixture(t)
	old := transferPost(t, g, "alice", transferPath, transferBody, "old", 200, "")
	id := old["transferId"].(string)
	releaseExec(t, g.db, "UPDATE gateway_subprojects SET revision=revision+1")
	transferPost(t, g, "bob", transferTarget+"/"+id+"/accept", decisionBody, "", 409, "revision_conflict")
	fresh := strings.Replace(transferBody, `"revision":1`, `"revision":2`, 1)
	transferPost(t, g, "alice", transferPath, strings.Replace(fresh, "false", "true", 1), "denied", 404, "project_inaccessible")
	if got := keyCall(t, g, "bob", "GET", transferTarget, "", 200); !reflect.DeepEqual(got["transfers"], []any{old}) {
		t.Fatal(got)
	}
	pending := transferPost(t, g, "alice", transferPath, fresh, "fresh", 200, "")
	var n int
	if err := g.db.QueryRow(`SELECT count(DISTINCT workspace_id) FROM gateway_audit WHERE resource_id=$1 AND action='subproject.transfer.cancel' AND outcome='ok'`, id).Scan(&n); err != nil || n != 2 {
		t.Fatalf("cancellation audits %d: %v", n, err)
	}
	decision := strings.Replace(decisionBody, `"revision":1`, `"revision":2`, 1)
	reject := transferTarget + "/" + pending["transferId"].(string) + "/reject"
	got := transferPost(t, g, "bob", reject, decision, "", 200, "")
	if got["status"] != "rejected" || !reflect.DeepEqual(got, transferPost(t, g, "bob", reject, decision, "", 200, "")) {
		t.Fatal(got)
	}
	pending = transferPost(t, g, "alice", transferPath, fresh, "next", 200, "")
	cancel := transferSource + "/" + pending["transferId"].(string) + "/cancel"
	got = transferPost(t, g, "alice", cancel, decision, "", 200, "")
	if got["status"] != "cancelled" || !reflect.DeepEqual(got, transferPost(t, g, "alice", cancel, decision, "", 200, "")) {
		t.Fatal(got)
	}
}

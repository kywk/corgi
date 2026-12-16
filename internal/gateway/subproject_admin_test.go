package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestSpAdminDecode(t *testing.T) {
	for _, tc := range []struct {
		rate, valid bool
		body        string
	}{
		{false, true, `{"revision":1,"limit":2}`},
		{false, true, `{"revision":2,"accessClient":"ac_erp","createSubproject":false}`},
		{false, true, `{"revision":3,"accessClient":"ac_erp","createSubproject":true,"limit":5}`},
		{true, true, `{"revision":1,"rateLimit":10}`},
		{true, false, `{"revision":1,"rateLimit":0}`},
		{true, false, `{"revision":1,"rateLimit":1.2}`},
		{true, false, `{"revision":1,"rateLimit":10,"limit":2}`},
		{true, false, `{"revision":1,"rateLimit":10,"rateLimit":20}`},
		{false, false, `{"limit":10}`},
		{false, false, `{"revision":0,"limit":10}`},
		{false, false, `{"revision":1}`},
		{false, false, `{"revision":1,"limit":-1}`},
		{false, false, `{"revision":1,"limit":null,"accessClient":"ac_a","createSubproject":false}`},
		{false, false, `{"revision":1,"limit":1,"createSubproject":null}`},
		{false, false, `{"revision":1,"limit":1,"accessClient":"ac_a"}`},
		{false, false, `{"revision":1,"createSubproject":true}`},
		{false, false, `{"revision":1,"accessClient":"bad","createSubproject":true}`},
		{false, false, `{"revision":1,"limit":1,"workspaceId":"other"}`},
		{false, false, `{"revision":1,"Limit":1}`},
	} {
		r := httptest.NewRequest("PATCH", "/", strings.NewReader(tc.body))
		r.Header.Set("Content-Type", "application/json")
		in, err := spAdminDecode(r, tc.rate)
		if (err == nil) != tc.valid {
			t.Errorf("%s: %v", tc.body, err)
		}
		if tc.valid && in.revision == 2 && (in.create == nil || *in.create) {
			t.Error("explicit revocation lost")
		}
	}
}

func TestSpAdminWriteScope(t *testing.T) {
	w := Scope{WorkspaceID: "one"}
	for _, tc := range []struct {
		kind, id, role string
		scope          Scope
		want           bool
	}{
		{"human", "admin", workbenchWorkspaceAdmin, w, true},
		{"human", "reader", workbenchBusinessManager, w, false},
		{"human", "member", workbenchWorkspaceManager, w, false},
		{"human", "admin", workbenchWorkspaceAdmin, Scope{WorkspaceID: "two"}, false},
		{"human", "member", workbenchWorkspaceAdmin, Scope{WorkspaceID: "one", ProjectID: projectA}, false},
		{"human", "", workbenchWorkspaceAdmin, w, false},
		{"bootstrap", "admin", workbenchWorkspaceAdmin, w, false},
		{"human", "root", workbenchSuperadmin, Scope{}, false},
	} {
		op := operation{gate: workbenchProjectWrite}
		op.actor.Actor = Actor{Kind: tc.kind, ID: tc.id}
		op.actor.Assignments = []RoleAssignment{{Role: tc.role, Scope: tc.scope}}
		if spAdminCanWrite(&op, "one") != tc.want {
			t.Errorf("unexpected access for %+v", tc)
		}
		op.actor.actionRevocations = []actionRevocation{{Action: workbenchProjectWrite, Scope: w}}
		if spAdminCanWrite(&op, "one") {
			t.Error("revocation ignored")
		}
	}
}

func TestSpAdminSummary(t *testing.T) {
	data, err := os.ReadFile("../../integration/testdata/subproject/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Wire map[string]struct{ Response json.RawMessage }
	}
	if err = json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	raw := cases.Wire["createWorkspace"].Response
	var want, got map[string]any
	var s spAdminSummary
	if err = json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"workspaceId", "accessClient", "createdAt", "lastUsedAt"} {
		if v, ok := got[k]; !ok || k == "lastUsedAt" && v != nil {
			t.Errorf("invalid field %s", k)
		}
		delete(got, k)
	}
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("summary mismatch %s", b)
	}
}

func TestSpAdminPostgres(t *testing.T) {
	g := keyFixture(t)
	g.subprojectAdminRoutes()
	const parent = "/v1/admin/workspaces/one/projects/" + projectA
	const policy = parent + "/subproject-policy"
	const rate = "/v1/admin/workspaces/one/access-clients/ac_erp/subproject-policy"
	const grant = `{"revision":1,"limit":3,"accessClient":"ac_erp","createSubproject":true}`
	const change = `{"revision":1,"rateLimit":7}`
	releaseExec(t, g.db, `INSERT INTO gateway_access_clients(workspace_id,id,name,enabled) VALUES ('one','ac_erp','ERP',true);
 INSERT INTO gateway_access_client_projects(workspace_id,project_id,access_client_id,enabled,actions)
 VALUES ('one','`+projectA+`','ac_erp',true,'{discover}');`)
	list := func() map[string]any { return keyCall(t, g, "alice", "GET", parent+"/subprojects", "", 200) }
	page := list()
	client := page["clients"].([]any)[0].(map[string]any)
	if page["revision"] != float64(1) || page["limit"] != float64(100) || client["rateLimit"] != float64(10) || client["createSubproject"] != false || len(page["subprojects"].([]any)) != 0 {
		t.Fatal(page)
	}
	keyCall(t, g, "manager", "PATCH", policy, grant, 403)
	keyCall(t, g, "alice", "PATCH", strings.Replace(rate, "/one/", "/two/", 1), change, 404)
	for path, body := range map[string]string{policy: grant, rate: change} {
		out := keyCall(t, g, "alice", "PATCH", path, body, 200)
		id, ok := out["auditId"].(string)
		if !ok || id == "" || out["revision"] != float64(2) {
			t.Fatal(out)
		}
		var count int
		if err := g.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE id=$1 AND actor_id='alice' AND workspace_id='one'
 AND previous_revision=1 AND revision=2 AND outcome='ok'`, id).Scan(&count); err != nil || count != 1 {
			t.Fatalf("audit %s: %d %v", id, count, err)
		}
		conflict := keyCall(t, g, "alice", "PATCH", path, body, 409)
		if conflict["error"].(map[string]any)["code"] != "revision_conflict" {
			t.Fatal(conflict)
		}
	}
	releaseExec(t, g.db, `UPDATE gateway_projects SET status='suspended' WHERE workspace_id='one' AND id='`+projectB+`';
 INSERT INTO gateway_subprojects(workspace_id,project_id,parent_workspace_id,parent_project_id,external_id,creator_access_client_id)
 VALUES ('one','`+projectB+`','one','`+projectA+`','WS-001','ac_erp')`)
	page = list()
	client = page["clients"].([]any)[0].(map[string]any)
	child := page["subprojects"].([]any)[0].(map[string]any)
	if page["activeCount"] != float64(1) || page["pendingCount"] != float64(1) || page["limit"] != float64(3) || page["revision"] != float64(2) || client["createSubproject"] != true || client["rateLimit"] != float64(7) || client["revision"] != float64(2) || child["status"] != "PENDING_CONFIGURATION" || child["id"] != projectB || child["lastUsedAt"] != nil {
		t.Fatal(page)
	}
	keyCall(t, g, "alice", "PATCH", strings.Replace(policy, projectA, projectB, 1), `{"revision":1,"limit":2}`, 409)
	keyCall(t, g, "alice", "PATCH", policy, `{"revision":2,"accessClient":"ac_erp","createSubproject":false}`, 200)
	if list()["clients"].([]any)[0].(map[string]any)["createSubproject"] != false {
		t.Fatal("grant still enabled")
	}
}

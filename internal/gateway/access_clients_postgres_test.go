package gateway

import (
	"strings"
	"testing"
)

func TestAccessClientManagement(t *testing.T) {
	g := keyFixture(t)
	g.accessClientRoutes()
	const list = "/v1/admin/workspaces/one/access-clients"
	const client = list + "/ac_erp"
	const body = `{"name":"ERP","enabled":true,"revision":0,"grants":[` + grantA + "," + grantB + `]}`
	keyCall(t, g, "manager", "PUT", client, body, 403)
	keyCall(t, g, "alice", "PUT", strings.Replace(client, "/one/", "/two/", 1), body, 404)
	keyCall(t, g, "alice", "PUT", list+"/erp", body, 400)
	keyCall(t, g, "alice", "PUT", client, strings.Replace(body, projectB, projectD, 1), 404)
	keyCall(t, g, "alice", "PUT", client, strings.Replace(body, projectB, projectA, 1), 400)
	got := keyCall(t, g, "alice", "PUT", client, body, 200)
	if got["accessClient"] != "ac_erp" || got["revision"] != float64(1) {
		t.Fatalf("create: %v", got)
	}
	keyCall(t, g, "alice", "PUT", client, body, 409)
	page := keyCall(t, g, "alice", "GET", list, "", 200)
	items := page["items"].([]any)
	if len(items) != 1 || len(items[0].(map[string]any)["grants"].([]any)) != 2 {
		t.Fatalf("list: %v", page)
	}
	keyCall(t, g, "alice", "PUT", client, `{"name":"ERP","enabled":false,"revision":1,"grants":[]}`, 200)
	var total, active int
	err := g.db.QueryRow(`SELECT count(*),count(*) FILTER(WHERE enabled OR cardinality(actions)>0 OR cardinality(targets)>0)
 FROM gateway_access_client_projects WHERE workspace_id='one' AND access_client_id='ac_erp'`).Scan(&total, &active)
	if err != nil || total != 2 || active != 0 {
		t.Fatalf("replacement: %d/%d %v", active, total, err)
	}
}

package gateway

import (
	"net/http"
	"strings"
	"testing"
)

func TestSP6BudgetAdmin(t *testing.T) {
	g := keyFixture(t)
	const path = "/v1/admin/workspaces/one/task-budgets"
	const query = "?scope=parent&subject_id=" + projectA + "&period=month&currency=TWD"
	const body = `{"scope":"parent","subject_id":"` + projectA + `","period":"month","currency":"TWD","mode":"shadow","limit_minor":"0","expected_version":0,"reason":"AC18"}`
	before := keyCall(t, g, "alice", "GET", path+query+"&at=2028-03-01T01:00:00%2B08:00", "", 200)
	if before["from"] != "2028-02-01T00:00:00Z" || before["before"] != "2028-03-01T00:00:00Z" || before["mode"] != "none" || before["state"] != "normal" {
		t.Fatal(before)
	}
	for _, suffix := range []string{"&scope=child", "&at=bad", "&extra=1"} {
		keyCall(t, g, "alice", "GET", path+query+suffix, "", 400)
	}
	keyCall(t, g, "alice", "GET", strings.Replace(path+query, projectA, projectD, 1), "", 404)
	keyCall(t, g, "alice", "GET", strings.Replace(path+query, "/one/", "/two/", 1), "", 404)
	for _, bad := range []string{`"-1"`, `"1.5"`, `"9223372036854775808"`, `1`} {
		keyCall(t, g, "alice", "PUT", path, strings.Replace(body, `"0"`, bad, 1), 400)
	}
	out := keyCall(t, g, "alice", "PUT", path, body, 200)
	if out["state"] != "shadow_limit_reached" || out["version"] != float64(1) {
		t.Fatal(out)
	}
	keyCall(t, g, "alice", "PUT", path, body, 409)
	edit := strings.Replace(strings.Replace(body, `"shadow"`, `"hard"`, 1), `"expected_version":0`, `"expected_version":1`, 1)
	out = keyCall(t, g, "alice", "PUT", path, edit, 200)
	if out["state"] != "hard_limit_reached" || out["version"] != float64(2) {
		t.Fatal(out)
	}
	var count int
	err := g.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='task_budget.update' AND actor_id='alice'
 AND workspace_id='one' AND previous_revision=1 AND revision=2 AND reason='AC18'`).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("budget audit: %d %v", count, err)
	}
	// A business reader may see local totals, but no cross-team pool or alerts.
	g.adminIdentity = func(*http.Request) (AdminIdentity, error) {
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "reader"}, Assignments: []RoleAssignment{{Role: workbenchBusinessManager, Scope: Scope{WorkspaceID: "one"}}}}, nil
	}
	keyCall(t, g, "reader", "GET", path+query, "", 403)
	keyCall(t, g, "reader", "PUT", path, edit, 403)
	keyCall(t, g, "reader", "GET", path+"?scope=workspace&subject_id=one&period=day&currency=TWD", "", 200)
}

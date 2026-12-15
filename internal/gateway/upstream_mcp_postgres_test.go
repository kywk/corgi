package gateway

import (
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/testdb"
)

func TestPostgresAT17MCPBinding(t *testing.T) {
	scope := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
	const node, tool = "mcp-worker", "records.read"
	snapshot := consumerFixtureSnapshot(testAgent, "work", 1)
	snapshot.Tools = []string{tool}
	f := newPostgresFixture(t).withResourceHosts(routeGateway, []Scope{scope}, node)
	f.config.LeaseTTL = 30 * time.Second
	admin := releaseTestAdmin(map[string][]RoleAssignment{policyTestAuthor: superadmin, policyTestReviewer: superadmin})
	admin.AgentResourcePolicyHostApprovals = f.resourceHosts
	f = f.withReleaseAdmin(admin)
	policy := basicPolicy()
	policy.ModelRequestBudget = 10
	f.project("alpha", policy, policy, fixtureQA, fixtureSibling)
	db := f.releaseDB()
	seedConsumerModel(t, db, scope.WorkspaceID, ProviderModelRef{ProviderID: snapshot.ProviderID, ModelID: snapshot.ModelID})
	f.addConsumerAgent(snapshot)
	seedConsumerAgent(t, db, scope, testAgent)
	publishResourceTestAgents(t, f, scope, 0, testAgent)
	token := f.node(node, "managed", "alpha")
	issued := f.key("alpha", fixtureQA)
	approvedBinding(t, f.app, testdb.BindingTarget{WorkspaceID: scope.WorkspaceID, ProjectID: scope.ProjectID,
		LineageID: issued.Key.LineageID, Alias: testAgent, RequiredTools: []string{tool}})
	key := issued.Token
	taskID := f.invoke(key, invocationMessage{Alias: testAgent, MessageID: "at17", Action: "send", Input: []byte(`{"text":"synthetic-task"}`)}, nil)
	a := f.claimLoaded(node, token, "at17")
	grant := unpack[ToolGrant](t, f.want(200, "POST", "/nodes/"+node+"/attempts/"+a.AttemptID+"/tool-grants", token, "", map[string]any{
		"lease_version": a.LeaseVersion, "call_id": "read", "tool_id": tool, "arguments": map[string]any{},
	}))
	digest := strings.Repeat("a", 64)
	path := "/admin/workspaces/alpha/projects/" + fixtureQA + "/agents/" + testAgent + "/mcp-tools/" + tool
	const reviewer = testAdminPrefix + workbenchSuperadmin + "|"
	review := map[string]string{"binding_sha256": digest}
	consume := "/projects/" + fixtureQA + "/tool-grants/" + grant.ID + "/consume"
	check := func(status int, token, hash string) {
		t.Helper()
		body := map[string]any{"arguments": map[string]any{}}
		if hash != "" {
			body["binding_sha256"] = hash
		}
		f.want(status, "POST", consume, token, "alice", body)
	}
	check(403, key, digest)
	f.want(403, "PUT", path, f.workspaceAdmin("alpha"), "", review)
	f.want(204, "PUT", path, reviewer, "", review)
	f.want(404, "POST", "/projects/"+fixtureSibling+"/tool-grants/"+grant.ID+"/consume", f.key("alpha", fixtureSibling).Token, "alice", map[string]any{"arguments": map[string]any{}, "binding_sha256": digest})
	check(403, key, "")
	check(403, key, strings.Repeat("b", 64))
	f.want(204, "DELETE", path, reviewer, "", nil)
	check(403, key, digest)
	check(403, key, "")
	f.want(204, "PUT", path, reviewer, "", review)
	check(404, f.key("alpha", fixtureQA).Token, digest)
	f.want(409, "POST", consume, key, "", map[string]any{"arguments": map[string]any{"changed": true}, "binding_sha256": digest})
	check(200, key, digest)
	check(409, key, digest)
	var recorded bool
	if err := db.QueryRow(`SELECT g.used_at IS NOT NULL AND g.mcp_binding_sha256=$1 AND g.mcp_approved_by='test-superadmin-'
 FROM gateway_tool_grants g JOIN gateway_attempts a ON a.id=g.attempt_id WHERE g.id=$2 AND a.task_id=$3`, digest, grant.ID, taskID).Scan(&recorded); err != nil || !recorded {
		t.Fatalf("missing task receipt: %v", err)
	}
}

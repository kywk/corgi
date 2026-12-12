package gateway

import (
	"strings"
	"testing"
	"time"
)

func TestPostgresAT17MCPBinding(t *testing.T) {
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	const node, tool = "mcp-worker", "records.read"
	snapshot := consumerFixtureSnapshot(testAgent, "work", 1)
	snapshot.Tools = []string{tool}
	f := newPostgresFixture(t).withResourceHosts(routeGateway, []Scope{scope}, node)
	f.config.LeaseTTL = 30 * time.Second
	f = pw06Start(f, consumerFixturePublication{scope: {snapshot}})
	policy := basicPolicy()
	policy.ModelRequestBudget = 10
	f.project("alpha", policy, policy, "qa", "sibling")
	db := f.releaseDB()
	seedConsumerModel(t, db, scope.WorkspaceID, ProviderModelRef{ProviderID: snapshot.ProviderID, ModelID: snapshot.ModelID})
	f.addConsumerAgent(snapshot)
	seedConsumerAgent(t, db, scope, testAgent)
	token := f.node(node, "managed", "alpha")
	taskID := f.seedTask(f.key("alpha", "qa").Token, snapshot, "at17")
	a := f.claimLoaded(node, token, "at17")
	grant := unpack[ToolGrant](t, f.want(200, "POST", "/nodes/"+node+"/attempts/"+a.AttemptID+"/tool-grants", token, "", map[string]any{
		"lease_version": a.LeaseVersion, "call_id": "read", "tool_id": tool, "arguments": map[string]any{},
	}))
	digest := strings.Repeat("a", 64)
	check := func(project, hash string, want error) {
		t.Helper()
		tx, err := db.BeginTx(t.Context(), nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		op := operation{ctx: t.Context(), tx: tx, now: time.Now()}
		task := taskState{Task: Task{ID: taskID, WorkspaceID: "alpha", ProjectID: project, AgentID: testAgent}}
		if err := op.markToolGrantUsed(task, a.AttemptID, grant.ID, tool, hash); err != want {
			t.Fatalf("got %v, want %v", err, want)
		}
		if want == nil {
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
		}
	}
	check("qa", digest, errPolicy)
	releaseExec(t, db, `INSERT INTO gateway_mcp_tools(workspace_id,project_id,agent_id,tool_id,binding_sha256,approved_by)
 VALUES ('alpha','qa',$1,$2,$3,'reviewer')`, testAgent, tool, digest)
	check("sibling", digest, errPolicy)
	check("qa", "", errPolicy)
	check("qa", strings.Repeat("b", 64), errPolicy)
	releaseExec(t, db, "UPDATE gateway_mcp_tools SET revoked_at=clock_timestamp() WHERE agent_id=$1", testAgent)
	check("qa", digest, errPolicy)
	releaseExec(t, db, "UPDATE gateway_mcp_tools SET revoked_at=NULL WHERE agent_id=$1", testAgent)
	check("qa", digest, nil)
	check("qa", digest, errState)
	var recorded bool
	if err := db.QueryRow(`SELECT g.used_at IS NOT NULL AND g.mcp_binding_sha256=$1 AND g.mcp_approved_by='reviewer'
 FROM gateway_tool_grants g JOIN gateway_attempts a ON a.id=g.attempt_id WHERE g.id=$2 AND a.task_id=$3`, digest, grant.ID, taskID).Scan(&recorded); err != nil || !recorded {
		t.Fatalf("missing task receipt: %v", err)
	}
}

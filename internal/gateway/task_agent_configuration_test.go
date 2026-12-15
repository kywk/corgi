package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
)

func releaseTaskSnapshot(t *testing.T, db *sql.DB, scope Scope, agentID string) CompanyAgentSnapshot {
	t.Helper()
	var snapshot CompanyAgentSnapshot
	err := (&Gateway{db: db}).evaluationTx(context.Background(), func(op *operation) error {
		p, err := op.project(scope.WorkspaceID, scope.ProjectID)
		if err != nil {
			return err
		}
		snapshot, err = op.resolveCompanyAgent(p, scope.WorkspaceID, agentID)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return snapshot
}

// Seed the task stored by dispatch so this test exercises the Agent comparison
// independently of the Project Key, node session and dispatch routes.
func seedReleaseTask(t *testing.T, db *sql.DB, scope Scope, id string, snapshot *CompanyAgentSnapshot) {
	t.Helper()
	var raw any
	agent := CompanyAgentSnapshot{Capability: "work", Tools: []string{}}
	if snapshot != nil {
		agent = *snapshot
		encoded, err := json.Marshal(snapshot)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(encoded)
	}
	releaseExec(t, db, `INSERT INTO gateway_tasks
		(id,workspace_id,project_id,user_id,capability,tools,model_id,model_requests,input,background,
		 policy_version,status,idempotency_key,request_hash,created_at,updated_at,agent_id,agent_snapshot,key_lineage_id)
		SELECT $1,p.workspace_id,p.id,'alice',$4,COALESCE($5::text[],'{}'),$6,$7,'{}',p.background,
		 p.policy_version,'queued',$1,$8,statement_timestamp(),statement_timestamp(),$9,$10,$1
		FROM gateway_projects p WHERE p.workspace_id=$2 AND p.id=$3`,
		id, scope.WorkspaceID, scope.ProjectID, agent.Capability, pq.Array(agent.Tools),
		agent.ModelID, agent.ModelRequests, tokenHash(id), agent.AgentID, raw)
}

func TestPostgresTaskAgentConfiguration(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy()
	qa := Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}
	ops := Scope{WorkspaceID: "alpha", ProjectID: fixtureOps}
	beta := Scope{WorkspaceID: "beta", ProjectID: fixtureQA}
	f.project(qa.WorkspaceID, policy, policy, qa.ProjectID, ops.ProjectID)
	f.project(beta.WorkspaceID, policy, policy, beta.ProjectID)
	admin := f.workspaceAdmin("alpha")
	db := f.releaseDB()
	seedReleaseFixtureModel(t, db, qa.WorkspaceID)
	const catalog = "/admin/company-agents/" + testAgent
	assignment := releaseProjectPath(qa) + "/agents/" + testAgent
	const domain = "WB02-SYNTH-DOMAIN"
	oldPrice := AgentPricing{Kind: "fixed", AmountMinor: 9007199254740993, Currency: "USD"}
	newPrice := AgentPricing{Kind: "fixed", AmountMinor: 2468, Currency: "JPY"}
	a := releaseFixtureAgent(testAgent)
	a.Tools = []string{"records.read"}
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]any{
		"pricing": oldPrice, "harness": ea3Instruction, "skills": []string{"records.review"},
	})
	f.want(200, "PUT", assignment, testAdmin, "", map[string]any{"allow_project_customization": true,
		"agent_resource_delegation": agentresources.Delegation{WriteDomainInstructions: true}})
	f.want(200, "PATCH", assignment, admin, "", map[string]any{"domain_instructions": domain, "skills": []string{}})
	const id = "frozen-agent-configuration"
	snapshot := releaseTaskSnapshot(t, db, qa, testAgent)
	seedReleaseTask(t, db, qa, id, &snapshot)
	var submitted time.Time
	if err := db.QueryRow("SELECT created_at FROM gateway_tasks WHERE id=$1", id).Scan(&submitted); err != nil {
		t.Fatal(err)
	}
	path := "/admin/tasks/" + id + "/agent-configuration"
	scopeQuery := func(scope Scope) string {
		return "?" + url.Values{"workspace_id": {scope.WorkspaceID}, "project_id": {scope.ProjectID}}.Encode()
	}
	read := func() taskAgentConfiguration {
		res := f.want(200, "GET", path+scopeQuery(qa), admin, "", nil)
		ea3NoSensitive(t, res, domain, "synthetic-task", "alice")
		out := unpack[taskAgentConfiguration](t, res)
		if out.Scope != qa || out.TaskID != id || out.AgentID != testAgent || !out.SubmittedAt.Equal(submitted) ||
			out.ObservedAt.Before(out.SubmittedAt) || out.SubmittedPolicyVersion != snapshot.PolicyVersion || out.Snapshot == nil {
			t.Fatalf("unexpected comparison response: %s", res.body)
		}
		return out
	}
	before := read()
	if before.Current == nil || !reflect.DeepEqual(&before.Current.taskAgentSettings, before.Snapshot) ||
		before.Snapshot.ProviderID != a.ProviderID || before.Snapshot.ModelID != a.ModelID ||
		before.Snapshot.Pricing == nil || *before.Snapshot.Pricing != oldPrice || before.Snapshot.Skills == nil || len(before.Snapshot.Skills) != 0 ||
		before.Snapshot.HarnessConfigured == nil || !*before.Snapshot.HarnessConfigured ||
		before.Snapshot.DomainInstructionsConfigured == nil || !*before.Snapshot.DomainInstructionsConfigured {
		t.Fatalf("initial configuration did not match the stored task: %+v", before.Snapshot)
	}
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]any{"pricing": newPrice, "enabled": false})
	f.want(200, "PUT", assignment, testAdmin, "", map[string]any{"allow_project_customization": false,
		"agent_resource_delegation": agentresources.Delegation{}})
	after := read()
	if !reflect.DeepEqual(after.Snapshot, before.Snapshot) || after.Current == nil || after.Current.AgentEnabled ||
		after.Current.AgentRevision <= before.Snapshot.AgentRevision || after.Current.AssignmentRevision <= before.Snapshot.AssignmentRevision ||
		after.Current.AgentPublishedAt == nil || after.Current.AgentPublishedAt.Before(before.SubmittedAt) ||
		after.Current.AssignmentPublishedAt == nil || after.Current.AssignmentPublishedAt.Before(before.SubmittedAt) ||
		after.Current.Pricing == nil || *after.Current.Pricing != newPrice || !after.Current.InheritsSkills ||
		after.Current.AllowProjectCustomization || !slices.Equal(after.Current.Skills, []string{"records.review"}) ||
		after.Current.DomainInstructionsConfigured == nil || *after.Current.DomainInstructionsConfigured {
		t.Fatalf("current configuration or frozen snapshot is incorrect: %+v", after.Current)
	}
	const noAgent = "without-agent"
	seedReleaseTask(t, db, qa, noAgent, nil)
	withoutAgent := unpack[taskAgentConfiguration](t, f.want(200, "GET", "/admin/tasks/"+noAgent+"/agent-configuration", admin, "", nil))
	if withoutAgent.Snapshot != nil || withoutAgent.Current != nil || withoutAgent.SubmittedAt.IsZero() {
		t.Fatal("a task with no recorded Agent should preserve its time and have no comparison settings")
	}

	checkFault(t, f.want(404, "GET", path, f.workspaceAdmin(beta.WorkspaceID), "", nil), "not_found")
	checkFault(t, f.want(404, "GET", path+scopeQuery(ops), admin, "", nil), "not_found")
	checkFault(t, f.want(404, "GET", path+scopeQuery(beta), testAdmin, "", nil), "not_found")
	checkFault(t, f.want(400, "GET", path+"?project_id="+fixtureQA, testAdmin, "", nil), "invalid_request")
	manager := testAdminPrefix + workbenchWorkspaceManager + "|" + qa.WorkspaceID
	checkFault(t, f.want(403, "GET", path, manager, "", nil), "forbidden")

	f.want(204, "DELETE", assignment, testAdmin, "", nil)
	removed := read()
	if removed.Current != nil || !reflect.DeepEqual(removed.Snapshot, before.Snapshot) {
		t.Fatal("removing the assignment changed the task snapshot or exposed unrelated company settings")
	}
	old := time.Now().UTC().Add(-48 * time.Hour)
	releaseExec(t, db, `UPDATE gateway_tasks SET status='cancelled',updated_at=$1 WHERE id=$2`, old, id)
	f.want(200, "POST", "/admin/retention/purge", testAdmin, "", map[string]any{
		"scope": qa, "task_payload_before": old.Add(time.Hour), "task_replay_before": old.Add(time.Hour),
	})
	purged := read()
	if !purged.SnapshotPurged || purged.Snapshot.Skills != nil || purged.Snapshot.Tools != nil ||
		purged.Snapshot.HarnessConfigured != nil || purged.Snapshot.DomainInstructionsConfigured != nil ||
		purged.Snapshot.Pricing == nil || *purged.Snapshot.Pricing != oldPrice || purged.Snapshot.AgentRevision != before.Snapshot.AgentRevision {
		t.Fatalf("unexpected snapshot after retention: %+v", purged.Snapshot)
	}
}

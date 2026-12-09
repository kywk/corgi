package gateway

import (
	"net/http"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestPostgresTaskAgentConfiguration(t *testing.T) {
	f := postgresFixture(t)
	policy := basicPolicy()
	f.project("alpha", policy, policy, "qa", "ops")
	f.project("beta", policy, policy, "qa", "ops")
	key := f.key("alpha", "qa").Token
	bKey := f.key("beta", "qa").Token
	admin := f.workspaceAdmin("alpha")
	db := adminTaskFixtureDB(t, f)
	qa := Scope{WorkspaceID: "qa", ProjectID: "alpha"}
	const catalog = "/admin/company-agents/" + testAgent
	const assignment = "/admin/projects/alpha/workspaces/qa/agents/" + testAgent
	const domain = "WB02-SYNTH-DOMAIN"
	oldPrice := AgentPricing{Kind: "fixed", AmountMinor: 9007199254740993, Currency: "USD"}
	newPrice := AgentPricing{Kind: "fixed", AmountMinor: 2468, Currency: "JPY"}
	f.addAgent(testAgent, "work", routeNone, 0, "records.read")
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]any{
		"pricing": oldPrice, "harness": ea3Instruction, "skills": []string{"records.review"},
	})
	f.want(200, "PUT", assignment, testAdmin, "", map[string]bool{"allow_project_customization": true})
	f.want(200, "PATCH", assignment, admin, "", map[string]any{"domain_instructions": domain, "skills": []string{}})
	f.assignAgent("alpha", "ops", testAgent)
	f.assignAgent("beta", "qa", testAgent)
	input := taskInput("wb02-old")
	id := f.submit(key, input)
	meta := unpack[Task](t, f.want(200, "GET", "/admin/tasks/"+id, testAdmin, "", nil))
	path := "/admin/tasks/" + id + "/agent-configuration"
	read := func() taskAgentConfiguration {
		res := f.want(200, "GET", path+"?project_id=alpha&workspace_id=qa", admin, "", nil)
		ea3NoSensitive(t, res, domain, "synthetic-task", "alice")
		out := unpack[taskAgentConfiguration](t, res)
		if out.Scope != qa || out.TaskID != id || out.AgentID != testAgent || !out.SubmittedAt.Equal(meta.CreatedAt) ||
			out.ObservedAt.Before(out.SubmittedAt) || out.SubmittedPolicyVersion != meta.PolicyVersion || out.Snapshot == nil {
			t.Fatalf("unexpected comparison response: %s", res.body)
		}
		return out
	}
	before := read()
	if before.Current == nil || !reflect.DeepEqual(&before.Current.taskAgentSettings, before.Snapshot) ||
		before.Snapshot.Pricing == nil || *before.Snapshot.Pricing != oldPrice || before.Snapshot.Skills == nil || len(before.Snapshot.Skills) != 0 ||
		before.Snapshot.HarnessConfigured == nil || !*before.Snapshot.HarnessConfigured ||
		before.Snapshot.DomainInstructionsConfigured == nil || !*before.Snapshot.DomainInstructionsConfigured {
		t.Fatalf("initial configuration did not match the stored task: %+v", before.Snapshot)
	}
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]any{"pricing": newPrice, "enabled": false})
	f.want(200, "PUT", assignment, testAdmin, "", map[string]bool{"allow_project_customization": false})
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
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]any{"enabled": true})
	input.WorkspaceID, input.IdempotencyKey = "ops", "wb02-other-workspace"
	opsID := f.submit(key, input)
	input.WorkspaceID, input.IdempotencyKey = "qa", "wb02-other-project"
	bID := f.submit(bKey, input)
	input.IdempotencyKey = "wb02-legacy"
	legacy := f.submit(key, input)
	ea3Exec(t, db, `UPDATE gateway_tasks SET agent_id='',agent_snapshot=NULL WHERE id=$1`, legacy)
	legacyResult := unpack[taskAgentConfiguration](t, f.want(200, "GET", "/admin/tasks/"+legacy+"/agent-configuration", admin, "", nil))
	if legacyResult.Snapshot != nil || legacyResult.Current != nil || legacyResult.SubmittedAt.IsZero() {
		t.Fatal("a task with no recorded Agent should preserve its time and have no comparison settings")
	}

	grants := map[string][]RoleAssignment{
		"workspace-admin": {{Role: workbenchWorkspaceAdmin, Scope: qa}},
		"operator":        {{Role: workbenchWorkspaceManager, Scope: qa}},
		"auditor":         {{Role: workbenchAudit, Scope: qa}},
		"mixed":           {{Role: workbenchWorkspaceAdmin, Scope: qa}, {Role: workbenchWorkspaceManager}},
	}
	scoped, _ := ea3OpenScoped(t, f, func(r *http.Request) (AdminIdentity, error) {
		id := r.Header.Get("X-EA3-Actor")
		return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Assignments: grants[id]}, nil
	})
	for _, actor := range []string{"workspace-admin", "mixed"} {
		ea3Scoped(t, scoped, 200, "GET", path, actor, nil)
		for _, deniedID := range []string{opsID, bID, "no-such-task"} {
			checkFault(t, ea3Scoped(t, scoped, 404, "GET", "/admin/tasks/"+deniedID+"/agent-configuration", actor, nil), "not_found")
		}
	}
	for _, actor := range []string{"operator", "auditor"} {
		checkFault(t, ea3Scoped(t, scoped, 403, "GET", path, actor, nil), "forbidden")
	}
	checkFault(t, f.want(404, "GET", path+"?project_id=alpha&workspace_id=ops", testAdmin, "", nil), "not_found")
	checkFault(t, f.want(400, "GET", path+"?workspace_id=qa", testAdmin, "", nil), "invalid_request")

	f.want(204, "DELETE", assignment, testAdmin, "", nil)
	removed := read()
	if removed.Current != nil || !reflect.DeepEqual(removed.Snapshot, before.Snapshot) {
		t.Fatal("removing the assignment changed the task snapshot or exposed unrelated company settings")
	}
	old := time.Now().UTC().Add(-48 * time.Hour)
	ea3Exec(t, db, `UPDATE gateway_tasks SET status='cancelled',updated_at=$1 WHERE id=$2`, old, id)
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

package gateway

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestAgentResourcePolicyResolutionPostgres(t *testing.T) {
	f := postgresFixture(t)
	basePolicy := basicPolicy("qa")
	f.project("alpha", basePolicy, basePolicy)
	consumer := f.key("alpha", RoleProject, "qa").Token
	admin := f.key("alpha", RoleProjectAdmin).Token
	const agentID = "policy-resolution"
	const company = "/admin/company-agents/" + agentID
	const assignment = "/admin/projects/alpha/workspaces/qa/agents/" + agentID
	platform, oldRef := publishTestAgentResource(f, platformAgentResourcesPath, "harness", "Earlier instructions.")
	upgrade := agentResourceTestSettings("Pinned mandatory instructions.")
	upgrade.RequiredTools = []string{}
	f.want(200, "PUT", platform+"/draft", testAdmin, "", agentResourceTestPut(1, 0, upgrade))
	version := unpack[AgentResourceVersion](t, f.want(200, "POST", platform+"/publish", testAdmin, "", agentResourceTestPublish(2, "second-harness")))
	fixedRef := agentresources.Ref{ResourceID: oldRef.ResourceID, Revision: version.Revision}
	_, projectSkill := publishTestAgentResource(f, alphaAgentResourcesPath, "skill", "Project vocabulary.")

	f.addAgent(agentID, "work", routeNone, 0, "records.read")
	catalog := agentresources.Catalog{
		HarnessRefs: []agentresources.Ref{}, AllowedHarnessRefs: []agentresources.Ref{oldRef, fixedRef},
		RequiredSkillRefs: []agentresources.Ref{}, AllowedSkillRefs: []agentresources.Ref{},
		DefaultSkillRefs: []agentresources.Ref{}, ManualSkills: []agentresources.ManualSkill{},
	}
	f.want(200, "PATCH", company, testAdmin, "", map[string]any{"agent_resources": catalog})
	agent := unpack[CompanyAgent](t, f.want(200, "GET", company, testAdmin, "", nil))
	f.want(200, "PUT", assignment, testAdmin, "", map[string]any{
		"allow_project_customization": true,
		"agent_resource_delegation":   agentresources.Delegation{HarnessSupplement: true, UseProjectSkills: true},
	})
	custom := agentresources.Customization{
		HarnessRefs: []agentresources.Ref{}, ProjectSkillRefs: []agentresources.Ref{projectSkill},
		ManualSkills: []agentresources.ManualSkill{},
	}
	assigned := unpack[WorkspaceAgentAssignment](t, f.want(200, "PATCH", assignment, admin, "", map[string]any{"agent_resources": custom}))
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	noTools := []string{}
	writeResourcePolicyResolutionFixture(t, db, fixedRef.ResourceID, 1, "alpha", agentresources.PlatformPolicyRule{
		State: agentresources.PlatformPolicyRequired, ResourceRevision: fixedRef.Revision, ToolAllowlist: &noTools,
	})
	ea3Exec(t, db, `INSERT INTO gateway_agent_resource_policy_project_modes
		(project_id,mode,version,actor,reason,updated_at) VALUES ('alpha','enforced',1,'{}','test',clock_timestamp())
		ON CONFLICT(project_id) DO UPDATE SET mode='enforced'`)
	previewBody := map[string]any{"agent_revision": agent.Revision, "assignment_revision": assigned.Revision}
	previewPath := assignment + "/agent-resources/preview"
	legacy := unpack[agentResourcePreview](t, f.want(200, "POST", previewPath, admin, "", previewBody))
	if len(legacy.Blockers) != 1 || legacy.Blockers[0].Code != "policy_denied" || legacy.Resolution != nil || legacy.PolicyResolution != nil {
		t.Fatalf("old preview must report the v2 requirement: %+v", legacy)
	}
	got, err := f.exchange("POST", previewPath, admin, "", previewBody, func(r *http.Request) {
		r.Header.Set(agentresources.PolicyProtocolHeader, "2")
	})
	if err != nil || got.code != http.StatusOK {
		t.Fatalf("preview: %d %s (%v)", got.code, got.body, err)
	}
	preview := unpack[agentResourcePreview](t, got)
	policy := preview.PolicyResolution
	if len(preview.Blockers) != 0 || policy == nil || !policy.RequiresV2() || preview.Resolution != nil {
		t.Fatalf("unexpected policy preview: %+v", preview)
	}
	allowed := preview.PlatformOptions["allowed_harness_refs"]
	if len(allowed) != 1 || allowed[0].Ref != fixedRef {
		t.Fatalf("unexpected allowed refs: %+v", allowed)
	}
	layers := policy.Resolution.InstructionLayers
	if len(layers[0].Entries) != 1 || *layers[0].Entries[0].Ref != fixedRef || layers[0].Entries[0].TextBody != "" ||
		layers[0].Entries[0].PolicySource != "project_override" || len(layers[1].Entries) != 1 ||
		*layers[1].Entries[0].Ref != projectSkill {
		t.Fatalf("required and Project resources did not resolve separately: %+v", layers)
	}
	in := taskInput("managed-policy-task")
	in.AgentID = agentID
	taskID := f.submit(consumer, in)
	readSnapshot := func() CompanyAgentSnapshot {
		t.Helper()
		var raw []byte
		if err := db.QueryRow(`SELECT agent_snapshot FROM gateway_tasks WHERE id=$1`, taskID).Scan(&raw); err != nil {
			t.Fatal(err)
		}
		return unpack[CompanyAgentSnapshot](t, wireResponse{body: raw})
	}
	snapshot := readSnapshot()
	if snapshot.ResourcePolicy == nil || snapshot.ResourcePolicy.PolicySnapshotDigest != policy.PolicySnapshotDigest ||
		len(snapshot.Tools) != 0 || snapshot.Resources == nil || !snapshot.Resources.VerifyText() {
		t.Fatalf("task snapshot differs from preview: %+v", snapshot)
	}
	custom.HarnessRefs = []agentresources.Ref{oldRef}
	conflict := f.want(409, "PATCH", assignment, admin, "", map[string]any{"agent_resources": custom})
	problem := unpack[map[string]AgentResourceProblem](t, conflict)["error"]
	if problem.Code != "resource_reference_conflict" || problem.Field != "/customization/agent_resources/harness_refs/0" {
		t.Fatalf("unexpected fixed version conflict: %s", conflict.body)
	}

	ea3Exec(t, db, `INSERT INTO gateway_agent_resource_policy_emergencies
		(id,resource_id,policy_revision,actor,reason,created_at)
		VALUES ('resolution-block',$1,1,'{}','test',clock_timestamp())`, fixedRef.ResourceID)
	ea3Exec(t, db, `INSERT INTO gateway_agent_resource_policy_emergency_blocks
		(operation_id,resource_id,project_id) VALUES ('resolution-block',$1,'alpha')`, fixedRef.ResourceID)
	writeResourcePolicyResolutionFixture(t, db, fixedRef.ResourceID, 2, "", agentresources.PlatformPolicyRule{})
	newInput := in
	newInput.IdempotencyKey = "managed-policy-after-block"
	checkFault(t, f.want(409, "POST", "/tasks", consumer, "alice", newInput), "resource_policy_emergency_disabled")
	checkFault(t, f.want(409, "POST", "/tasks", consumer, "alice", in), "resource_policy_emergency_disabled")
	if readSnapshot().ResourcePolicy.PolicySnapshotDigest != policy.PolicySnapshotDigest {
		t.Fatal("new policy changed the already accepted task")
	}
}

func writeResourcePolicyResolutionFixture(t *testing.T, db *sql.DB, resourceID string, revision int64, projectID string, rule agentresources.PlatformPolicyRule) {
	t.Helper()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if projectID != "" {
		raw, err := json.Marshal(rule)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO gateway_agent_resource_policy_project_overrides
			(resource_id,policy_revision,project_id,rule) VALUES ($1,$2,$3,$4)`, resourceID, revision, projectID, string(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO gateway_agent_resource_policy_versions
		(resource_id,revision,previous_revision,draft_version,baseline,author,published_by,published_at,reason,clear_emergency_disable_ids,preflight,review)
		VALUES ($1,$2,NULLIF($2::bigint-1,0),$2,'{"state":"blocked"}','{}','{}',clock_timestamp(),'test','{}','{}','{}')`,
		resourceID, revision); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO gateway_agent_resource_policy_current (resource_id,revision,draft_version)
		VALUES ($1,$2,$2) ON CONFLICT(resource_id) DO UPDATE SET revision=$2,draft_version=$2`, resourceID, revision); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

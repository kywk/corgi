package gateway

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestAgentResourceRevocationAndRetentionPostgres(t *testing.T) {
	const nodeID = "revoke-resource-worker"
	admin := releaseTestAdmin(map[string][]RoleAssignment{"root": {{Role: workbenchSuperadmin}}, policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}}})
	admin.AgentResourcePolicyHostApprovals = resourceNodeAdmin(nodeID).AgentResourcePolicyHostApprovals
	f := newPostgresFixture(t).withReleaseAdmin(admin)
	policy := basicPolicy()
	policy.ModelRequestBudget = 100
	f.project("alpha", policy, policy, "qa")
	consumer := f.key("alpha", "qa").Token

	path, ref := publishTestAgentResource(f, alphaAgentResourcesPath, "skill", "Use a short answer.")
	const agent = "revoke-resource-agent"
	const agentPath = "/admin/workspaces/alpha/projects/qa/agents/" + agent
	seedResourceGatewayModel(t, f, "alpha")
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", resourceGatewayAgent(agent))
	f.want(200, "PUT", agentPath, testAdmin, "", map[string]any{
		"allow_project_customization": true,
		"agent_resource_delegation":   agentresources.Delegation{UseProjectSkills: true},
	})
	selection := agentresources.Customization{
		HarnessRefs: []agentresources.Ref{}, ProjectSkillRefs: []agentresources.Ref{ref}, ManualSkills: []agentresources.ManualSkill{},
	}
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"agent_resources": selection})
	publishResourceTestAgents(t, f, Scope{WorkspaceID: "alpha", ProjectID: "qa"}, 0, agent)
	archive := map[string]string{"change_reason_code": "retired", "idempotency_key": "archive-revoke-fixture"}
	f.want(200, "POST", path+"/archive", testAdmin, "", archive)
	// Archiving blocks new bindings but the current binding remains usable.
	body := resourceTaskInput("archive-still-bound", agent)
	first := f.submit(consumer, body)
	body.IdempotencyKey = "archive-queued"
	second := f.submit(consumer, body)

	project := NodeProject{WorkspaceID: "alpha", ProjectID: "qa"}
	n := resourceTestNode(f, nodeID, project)
	caps := resourceCapabilities(agentresources.MaxResolveBytes)
	f.want(200, "POST", "/nodes/"+nodeID+"/register", n, "", resourceNodeReport(&caps))
	running := f.claim(200, nodeID, n, "revoke-running")
	if running.TaskID != first {
		t.Fatalf("unexpected first claim: %s", running.TaskID)
	}

	revoke := map[string]string{"change_reason_code": "removed", "idempotency_key": "revoke-one"}
	checkFault(t, f.want(403, "POST", path+"/versions/1/revoke", testAdmin, "", revoke), "forbidden")
	stopped := unpack[AgentResourceVersion](t, f.releaseWant(200, "POST", path+"/versions/1/revoke", "root", revoke))
	retry := unpack[AgentResourceVersion](t, f.releaseWant(200, "POST", path+"/versions/1/revoke", "root", revoke))
	if stopped.Revocation == nil || retry.Revocation == nil || !retry.Revocation.At.Equal(stopped.Revocation.At) {
		t.Fatalf("revoke receipt was not replayed: %+v, %+v", stopped, retry)
	}
	if queued := f.task(consumer, second); queued.Status != "cancelled" || queued.ReasonCode != "resource_revoked" {
		t.Fatalf("queued work not stopped: %+v", queued)
	}
	beat := f.beat("/nodes/"+nodeID, n, nil)
	ea3NoSensitive(t, beat, "Use a short answer.", "text_body", "asset_id")
	if !strings.Contains(string(beat.body), `"cancel_requested":true`) || !strings.Contains(string(beat.body), "resource_revoked") {
		t.Fatalf("node did not receive a compact revocation: %s", beat.body)
	}
	f.want(200, "POST", "/nodes/"+nodeID+"/attempts/"+running.AttemptID+"/finish", n, "", map[string]any{
		"lease_version": running.LeaseVersion, "status": "cancelled", "reclaimed": true,
	})
	checkFault(t, f.want(409, "POST", "/tasks", consumer, "alice", body), "resource_revoked")
	body.IdempotencyKey = "revoked-new"
	checkFault(t, f.want(409, "POST", "/tasks", consumer, "alice", body), "resource_revoked")

	selection.ProjectSkillRefs = []agentresources.Ref{}
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"agent_resources": selection})
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	publishResourceTestAgents(t, f, scope, 1, agent)
	var cutoff time.Time
	if err := f.releaseDB().QueryRow("SELECT clock_timestamp()").Scan(&cutoff); err != nil {
		t.Fatal(err)
	}
	f.releaseWant(http.StatusOK, "POST", "/admin/retention/purge", "root", map[string]any{
		"scope": scope, "task_payload_before": cutoff, "task_replay_before": cutoff,
		"audit_before": cutoff, "export_before": cutoff, "agent_resource_before": cutoff,
	})
	post := unpack[AgentResourceVersion](t, f.releaseWant(200, "GET", path+"/versions/1", "root", nil))
	if post.Settings != nil || post.BodyPurgedAt == nil || post.Status != "revoked" || post.TextSHA256 == "" {
		t.Fatalf("purge did not retain only version metadata: %+v", post)
	}
	detail := f.releaseWant(200, "GET", "/admin/tasks/"+first+"/agent-configuration", "root", nil)
	result := unpack[taskAgentConfiguration](t, detail)
	if !result.SnapshotPurged || result.Snapshot == nil || result.Snapshot.AgentResources == nil ||
		result.Snapshot.AgentResources.ManifestSHA256 == "" || len(result.AgentResourcePolicyDeliveries) != 1 {
		t.Fatalf("task metadata missing after purge: %s", detail.body)
	}
}

package gateway

import (
	"net/http"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

func TestAgentResourceRevocationAndRetentionPostgres(t *testing.T) {
	f := newPostgresFixture(t).withReleaseAdmin(releaseTestAdmin(map[string][]RoleAssignment{
		"root": {{Role: workbenchSuperadmin}},
	}))
	policy := basicPolicy()
	f.project("alpha", policy, policy, "qa")
	consumer := f.key("alpha", "qa").Token

	path, ref := publishTestAgentResource(f, platformAgentResourcesPath, "harness", "Use a short answer.")
	const agent = "revoke-resource-agent"
	const agentPath = "/admin/company-agents/" + agent
	f.addAgent(agent, "work", routeNone, 0)
	catalog := agentresources.Catalog{
		HarnessRefs: []agentresources.Ref{ref}, AllowedHarnessRefs: []agentresources.Ref{},
		RequiredSkillRefs: []agentresources.Ref{}, AllowedSkillRefs: []agentresources.Ref{},
		DefaultSkillRefs: []agentresources.Ref{}, ManualSkills: []agentresources.ManualSkill{},
	}
	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"agent_resources": catalog})
	f.assignAgent("alpha", "qa", agent)
	archive := map[string]string{"change_reason_code": "retired", "idempotency_key": "archive-revoke-fixture"}
	f.want(200, "POST", path+"/archive", testAdmin, "", archive)
	// Archiving blocks new bindings but the current binding remains usable.
	body := taskInput("archive-still-bound")
	body.Target.ID = agent
	first := f.submit(consumer, body)
	body.IdempotencyKey = "archive-queued"
	second := f.submit(consumer, body)

	nodeID := "revoke-resource-worker"
	n := f.node(nodeID, "self_managed", "alpha")
	f.want(200, "POST", "/nodes/"+nodeID+"/heartbeat", n, "", map[string]any{
		"agent_resource_capabilities": agentresources.Capabilities{
			ManifestVersions: []int{1}, ContentFormats: []string{"text/plain"}, MaxResolvedTextBytes: 32768,
		},
	})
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
	heartbeat := unpack[nodeHeartbeat](t, f.want(200, "POST", "/nodes/"+nodeID+"/heartbeat", n, "", nil))
	if len(heartbeat.Assignments) != 1 || !heartbeat.Assignments[0].CancelRequested ||
		heartbeat.Assignments[0].AssignmentWork != nil || heartbeat.Assignments[0].ReasonCode != "resource_revoked" {
		t.Fatalf("node did not receive a compact revocation: %+v", heartbeat)
	}
	f.want(200, "POST", "/nodes/"+nodeID+"/attempts/"+running.AttemptID+"/finish", n, "", map[string]any{
		"lease_version": running.LeaseVersion, "status": "cancelled", "reclaimed": true,
	})
	if replay := f.submit(consumer, body); replay != second {
		t.Fatalf("replay after resource revocation returned %s, want %s", replay, second)
	}
	body.IdempotencyKey = "revoked-new"
	checkFault(t, f.want(409, "POST", "/tasks", consumer, "alice", body), "resource_revoked")

	f.want(200, "PATCH", agentPath, testAdmin, "", map[string]any{"agent_resources": agentresources.Catalog{
		HarnessRefs: []agentresources.Ref{}, AllowedHarnessRefs: []agentresources.Ref{},
		RequiredSkillRefs: []agentresources.Ref{}, AllowedSkillRefs: []agentresources.Ref{},
		DefaultSkillRefs: []agentresources.Ref{}, ManualSkills: []agentresources.ManualSkill{},
	}})
	cutoff := time.Now().UTC()
	f.releaseWant(http.StatusOK, "POST", "/admin/retention/purge", "root", map[string]any{
		"scope": Scope{}, "task_payload_before": cutoff, "task_replay_before": cutoff,
		"audit_before": cutoff, "export_before": cutoff, "agent_resource_before": cutoff,
	})
	post := unpack[AgentResourceVersion](t, f.releaseWant(200, "GET", path+"/versions/1", "root", nil))
	if post.Settings != nil || post.BodyPurgedAt == nil || post.Status != "revoked" || post.TextSHA256 == "" {
		t.Fatalf("purge did not retain only version metadata: %+v", post)
	}
	detail := f.releaseWant(200, "GET", "/admin/tasks/"+first+"/agent-configuration", "root", nil)
	result := unpack[taskAgentConfiguration](t, detail)
	if !result.SnapshotPurged || result.Snapshot == nil || result.Snapshot.AgentResources == nil ||
		result.Snapshot.AgentResources.ManifestSHA256 == "" || len(result.AgentResourceDeliveries) != 1 {
		t.Fatalf("task metadata missing after purge: %s", detail.body)
	}
}

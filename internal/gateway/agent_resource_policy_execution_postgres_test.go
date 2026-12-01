package gateway

import (
	"bytes"
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
	corgiruntime "github.com/whippet/corgi/runtime"
)

func TestAgentResourcePolicyVerifiedDeliveryPostgres(t *testing.T) {
	t.Helper()
	const approvedNode = "approved-runner"
	const project = "project-a"
	capabilities := []string{agentresources.GatewayToolsOnly, agentresources.GatewayVerifiedFinish, agentresources.LayeredLoad}
	admin := releaseTestAdmin(map[string][]Grant{
		policyTestAuthor:   {{Role: RolePlatformAdmin}},
		policyTestReviewer: {{Role: RolePlatformAdmin}},
	})
	admin.AgentResourcePolicyEnforcementEnabled = true
	admin.AgentResourcePolicyHostApprovals = []AgentResourcePolicyHostApproval{{
		NodeID: approvedNode, ProjectID: project, WorkspaceID: "qa", ModelRoute: routeNone,
		RuntimeCapabilities: capabilities,
	}}
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = time.Minute, 3*time.Minute
	f = f.withReleaseAdmin(admin)
	p := basicPolicy("qa")
	for _, id := range []string{project, "project-b"} {
		f.project(id, p, p)
	}
	f.addAgent(testAgent, "work", routeNone, 0, "records.read")
	f.assignAgent(project, "qa", testAgent)
	f.assignAgent("project-b", "qa", testAgent)
	consumer := f.key(project, RoleProject, "qa").Token
	otherConsumer := f.key("project-b", RoleProject, "qa").Token
	path, ref := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "skill", "verified", "Protect the final output.")
	literals := []string{"fixture-account", "fixture-account 903"}
	profile, ok := newRedactionProfile(literals)
	if !ok {
		t.Fatal("fixture profile rejected")
	}
	db := f.releaseDB()
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_policy_step_profiles
		(profile_id,profile_revision,project_id,sha256) VALUES ('qa-mask',1,$1,$2)`, project, profile.digest)
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_redaction_profiles
		(profile_id,profile_revision,literals) VALUES ('qa-mask',1,$1)`, pq.Array(literals))
	rule := agentResourcePolicyTestOverride(project, agentresources.PlatformPolicyRequired, 1)
	rule.Rule.ToolAllowlist = &[]string{}
	rule.Rule.RequiredSteps = []agentresources.PlatformPolicyStep{{
		StepID: "mask", StepType: redactLiteralsStep, ContractRevision: 1, ProfileID: "qa-mask", ProfileRevision: 1,
	}}
	agentResourcePolicyTestPublish(f, path, f.releaseWant(200, "PUT", path+"/draft", policyTestAuthor,
		agentResourcePolicyTestDraft(0, 0, rule)), "publish-required-step")

	legacy := f.node("legacy-runner", "self_managed", project, "project-b")
	unapproved := f.node("unapproved-runner", "self_managed", project)
	approved := f.node(approvedNode, "self_managed", project)
	offer := resourceCapabilities(agentresources.MaxResolveBytes)
	offer.ManifestVersions, offer.RuntimeCapabilities = []int{1, 2}, capabilities
	for _, n := range []struct{ id, token string }{{"unapproved-runner", unapproved}, {approvedNode, approved}} {
		f.want(200, "POST", "/nodes/"+n.id+"/register", n.token, "", map[string]any{
			"capabilities": []string{"work"}, "agent_resource_capabilities": offer,
		})
	}
	claim := func(status int, node, token, task, key string) corgiruntime.Assignment {
		t.Helper()
		out := f.want(status, "POST", "/nodes/"+node+"/claim", token, "", map[string]string{"task_id": task, "request_id": key})
		if status != http.StatusOK {
			return corgiruntime.Assignment{}
		}
		return unpack[struct{ Assignment corgiruntime.Assignment }](t, out).Assignment
	}
	id := f.submit(consumer, taskInput("verified-task"))
	other := f.submit(otherConsumer, taskInput("other-project"))
	claim(204, "legacy-runner", legacy, id, "legacy-denied")
	claim(204, "unapproved-runner", unapproved, id, "unapproved-denied")
	plain := claim(200, "legacy-runner", legacy, other, "other-accepted")
	if plain.PolicyResources != nil {
		t.Fatal("the platform resource leaked into an excluded Project")
	}
	a := claim(200, approvedNode, approved, id, "protected-accepted")
	if a.PolicyResources == nil || !a.PolicyResources.VerifyText() || a.PolicyResources.ResultMode != agentresources.GatewayVerified ||
		len(a.Tools) != 0 || len(a.PolicyResources.InstructionLayers[0].Entries) != 1 ||
		*a.PolicyResources.InstructionLayers[0].Entries[0].Ref != ref {
		t.Fatalf("wrong protected assignment: %+v", a.PolicyResources)
	}
	operationPath := "/nodes/" + approvedNode + "/attempts/" + a.AttemptID
	finish := map[string]any{"lease_version": a.LeaseVersion, "status": "succeeded", "reclaimed": true, "output": "Customer fixture-account 903."}
	checkFault(t, f.want(409, "POST", operationPath+"/finish", approved, "", finish), "resource_policy_load_required")
	f.want(200, "POST", operationPath+"/agent-resources/loaded", approved, "", map[string]any{
		"lease_version": a.LeaseVersion, "event_id": "loaded", "status": "loaded",
		"manifest_sha256": a.PolicyResources.ManifestSHA256, "policy_snapshot_digest": a.PolicyResources.PolicySnapshotDigest,
	})
	checkFault(t, f.want(403, "POST", operationPath+"/tool-grants", approved, "", map[string]any{
		"lease_version": a.LeaseVersion, "call_id": "denied", "tool_id": "records.read", "arguments": map[string]any{},
	}), "policy_denied")
	result := f.want(200, "POST", operationPath+"/finish", approved, "", finish)
	if again := f.want(200, "POST", operationPath+"/finish", approved, "", finish); !bytes.Equal(
		jsonHash(unpack[Task](t, again)), jsonHash(unpack[Task](t, result))) {
		t.Fatal("finish replay changed the receipt")
	}
	refOutput := unpack[verifiedTaskResult](t, f.want(200, "GET", "/tasks/"+id+"/result", consumer, "alice", nil))
	if refOutput.Output != "Customer [REDACTED]." || refOutput.OutputSHA256 != textSHA256(refOutput.Output) {
		t.Fatalf("wrong verified delivery: %+v", refOutput)
	}
	releaseExec(t, db, `UPDATE gateway_agent_resource_verified_results SET output=$2 WHERE attempt_id=$1`,
		a.AttemptID, []byte("substituted fixture output"))
	checkFault(t, f.want(409, "GET", "/tasks/"+id+"/result", consumer, "alice", nil), "resource_policy_result_mismatch")
	releaseExec(t, db, `UPDATE gateway_agent_resource_verified_results SET output=$2 WHERE attempt_id=$1`, a.AttemptID, []byte(refOutput.Output))
	f.want(404, "GET", "/tasks/"+id+"/result", otherConsumer, "alice", nil)
	diagnostics := f.want(200, "GET", "/admin/tasks/"+id+"/agent-configuration", testAdmin, "", nil)
	if bytes.Contains(diagnostics.body, []byte("fixture-account")) || bytes.Contains(diagnostics.body, []byte("Protect the final output.")) {
		t.Fatal("diagnostics leaked payload")
	}
	comparison := unpack[taskAgentConfiguration](t, diagnostics)
	if len(comparison.AgentResourcePolicyDeliveries) != 1 || len(comparison.AgentResourcePolicyDeliveries[0].StepEvidence) != 1 {
		t.Fatal("diagnostics lost trusted evidence")
	}

	running := f.submit(consumer, taskInput("running-during-disable"))
	b := claim(200, approvedNode, approved, running, "cancel-me")
	queued := f.submit(consumer, taskInput("queued-during-disable"))
	disable := unpack[agentResourcePolicyDisable](t, f.releaseWant(202, "POST", path+"/emergency-disable", policyTestAuthor,
		map[string]any{"scope": agentResourcePolicyDisableScope{Kind: "projects", ProjectIDs: []string{project}},
			"confirm": true, "reason": "fixture-incident", "idempotency_key": "disable-once"}))
	checkFault(t, f.want(409, "GET", "/tasks/"+id+"/result", consumer, "alice", nil), "resource_policy_emergency_disabled")
	checkFault(t, f.want(409, "POST", operationPath+"/finish", approved, "", finish), "resource_policy_emergency_disabled")
	if task := f.task(consumer, queued); task.Status != "cancelled" {
		t.Fatalf("queued task not stopped: %s", task.Status)
	}
	beat := f.want(200, "POST", "/nodes/"+approvedNode+"/heartbeat", approved, "", map[string]any{"leases": []any{}})
	if !bytes.Contains(beat.body, []byte(b.AttemptID)) || !bytes.Contains(beat.body, []byte("\"cancel_requested\":true")) ||
		bytes.Contains(beat.body, []byte("Protect the final output.")) {
		t.Fatalf("wrong cancellation signal: %s", beat.body)
	}
	f.want(200, "POST", "/nodes/"+approvedNode+"/attempts/"+b.AttemptID+"/finish", approved, "",
		map[string]any{"lease_version": b.LeaseVersion, "status": "cancelled", "reclaimed": true})
	progress := unpack[struct {
		Targets []agentResourcePolicyEmergencyTarget
	}](t,
		f.releaseWant(200, "GET", path+"/emergency-disables/"+disable.DisableID, policyTestAuthor, nil))
	for _, want := range []string{"cancel_confirmed", "claim_blocked", "result_revoked"} {
		if !slices.ContainsFunc(progress.Targets, func(target agentResourcePolicyEmergencyTarget) bool { return target.State == want }) {
			t.Fatalf("missing %s in %+v", want, progress.Targets)
		}
	}
}

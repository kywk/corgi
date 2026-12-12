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
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor:   {{Role: workbenchSuperadmin}},
		policyTestReviewer: {{Role: workbenchSuperadmin}},
	})
	admin.AgentResourcePolicyHostApprovals = []AgentResourcePolicyHostApproval{{
		NodeID: approvedNode, ProjectID: project, WorkspaceID: "qa", ModelRoute: routeGateway,
		RuntimeCapabilities: capabilities,
	}}
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = time.Minute, 3*time.Minute
	f = f.withReleaseAdmin(admin)
	p := basicPolicy()
	p.ModelRequestBudget = 100
	f.project("qa", p, p, project)
	f.project("other", p, p, project)
	seedResourceGatewayModel(t, f, "qa", "other")
	aConfig := resourceGatewayAgent(testAgent)
	aConfig.Tools = []string{"records.read"}
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", aConfig)
	for _, workspaceID := range []string{"qa", "other"} {
		f.want(200, "PUT", releaseProjectPath(Scope{WorkspaceID: workspaceID, ProjectID: project})+"/agents/"+testAgent, testAdmin, "",
			map[string]bool{"allow_project_customization": false})
	}
	consumer := f.key("qa", project).Token
	otherConsumer := f.key("other", project).Token
	path, ref := agentResourcePolicyTestResource(f, platformAgentResourcesPath, "skill", "verified", "Protect the final output.")
	literals := []string{"fixture-account", "fixture-account 903"}
	profile, ok := newRedactionProfile(literals)
	if !ok {
		t.Fatal("fixture profile rejected")
	}
	db := f.releaseDB()
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_policy_step_profiles
		(profile_id,profile_revision,workspace_id,project_id,sha256) VALUES ('qa-mask',1,'qa',$1,$2)`, project, profile.digest)
	releaseExec(t, db, `INSERT INTO gateway_agent_resource_redaction_profiles
		(profile_id,profile_revision,literals) VALUES ('qa-mask',1,$1)`, pq.Array(literals))
	rule := agentResourcePolicyTestOverride(project, agentresources.PlatformPolicyRequired, 1)
	rule.Rule.ToolAllowlist = &[]string{}
	rule.Rule.RequiredSteps = []agentresources.PlatformPolicyStep{{
		StepID: "mask", StepType: redactLiteralsStep, ContractRevision: 1, ProfileID: "qa-mask", ProfileRevision: 1,
	}}
	agentResourcePolicyTestPublish(f, path, f.releaseWant(200, "PUT", path+"/draft", policyTestAuthor,
		agentResourcePolicyTestDraft(0, 0, rule)), "publish-required-step")

	for _, workspaceID := range []string{"qa", "other"} {
		publishResourceTestAgents(t, f, Scope{WorkspaceID: workspaceID, ProjectID: project}, 0, testAgent)
	}

	proj := NodeProject{WorkspaceID: "qa", ProjectID: project}
	otherProj := NodeProject{WorkspaceID: "other", ProjectID: project}
	unapproved := resourceTestNode(f, "unapproved-runner", proj)
	approved := resourceTestNode(f, approvedNode, proj, otherProj)
	offer := resourceCapabilities(agentresources.MaxResolveBytes)
	offer.RuntimeCapabilities = capabilities
	f.want(200, "POST", "/nodes/unapproved-runner/register", unapproved, "", resourceNodeReport(&offer))
	f.want(200, "POST", "/nodes/"+approvedNode+"/register", approved, "", resourceNodeReport(&offer))
	claim := func(status int, node, token, task, key string) corgiruntime.Assignment {
		t.Helper()
		out := f.want(status, "POST", "/nodes/"+node+"/claim", token, "", map[string]string{"task_id": task, "request_id": key})
		if status != http.StatusOK {
			return corgiruntime.Assignment{}
		}
		return unpack[struct{ Assignment corgiruntime.Assignment }](t, out).Assignment
	}
	id := f.invoke(consumer, resourceTaskInput("verified-task", testAgent), nil)
	other := f.invoke(otherConsumer, resourceTaskInput("other-project", testAgent), nil)
	claim(204, "unapproved-runner", unapproved, id, "unapproved-denied")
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
	readResult := func(token string, want error) verifiedTaskResult {
		t.Helper()
		var result verifiedTaskResult
		err := f.app.evaluationTx(t.Context(), func(op *operation) error {
			a, err := op.resolveConsumer(token)
			if err != nil {
				return err
			}
			op.actor = a
			pub, err := op.invocationTarget(testAgent, "read")
			if err != nil {
				return err
			}
			if _, err := op.lockInvocation(pub, id); err != nil {
				return err
			}
			task, err := op.task(id)
			if err != nil {
				return err
			}
			if err = op.checkTaskResourcePolicy(task); err != nil {
				return err
			}
			result, err = op.readVerifiedTaskResult(task)
			return err
		})
		if err != want {
			t.Fatalf("verified result: got %v, want %v", err, want)
		}
		return result
	}
	refOutput := readResult(consumer, nil)
	if refOutput.Output != "Customer [REDACTED]." || refOutput.OutputSHA256 != textSHA256(refOutput.Output) {
		t.Fatalf("wrong verified delivery: %+v", refOutput)
	}
	releaseExec(t, db, `UPDATE gateway_agent_resource_verified_results SET output=$2 WHERE attempt_id=$1`,
		a.AttemptID, []byte("substituted fixture output"))
	readResult(consumer, errResourcePolicyResultMismatch)
	releaseExec(t, db, `UPDATE gateway_agent_resource_verified_results SET output=$2 WHERE attempt_id=$1`, a.AttemptID, []byte(refOutput.Output))
	readResult(otherConsumer, errNotFound)
	diagnostics := f.want(200, "GET", "/admin/tasks/"+id+"/agent-configuration", testAdmin, "", nil)
	if bytes.Contains(diagnostics.body, []byte("fixture-account")) || bytes.Contains(diagnostics.body, []byte("Protect the final output.")) {
		t.Fatal("diagnostics leaked payload")
	}
	comparison := unpack[taskAgentConfiguration](t, diagnostics)
	if len(comparison.AgentResourcePolicyDeliveries) != 1 || len(comparison.AgentResourcePolicyDeliveries[0].StepEvidence) != 1 {
		t.Fatal("diagnostics lost trusted evidence")
	}

	trace := unpack[taskDiagnostic](t, f.want(200, "GET", "/admin/tasks/"+id+"/diagnostics", testAdmin, "", nil))
	if trace.Config.PolicySnapshotDigest != a.PolicyResources.PolicySnapshotDigest || len(trace.Attempts) != 1 ||
		trace.Attempts[0].PolicyDelivery == nil || len(trace.Attempts[0].PolicyDelivery.StepEvidence) != 1 {
		t.Fatalf("diagnostics lost the resource policy digests or evidence: %+v", trace)
	}

	running := f.invoke(consumer, resourceTaskInput("running-during-disable", testAgent), nil)
	b := claim(200, approvedNode, approved, running, "cancel-me")
	queued := f.invoke(consumer, resourceTaskInput("queued-during-disable", testAgent), nil)
	disable := unpack[agentResourcePolicyDisable](t, f.releaseWant(202, "POST", path+"/emergency-disable", policyTestAuthor,
		map[string]any{"scope": agentResourcePolicyDisableScope{Kind: "projects", Projects: []Scope{{WorkspaceID: "qa", ProjectID: project}}},
			"confirm": true, "reason": "fixture-incident", "idempotency_key": "disable-once"}))
	readResult(consumer, errResourcePolicyEmergencyDisabled)
	checkFault(t, f.want(409, "POST", operationPath+"/finish", approved, "", finish), "resource_policy_emergency_disabled")
	if task := f.adminTask(queued); task.Status != "cancelled" {
		t.Fatalf("queued task not stopped: %s", task.Status)
	}
	beat := f.beat("/nodes/"+approvedNode, approved, nil)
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
	if task := f.adminTask(other); task.Status != "queued" || task.ReasonCode == errResourcePolicyEmergencyDisabled.Code {
		t.Fatalf("emergency escaped its Workspace: %+v", task)
	}
	for _, want := range []string{"cancel_confirmed", "claim_blocked", "result_revoked"} {
		if !slices.ContainsFunc(progress.Targets, func(target agentResourcePolicyEmergencyTarget) bool {
			return target.State == want && target.WorkspaceID == "qa" && target.ProjectID == project
		}) {
			t.Fatalf("missing %s in %+v", want, progress.Targets)
		}
	}
}

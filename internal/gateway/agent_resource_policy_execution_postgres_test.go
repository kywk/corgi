package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/lib/pq"
	"github.com/whippet/corgi/internal/agentresources"
	"github.com/whippet/corgi/internal/artifact"
	corgiruntime "github.com/whippet/corgi/runtime"
)

func TestAgentResourcePolicyVerifiedDeliveryPostgres(t *testing.T) {
	t.Helper()
	const approvedNode = "approved-runner"
	const project = fixtureProjectA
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
	f.config.PublicBaseURL = "https://example.invalid"
	f.config.Artifacts = &ArtifactConfig{Backend: "local", LocalDir: t.TempDir()}
	f.config.HeartbeatInterval, f.config.LeaseTTL = time.Minute, 3*time.Minute
	f = f.withReleaseAdmin(admin)
	p := basicPolicy()
	p.ModelRequestBudget = 100
	f.project("qa", p, p, project, fixtureProjectB)
	f.project("other", p, p, project)
	seedResourceGatewayModel(t, f, "qa", "other")
	aConfig := resourceGatewayAgent(testAgent)
	aConfig.Tools = []string{"records.read"}
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", aConfig)
	for _, workspaceID := range []string{"qa", "other"} {
		f.want(200, "PUT", releaseProjectPath(Scope{WorkspaceID: workspaceID, ProjectID: project})+"/agents/"+testAgent, testAdmin, "",
			map[string]bool{"allow_project_customization": false})
	}
	issued := f.key("qa", project)
	consumer := issued.Token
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

	// Keep the artifact readable after successful delivery to exercise tampering and revocation.
	contract := aliasTestContract()
	contract.Retention = map[string]json.RawMessage{"mode": json.RawMessage(`"timed"`), "seconds": json.RawMessage("600")}
	publishResourceBindings(t, f, Scope{WorkspaceID: "qa", ProjectID: project}, 0, contract, "", testAgent)
	publishResourceBindings(t, f, Scope{WorkspaceID: "other", ProjectID: project}, 0, contract, "other-", testAgent)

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
	msg := f.approveResourceMessage(consumer, resourceTaskInput("verified-task", testAgent))
	id := f.invoke(consumer, msg, nil)
	other := f.invoke(otherConsumer, f.approveResourceMessage(otherConsumer, resourceTaskInput("other-project", "other-"+testAgent)), nil)
	claim(204, "unapproved-runner", unapproved, id, "unapproved-denied")
	a := claim(200, approvedNode, approved, id, "protected-accepted")
	if !a.OutputRequired || a.PolicyResources == nil || !a.PolicyResources.VerifyText() || a.PolicyResources.ResultMode != agentresources.GatewayVerified ||
		len(a.Tools) != 0 || len(a.PolicyResources.InstructionLayers[0].Entries) != 1 ||
		*a.PolicyResources.InstructionLayers[0].Entries[0].Ref != ref {
		t.Fatalf("wrong protected assignment: %+v", a.PolicyResources)
	}
	operationPath := "/nodes/" + approvedNode + "/attempts/" + a.AttemptID
	const raw = `{"result":"Customer fixture-account 903."}`
	const masked = `{"result":"Customer [REDACTED]."}`
	finish := map[string]any{"lease_version": a.LeaseVersion, "status": "succeeded", "reclaimed": true, "output": raw}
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
	readResult := func(token, projectID string, want error) {
		t.Helper()
		req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		req.SetPathValue("project", projectID)
		req.Header.Set("Authorization", "Bearer "+token)
		delivered := false
		err := f.app.DeliverArtifacts(req, testAgent, id, func(results []artifact.Result) error {
			delivered = true
			if len(results) != 1 || results[0].Artifact != "answer" || len(results[0].Parts) != 1 {
				t.Fatal("expected one answer part")
			}
			part := results[0].Parts[0]
			if part.Kind != "data" || string(part.Body) != masked || part.SHA256 != textSHA256(masked) {
				t.Fatal("incorrect verified artifact or digest")
			}
			return nil
		})
		if err != want || delivered != (want == nil) {
			t.Fatalf("artifact delivery: delivered=%t, got %v, want %v", delivered, err, want)
		}
	}
	readResult(consumer, "", artifact.ErrDenied)
	readResult(consumer, project, nil)
	const replaceBody = `UPDATE gateway_artifact_parts SET inline_body=$2 WHERE task_id=$1 AND artifact_id='answer' AND part_no=0`
	releaseExec(t, db, replaceBody, id, bytes.ReplaceAll([]byte(masked), []byte("Customer"), []byte("Attacker")))
	readResult(consumer, project, artifact.ErrStorage)
	checkFault(t, f.want(409, "POST", operationPath+"/finish", approved, "", finish), "resource_policy_result_mismatch")
	releaseExec(t, db, replaceBody, id, []byte(masked))
	readResult(otherConsumer, project, artifact.ErrDenied)
	readResult(consumer, project, nil)
	diagnostics := f.want(200, "GET", "/admin/tasks/"+id+"/agent-configuration", testAdmin, "", nil)
	if bytes.Contains(diagnostics.body, []byte("fixture-account")) || bytes.Contains(diagnostics.body, []byte("Protect the final output.")) {
		t.Fatal("diagnostics leaked payload")
	}
	comparison := unpack[taskAgentConfiguration](t, diagnostics)
	if len(comparison.AgentResourcePolicyDeliveries) != 1 || len(comparison.AgentResourcePolicyDeliveries[0].StepEvidence) != 1 {
		t.Fatal("diagnostics lost trusted evidence")
	}

	step := comparison.AgentResourcePolicyDeliveries[0].StepEvidence[0]
	if step.InputSHA256 != textSHA256(raw) || step.OutputSHA256 != textSHA256(masked) {
		t.Fatal("redaction evidence does not match the delivered artifact")
	}
	trace := unpack[taskDiagnostic](t, f.want(200, "GET", "/admin/tasks/"+id+"/diagnostics", testAdmin, "", nil))
	if trace.Config.PolicySnapshotDigest != a.PolicyResources.PolicySnapshotDigest || len(trace.Attempts) != 1 ||
		trace.Attempts[0].PolicyDelivery == nil || len(trace.Attempts[0].PolicyDelivery.StepEvidence) != 1 {
		t.Fatalf("diagnostics lost the resource policy digests or evidence: %+v", trace)
	}

	msg.MessageID = "running-during-disable"
	running := f.invoke(consumer, msg, nil)
	b := claim(200, approvedNode, approved, running, "cancel-me")
	msg.MessageID = "queued-during-disable"
	queued := f.invoke(consumer, msg, nil)
	// Grant both projects to the original lineage. A valid token for B must
	// still be unable to deliver A's verified result.
	grants := []keyGrant{
		invocationGrant(Scope{WorkspaceID: "qa", ProjectID: project}),
		invocationGrant(Scope{WorkspaceID: "qa", ProjectID: fixtureProjectB}),
	}
	f.want(200, "PUT", "/admin/workspaces/qa/access-clients/"+issued.Key.AccessClient, f.workspaceAdmin("qa"), "", map[string]any{
		"revision": f.workspaceRevision("qa"), "name": issued.Key.Name, "enabled": true, "grants": grants,
	})
	f.want(200, "PATCH", fixtureKeyPath(issued.Key), f.workspaceAdmin("qa"), "", map[string]any{
		"revision": f.workspaceRevision("qa"), "grants": grants,
	})
	readResult(consumer, fixtureProjectB, artifact.ErrDenied)
	readResult(consumer, project, nil)
	disable := unpack[agentResourcePolicyDisable](t, f.releaseWant(202, "POST", path+"/emergency-disable", policyTestAuthor,
		map[string]any{"scope": agentResourcePolicyDisableScope{Kind: "projects", Projects: []Scope{{WorkspaceID: "qa", ProjectID: project}}},
			"confirm": true, "reason": "fixture-incident", "idempotency_key": "disable-once"}))
	readResult(consumer, project, artifact.ErrDenied)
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
	for taskID, want := range map[string]string{running: "cancel_confirmed", queued: "claim_blocked", id: "result_revoked"} {
		if !slices.ContainsFunc(progress.Targets, func(target agentResourcePolicyEmergencyTarget) bool {
			return target.TaskID == taskID && target.State == want && target.WorkspaceID == "qa" && target.ProjectID == project
		}) {
			t.Fatalf("missing %s in %+v", want, progress.Targets)
		}
	}
}

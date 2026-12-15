package gateway

import (
	"bytes"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

const (
	resourceDispatchAgent   = "dispatch-agent"
	resourceDispatchHarness = "B3-INSTRUCTION"
	resourceDispatchText    = "B3-SKILL 摘要\r\n"
)

func TestNodeAgentResourceCapabilityReport(t *testing.T) {
	for _, tc := range []struct {
		name, report string
		capacity     int
		valid        bool
	}{
		{"omitted", "", 0, true},
		{"null", `null`, 0, true},
		{"minimum", `{"manifest_versions":[2],"content_formats":["text/plain"],"max_resolved_text_bytes":1,"runtime_capabilities":["layered_load"]}`, 1, true},
		{"maximum", `{"manifest_versions":[2],"content_formats":["text/plain"],"max_resolved_text_bytes":131072,"package_hosts":[],"ready_packages":[],"runtime_capabilities":["layered_load"]}`, 131072, true},
		{"v1 manifest", `{"manifest_versions":[1],"content_formats":["text/plain"],"max_resolved_text_bytes":1}`, 0, false},
		{"both versions", `{"manifest_versions":[1,2],"content_formats":["text/plain"],"max_resolved_text_bytes":1,"runtime_capabilities":["layered_load"]}`, 0, false},
		{"duplicate version", `{"manifest_versions":[2,2],"content_formats":["text/plain"],"max_resolved_text_bytes":1,"runtime_capabilities":["layered_load"]}`, 0, false},
		{"unknown format", `{"manifest_versions":[2],"content_formats":["text/html"],"max_resolved_text_bytes":1,"runtime_capabilities":["layered_load"]}`, 0, false},
		{"missing capacity", `{"manifest_versions":[2],"content_formats":["text/plain"],"runtime_capabilities":["layered_load"]}`, 0, false},
		{"over limit", `{"manifest_versions":[2],"content_formats":["text/plain"],"max_resolved_text_bytes":131073,"runtime_capabilities":["layered_load"]}`, 0, false},
		{"unknown field", `{"manifest_versions":[2],"content_formats":["text/plain"],"max_resolved_text_bytes":1,"runtime_capabilities":["layered_load"],"other":true}`, 0, false},
		{"null hosts", `{"manifest_versions":[2],"content_formats":["text/plain"],"max_resolved_text_bytes":1,"runtime_capabilities":["layered_load"],"package_hosts":null}`, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var raw json.RawMessage
			if tc.report != "" {
				raw = json.RawMessage(tc.report)
			}
			capabilities, encoded, err := parseNodeAgentResourceCapabilities(raw)
			if !tc.valid {
				if fault, ok := err.(*apiError); !ok || fault.Code != "invalid_request" {
					t.Fatalf("invalid report error = %v", err)
				}
				return
			}
			if err != nil || (encoded == nil) != (raw == nil) {
				t.Fatalf("valid report returned %v, %v", encoded, err)
			}
			if (tc.capacity == 0 && capabilities != nil) ||
				(tc.capacity > 0 && (capabilities == nil || capabilities.MaxResolvedTextBytes != tc.capacity)) {
				t.Fatalf("capabilities = %+v", capabilities)
			}
		})
	}
}

func resourceDispatchFixture(t *testing.T) (fixture, string) {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval, f.config.LeaseTTL = time.Minute, 3*time.Minute
	admin := resourceNodeAdmin("dispatch-worker", "receipt-worker")
	f = f.withReleaseAdmin(admin)
	policy := basicPolicy()
	policy.ModelRequestBudget = 100
	f.project("alpha", policy, policy, fixtureQA)
	f.project("beta", policy, policy, fixtureQA)
	seedResourceGatewayModel(t, f, "alpha")
	a := resourceGatewayAgent(resourceDispatchAgent)
	a.Harness, a.Skills = resourceDispatchHarness, []string{"notes.format"}
	a.Resources = testResourceCatalog()
	a.Resources.ManualSkills = []agentresources.ManualSkill{{ID: "test-skill", Name: "Test skill", TextBody: resourceDispatchText, RequiredTools: []string{}}}
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", a)
	plain := resourceGatewayAgent(testAgent)
	f.want(201, "POST", companyAgentCatalogPath, testAdmin, "", plain)
	for _, id := range []string{a.ID, plain.ID} {
		f.want(200, "PUT", "/admin/workspaces/alpha/projects/"+fixtureQA+"/agents/"+id, testAdmin, "", map[string]bool{"allow_project_customization": false})
	}
	publishResourceTestAgents(t, f, Scope{WorkspaceID: "alpha", ProjectID: fixtureQA}, 0, a.ID, plain.ID)
	return f, f.key("alpha", fixtureQA).Token
}

func resourceNodeAdmin(nodeIDs ...string) AdminConfig {
	admin := releaseTestAdmin(map[string][]RoleAssignment{
		policyTestAuthor: {{Role: workbenchSuperadmin}}, policyTestReviewer: {{Role: workbenchSuperadmin}},
		"alpha": {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}},
		"beta":  {{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "beta"}}},
	})
	for _, nodeID := range nodeIDs {
		admin.AgentResourcePolicyHostApprovals = append(admin.AgentResourcePolicyHostApprovals, AgentResourcePolicyHostApproval{
			NodeID: nodeID, WorkspaceID: "alpha", ProjectID: fixtureQA, ModelRoute: routeGateway,
			RuntimeCapabilities: []string{agentresources.LayeredLoad},
		})
	}
	return admin
}

func resourceCapabilities(size int) agentresources.Capabilities {
	return agentresources.Capabilities{ManifestVersions: []int{agentresources.PolicyVersion}, ContentFormats: []string{agentresources.TextFormat},
		MaxResolvedTextBytes: size, RuntimeCapabilities: []string{agentresources.LayeredLoad}}
}

func resourceTestNode(f fixture, nodeID string, projects ...NodeProject) string {
	f.t.Helper()
	return unpack[struct {
		Token string `json:"token"`
	}](f.t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": nodeID, "name": nodeID, "kind": "worker", "mode": "managed", "model_route": routeGateway,
		"pool_id": "shared", "capacity": 1, "projects": projects,
	})).Token
}

func resourceNodeReport(capabilities *agentresources.Capabilities) map[string]any {
	return map[string]any{
		"kind": "worker", "model_route": routeGateway, "capabilities": []string{"work"}, "ready_model_ids": []string{"assist"},
		"agent_resource_capabilities": capabilities,
	}
}

func resourceTaskInput(key, agentID string) invocationMessage {
	return invocationMessage{Action: "send", Alias: agentID, MessageID: key, Input: json.RawMessage(`{"text":"synthetic-task"}`)}
}

const resourceFixtureProvider = "resource-test-provider"

func seedResourceGatewayModel(t *testing.T, f fixture, workspaces ...string) {
	t.Helper()
	seedReleaseProvider(t, f.releaseDB(), ProviderModelRef{ProviderID: resourceFixtureProvider, ModelID: "assist"},
		providerOpenAI, "https://example.invalid/v1", []byte{1}, workspaces...)
}

func resourceGatewayAgent(id string) CompanyAgent {
	a := releaseFixtureAgent(id)
	a.ProviderID, a.ModelRoute = resourceFixtureProvider, routeGateway
	return a
}

func publishResourceTestAgents(t *testing.T, f fixture, scope Scope, base int64, agentIDs ...string) {
	t.Helper()
	contract := aliasTestContract()
	contract.Capabilities["multi_turn"], contract.Capabilities["input_required"] = true, true
	publishResourceBindings(t, f, scope, base, contract, "", agentIDs...)
}

func publishResourceBindings(t *testing.T, f fixture, scope Scope, base int64, contract PublicationContract, aliasPrefix string, agentIDs ...string) {
	t.Helper()
	settings := workbenchPublicationSettings{
		DirectAgentIDs: agentIDs, Groups: map[string]workbenchGroup{}, Agents: make(map[string]workbenchAgentPin, len(agentIDs)),
	}
	projectPath := releaseProjectPath(scope)
	for _, id := range agentIDs {
		a := unpack[WorkspaceAgentAssignment](t, f.want(200, "GET", projectPath+"/agents/"+id, testAdmin, "", nil))
		settings.Agents[id] = workbenchAgentPin{CompanyRevision: a.Agent.Revision, AssignmentRevision: a.Revision, Contract: &contract}
		settings.Aliases = append(settings.Aliases, publicationBinding{WorkbenchTarget{"agent", id}, aliasPrefix + id, id, contract})
	}
	path := projectPath + "/publication"
	draft := unpack[ReleaseDraft](t, f.releaseWant(201, "POST", path+"/drafts", policyTestAuthor, releaseBody(base, "resource-fixture", settings)))
	pw07Publish(t, f, draft, path, policyTestAuthor, policyTestReviewer)
}

func (f fixture) finishPublished(node, token string, a assignment, status, output string) {
	f.t.Helper()
	if !a.OutputRequired {
		f.t.Fatal("published assignment missing output_required")
	}
	body := map[string]any{"lease_version": a.LeaseVersion, "status": status, "reclaimed": true}
	if status == "succeeded" {
		body["output"] = output
	}
	f.want(200, "POST", "/nodes/"+node+"/attempts/"+a.AttemptID+"/finish", token, "", body)
}

func TestPostgresAgentResourceV2Dispatch(t *testing.T) {
	f, key := resourceDispatchFixture(t)
	const node, nodePath = "dispatch-worker", "/nodes/dispatch-worker"
	project := NodeProject{WorkspaceID: "alpha", ProjectID: fixtureQA}
	token := resourceTestNode(f, node, project)
	versionOne := resourceCapabilities(131072)
	versionOne.ManifestVersions = []int{1}
	checkFault(t, f.want(400, "POST", nodePath+"/register", token, "", resourceNodeReport(&versionOne)), "invalid_request")
	f.want(200, "POST", nodePath+"/register", token, "", resourceNodeReport(nil))
	taskID := f.invoke(key, resourceTaskInput("resource-task", resourceDispatchAgent), nil)
	f.claim(204, node, token, "no-declaration")
	if task := f.adminTask(taskID); task.ReasonCode != reasonResourcePolicyHostNotReady {
		t.Fatalf("missing declaration reason = %+v", task)
	}
	size := len(resourceDispatchHarness) + len(resourceDispatchText)
	low := resourceCapabilities(size - 1)
	f.want(200, "POST", nodePath+"/register", token, "", resourceNodeReport(&low))
	f.claim(204, node, token, "below-capacity")
	full := resourceCapabilities(size)
	f.want(200, "POST", nodePath+"/register", token, "", resourceNodeReport(&full))
	a := f.claim(200, node, token, "approved-claim")
	m := a.PolicyAgentResources
	if a.TaskID != taskID || m == nil || !m.VerifyText() || a.Harness != "" || a.DomainInstructions != "" ||
		!slices.Equal(a.Skills, []string{"notes.format"}) || len(m.InstructionLayers[1].Entries) != 2 {
		t.Fatalf("unexpected v2 assignment: %+v", a)
	}
	entries := m.InstructionLayers[1].Entries
	if entries[0].TextBody != resourceDispatchHarness || entries[1].TextBody != resourceDispatchText {
		t.Fatalf("unexpected instructions: %+v", entries)
	}
	beat := f.beat(nodePath, token, map[string]any{"agent_resource_capabilities": nil})
	if !bytes.Contains(beat.body, []byte(a.AttemptID)) || !bytes.Contains(beat.body, []byte(`"cancel_requested":true`)) ||
		bytes.Contains(beat.body, []byte(resourceDispatchHarness)) {
		t.Fatalf("capability withdrawal did not cancel the lease: %s", beat.body)
	}
	f.finishPublished(node, token, a, "cancelled", "")
}

func TestPostgresAgentResourceLoadReceipts(t *testing.T) {
	f, key := resourceDispatchFixture(t)
	const node, nodePath = "receipt-worker", "/nodes/receipt-worker"
	project := NodeProject{WorkspaceID: "alpha", ProjectID: fixtureQA}
	token := resourceTestNode(f, node, project)
	foreignToken := resourceTestNode(f, "another-worker", project)
	caps := resourceCapabilities(agentresources.MaxResolveBytes)
	f.want(200, "POST", nodePath+"/register", token, "", resourceNodeReport(&caps))
	input := resourceTaskInput("receipts", resourceDispatchAgent)
	taskID := f.invoke(key, input, nil)
	taskPath := "/admin/tasks/" + taskID
	readConfig := func() taskAgentConfiguration {
		t.Helper()
		wire := f.want(200, "GET", taskPath+"/agent-configuration", testAdmin, "", nil)
		ea3NoSensitive(t, wire, resourceDispatchHarness, "B3-SKILL", "text_body", "asset_id")
		configuration := unpack[taskAgentConfiguration](t, wire)
		if configuration.Snapshot == nil || configuration.Current == nil || configuration.Snapshot.AgentResources == nil ||
			!reflect.DeepEqual(configuration.Snapshot.AgentResources, configuration.Current.AgentResources) {
			t.Fatalf("resource metadata was missing or mismatched: %s", wire.body)
		}
		return configuration
	}
	if cfg := readConfig(); len(cfg.AgentResourcePolicyDeliveries) != 0 {
		t.Fatalf("delivery before claim: %+v", cfg.AgentResourcePolicyDeliveries)
	}
	a := f.claim(200, node, token, "first-claim")
	first := readConfig().AgentResourcePolicyDeliveries
	if len(first) != 1 || first[0].AttemptID != a.AttemptID || first[0].NodeID != node ||
		first[0].DispatchedAt.IsZero() || first[0].LoadedEvent != nil {
		t.Fatalf("first delivery = %+v", first)
	}
	if a.PolicyAgentResources == nil {
		t.Fatal("claim did not provide the manifest")
	}
	digest := a.PolicyAgentResources.ManifestSHA256
	loadSuffix := "/attempts/" + a.AttemptID + "/agent-resources/loaded"
	load := func(status int, eventID, sha, outcome string, code ...any) wireResponse {
		t.Helper()
		body := map[string]any{"lease_version": a.LeaseVersion, "event_id": eventID, "manifest_sha256": sha, "policy_snapshot_digest": a.PolicyAgentResources.PolicySnapshotDigest, "status": outcome}
		if len(code) != 0 {
			body["error_code"] = code[0]
		}
		return f.want(status, "POST", nodePath+loadSuffix, token, "", body)
	}
	valid := map[string]any{"lease_version": a.LeaseVersion, "event_id": "load-1", "manifest_sha256": digest, "policy_snapshot_digest": a.PolicyAgentResources.PolicySnapshotDigest, "status": "loaded"}
	checkFault(t, f.want(401, "POST", nodePath+loadSuffix, "unknown-credential", "", valid), "unauthenticated")
	checkFault(t, f.want(403, "POST", nodePath+loadSuffix, testAdmin, "", valid), "forbidden")
	checkFault(t, f.want(404, "POST", "/nodes/another-worker"+loadSuffix, foreignToken, "", valid), "not_found")
	checkFault(t, f.want(404, "POST", nodePath+loadSuffix, foreignToken, "", valid), "not_found")
	valid["lease_version"] = a.LeaseVersion + 1
	checkFault(t, f.want(409, "POST", nodePath+loadSuffix, token, "", valid), "stale_lease")
	checkFault(t, load(400, "load-1", digest, "loaded", nil), "invalid_request")
	checkFault(t, load(400, "load-1", digest, "failed"), "invalid_request")
	checkFault(t, load(409, "load-1", strings.Repeat("0", 64), "loaded"), "resource_digest_mismatch")
	accepted := load(200, "load-1", digest, "loaded")
	firstReceipt := unpack[agentresources.LoadReceipt](t, accepted)
	if firstReceipt.AttemptID != a.AttemptID || firstReceipt.ReportedAt.Before(first[0].DispatchedAt) || firstReceipt.Status != "loaded" {
		t.Fatalf("load receipt = %s", accepted.body)
	}
	other := f.withReleaseAdmin(resourceNodeAdmin(node))
	valid["lease_version"] = a.LeaseVersion
	if replay := other.want(200, "POST", nodePath+loadSuffix, token, "", valid); !bytes.Equal(accepted.body, replay.body) {
		t.Fatalf("second Gateway returned a different receipt: %s", replay.body)
	}
	checkFault(t, load(409, "load-1", digest, "failed", "digest_mismatch"), "idempotency_conflict")
	checkFault(t, load(409, "load-2", digest, "loaded"), "invalid_state")
	f.finishPublished(node, token, a, "waiting_input", "")
	checkFault(t, load(409, "load-1", digest, "loaded"), "stale_lease")
	var contextID string
	if err := f.app.db.QueryRow("SELECT a2a_context_id FROM gateway_tasks WHERE id=$1", taskID).Scan(&contextID); err != nil {
		t.Fatal(err)
	}
	f.invoke(key, invocationMessage{Action: "input", Alias: resourceDispatchAgent, TaskID: taskID, ContextID: contextID, MessageID: "resume", Input: json.RawMessage(`"continue"`)}, nil)
	b := f.claim(200, node, token, "second-claim")
	if b.AttemptID == a.AttemptID || b.LeaseVersion != a.LeaseVersion+1 || !reflect.DeepEqual(b.PolicyAgentResources, a.PolicyAgentResources) {
		t.Fatalf("second claim changed the frozen manifest or did not create a new lease: %+v", b)
	}
	second := f.want(200, "POST", nodePath+"/attempts/"+b.AttemptID+"/agent-resources/loaded", token, "", map[string]any{
		"lease_version": b.LeaseVersion, "event_id": "load-1", "manifest_sha256": digest, "policy_snapshot_digest": a.PolicyAgentResources.PolicySnapshotDigest, "status": "failed", "error_code": "digest_mismatch",
	})
	failedReceipt := unpack[agentresources.LoadReceipt](t, second)
	f.finishPublished(node, token, b, "failed", "")
	history := readConfig().AgentResourcePolicyDeliveries
	if len(history) != 2 || history[0].AttemptID != a.AttemptID || history[1].AttemptID != b.AttemptID ||
		!history[0].DispatchedAt.Equal(first[0].DispatchedAt) || history[1].DispatchedAt.Before(history[0].DispatchedAt) ||
		!reflect.DeepEqual(history[0].LoadedEvent, &firstReceipt) || !reflect.DeepEqual(history[1].LoadedEvent, &failedReceipt) {
		t.Fatalf("delivery history = %+v", history)
	}
	projected := f.releaseWant(200, "GET", taskPath, "alpha", nil)
	ea3NoSensitive(t, projected, resourceDispatchHarness, resourceDispatchText, "text_body", "asset_id")
	if task := unpack[Task](t, projected); !reflect.DeepEqual(task.AgentResourceDelivery, &history[1].agentResourceDelivery) {
		t.Fatalf("latest delivery = %s", projected.body)
	}
	checkFault(t, f.releaseWant(404, "GET", taskPath, "beta", nil), "not_found")
}

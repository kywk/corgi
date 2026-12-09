package gateway

import (
	"bytes"
	"encoding/json"
	"net/http"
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
	f.base = f.start()
	policy := basicPolicy()
	f.project("alpha", policy, policy, "qa", "ops")
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", testAgent)
	f.want(200, "PATCH", "/admin/company-agents/"+testAgent, testAdmin, "", map[string]any{
		"harness": resourceDispatchHarness, "skills": []string{"legacy.skill"},
	})
	f.want(201, "POST", "/admin/company-agents", testAdmin, "", map[string]any{
		"id": resourceDispatchAgent, "name": resourceDispatchAgent, "enabled": true, "capability": "work", "model_route": routeNone,
		"harness": resourceDispatchHarness, "skills": []string{"legacy.skill"}, "tools": []string{}, "pricing": AgentPricing{Kind: "free"},
		"agent_resources": agentresources.Catalog{
			HarnessRefs: []agentresources.Ref{}, AllowedHarnessRefs: []agentresources.Ref{}, RequiredSkillRefs: []agentresources.Ref{},
			AllowedSkillRefs: []agentresources.Ref{}, DefaultSkillRefs: []agentresources.Ref{},
			ManualSkills: []agentresources.ManualSkill{{ID: "test-skill", Name: "Test skill", TextBody: resourceDispatchText, RequiredTools: []string{}}},
		},
	})
	f.assignAgent("alpha", "qa", resourceDispatchAgent)
	return f, f.key("alpha", "qa").Token
}

func resourceCapabilities(size int) agentresources.Capabilities {
	return agentresources.Capabilities{ManifestVersions: []int{agentresources.Version}, ContentFormats: []string{agentresources.TextFormat},
		MaxResolvedTextBytes: size}
}

func resourceProtocolBeat(t *testing.T, f fixture, path, token string, body any) nodeHeartbeat {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	request, err := http.NewRequest(http.MethodPost, f.base+"/v1"+path, bytes.NewReader(encoded))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	client := &http.Client{Timeout: 5 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != 200 || response.Header.Get(agentresources.ProtocolHeader) != "1" {
		t.Fatalf("negotiation response: %d, %v", response.StatusCode, response.Header)
	}
	var beat nodeHeartbeat
	if err := json.NewDecoder(response.Body).Decode(&beat); err != nil {
		t.Fatal(err)
	}
	return beat
}

func TestPostgresAgentResourceNegotiationAndDispatch(t *testing.T) {
	f, key := resourceDispatchFixture(t)
	const node, nodePath = "text-worker", "/nodes/text-worker"
	token := f.node(node, "self_managed", "alpha")
	registered := resourceProtocolBeat(t, f, nodePath+"/register", token, map[string]any{"capabilities": []string{"work"}})
	if registered.Agent.AgentResourceCapabilities != nil {
		t.Fatal("legacy registration negotiated agent resources")
	}
	resourceInput := taskInput("with-resources")
	resourceInput.Target.ID = resourceDispatchAgent
	taskID := f.submit(key, resourceInput)
	plainID := f.submit(key, taskInput("without-resources"))
	claim := func(status int, claimID string) wireResponse {
		t.Helper()
		return f.want(status, "POST", nodePath+"/claim", token, "", map[string]string{"request_id": claimID, "task_id": taskID})
	}
	wantBlocked := func() {
		t.Helper()
		if task := f.task(key, taskID); task.ReasonCode != reasonAgentResourcesNotReady {
			t.Fatalf("task queue reason = %q", task.ReasonCode)
		}
		response := f.want(200, "GET", "/admin/tasks/"+taskID+"/diagnostics", testAdmin, "", nil)
		ea3NoSensitive(t, response, resourceDispatchHarness, "B3-SKILL", "text_body")
		view := unpack[taskDiagnostic](t, response)
		if view.Queue == nil || view.Queue.ReasonCode != reasonAgentResourcesNotReady || view.Queue.Readiness == nil ||
			view.Queue.Readiness.ReasonCode != reasonAgentResourcesNotReady || view.Queue.Readiness.NodeID != node {
			t.Fatalf("queue diagnostics = %+v", view.Queue)
		}
		if !slices.ContainsFunc(view.Events, func(e telemetryEvent) bool {
			return e.Action == "task.queue" && e.ReasonCode == reasonAgentResourcesNotReady && e.Outcome == "blocked"
		}) {
			t.Fatalf("queue observation did not record the readiness block: %+v", view.Events)
		}
	}
	wantBlocked()
	listed := f.want(200, "GET", "/admin/tasks?reason_code="+reasonAgentResourcesNotReady, testAdmin, "", nil)
	wantAdminTaskIDs(t, unpack[adminTaskPage](t, listed).Tasks, taskID)
	claim(204, "targeted")
	legacy := f.claim(200, node, token, "poll")
	if legacy.TaskID != plainID || legacy.AgentResources != nil || legacy.Harness != resourceDispatchHarness ||
		!slices.Equal(legacy.Skills, []string{"legacy.skill"}) {
		t.Fatalf("legacy work = %+v", legacy)
	}
	checkFault(t, f.want(409, "POST", nodePath+"/attempts/"+legacy.AttemptID+"/agent-resources/loaded", token, "", map[string]any{
		"lease_version": legacy.LeaseVersion, "event_id": "legacy-event", "manifest_sha256": strings.Repeat("0", 64), "status": "loaded",
	}), "invalid_state")
	f.finish(200, node, token, legacy, "succeeded", "")

	size := len(resourceDispatchHarness) + len(resourceDispatchText)
	low := resourceCapabilities(size - 1)
	beat := resourceProtocolBeat(t, f, nodePath+"/heartbeat", token, map[string]any{"agent_resource_capabilities": low})
	if !reflect.DeepEqual(beat.Agent.AgentResourceCapabilities, &low) {
		t.Fatalf("negotiated capabilities = %+v", beat.Agent.AgentResourceCapabilities)
	}
	wantBlocked()
	claim(204, "targeted")
	beat = resourceProtocolBeat(t, f, nodePath+"/register", token, map[string]any{"capabilities": []string{"work"}})
	if beat.Agent.AgentResourceCapabilities != nil {
		t.Fatal("registration without resource capabilities did not clear negotiation")
	}
	full := resourceCapabilities(size)
	f.beatWant(200, nodePath, token, map[string]any{"agent_resource_capabilities": full})
	nodes := unpack[map[string][]Node](t, f.want(200, "GET", "/admin/nodes", testAdmin, "", nil))["nodes"]
	if len(nodes) != 1 || !reflect.DeepEqual(nodes[0].AgentResourceCapabilities, &full) {
		t.Fatalf("admin node capabilities = %+v", nodes)
	}
	assignmentReply := claim(200, "targeted")
	a := unpack[map[string]assignment](t, assignmentReply)["assignment"]
	m := a.AgentResources
	if m == nil || !m.VerifyText() || m.ResolvedTextSizeBytes != size || len(m.Entries) != 2 ||
		m.Entries[0].TextBody != resourceDispatchHarness || m.Entries[1].TextBody != resourceDispatchText ||
		a.Harness != "" || !slices.Equal(a.Skills, []string{"legacy.skill"}) {
		t.Fatalf("negotiated assignment = %s", assignmentReply.body)
	}
	if replay := claim(200, "targeted"); !bytes.Equal(replay.body, assignmentReply.body) {
		t.Fatalf("claim replay changed the assignment: %s", replay.body)
	}
	beat = resourceProtocolBeat(t, f, nodePath+"/heartbeat", token, map[string]any{})
	if !reflect.DeepEqual(beat.Agent.AgentResourceCapabilities, &full) || len(beat.Assignments) != 1 ||
		!reflect.DeepEqual(beat.Assignments[0].AgentResources, m) {
		t.Fatalf("heartbeat did not reconcile the same manifest: %+v", beat)
	}

	wire := f.beatWant(200, nodePath, token, map[string]any{
		"agent_resource_capabilities": low, "leases": []leaseReference{{AttemptID: a.AttemptID, LeaseVersion: a.LeaseVersion}},
	})
	beat = unpack[nodeHeartbeat](t, wire)
	if !reflect.DeepEqual(beat.Agent.AgentResourceCapabilities, &low) || len(beat.Assignments) != 1 {
		t.Fatalf("reduced capabilities or cancellation missing: %s", wire.body)
	}
	cancelled := beat.Assignments[0]
	if !cancelled.CancelRequested || cancelled.ReasonCode != "policy_revoked" || cancelled.AssignmentWork != nil ||
		!cancelled.ExpiresAt.Equal(a.ExpiresAt) {
		t.Fatalf("downgraded lease was renewed or leaked work: %s", wire.body)
	}
	ea3NoSensitive(t, wire, resourceDispatchHarness, "B3-SKILL", "text_body")
	beat = resourceProtocolBeat(t, f, nodePath+"/heartbeat", token, map[string]any{"agent_resource_capabilities": nil})
	if beat.Agent.AgentResourceCapabilities != nil {
		t.Fatal("explicit null did not clear negotiation")
	}
	checkFault(t, claim(409, "targeted"), "stale_lease")
	checkFault(t, f.want(409, "POST", nodePath+"/attempts/"+a.AttemptID+"/agent-resources/loaded", token, "", map[string]any{
		"lease_version": a.LeaseVersion, "event_id": "late-event", "manifest_sha256": m.ManifestSHA256, "status": "loaded",
	}), "stale_lease")
	f.finish(200, node, token, a, "cancelled", "")
}

func TestPostgresAgentResourceLoadReceipts(t *testing.T) {
	f, key := resourceDispatchFixture(t)
	const node, nodePath = "receipt-worker", "/nodes/receipt-worker"
	token := f.node(node, "self_managed", "alpha")
	foreignToken := f.node("another-worker", "self_managed", "alpha")
	resourceProtocolBeat(t, f, nodePath+"/register", token, map[string]any{
		"capabilities": []string{"work"}, "agent_resource_capabilities": resourceCapabilities(agentresources.MaxResolveBytes),
	})
	input := taskInput("receipts")
	input.Target.ID = resourceDispatchAgent
	taskID := f.submit(key, input)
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
	if cfg := readConfig(); len(cfg.AgentResourceDeliveries) != 0 {
		t.Fatalf("delivery before claim: %+v", cfg.AgentResourceDeliveries)
	}
	a := f.claim(200, node, token, "first-claim")
	first := readConfig().AgentResourceDeliveries
	if len(first) != 1 || first[0].AttemptID != a.AttemptID || first[0].NodeID != node ||
		first[0].DispatchedAt.IsZero() || first[0].LoadedEvent != nil {
		t.Fatalf("first delivery = %+v", first)
	}
	if a.AgentResources == nil {
		t.Fatal("claim did not provide the manifest")
	}
	digest := a.AgentResources.ManifestSHA256
	loadSuffix := "/attempts/" + a.AttemptID + "/agent-resources/loaded"
	load := func(status int, eventID, sha, outcome string, code ...any) wireResponse {
		t.Helper()
		body := map[string]any{"lease_version": a.LeaseVersion, "event_id": eventID, "manifest_sha256": sha, "status": outcome}
		if len(code) != 0 {
			body["error_code"] = code[0]
		}
		return f.want(status, "POST", nodePath+loadSuffix, token, "", body)
	}
	valid := map[string]any{"lease_version": a.LeaseVersion, "event_id": "load-1", "manifest_sha256": digest, "status": "loaded"}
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
	other := f
	other.base = other.start()
	valid["lease_version"] = a.LeaseVersion
	if replay := other.want(200, "POST", nodePath+loadSuffix, token, "", valid); !bytes.Equal(accepted.body, replay.body) {
		t.Fatalf("second Gateway returned a different receipt: %s", replay.body)
	}
	checkFault(t, load(409, "load-1", digest, "failed", "digest_mismatch"), "idempotency_conflict")
	checkFault(t, load(409, "load-2", digest, "loaded"), "invalid_state")
	if task := f.task(key, taskID); task.AgentResourceDelivery != nil || task.Status != "running" {
		t.Fatalf("consumer task after receipt = %+v", task)
	}
	f.finish(200, node, token, a, "waiting_input", "ref:next")
	checkFault(t, load(409, "load-1", digest, "loaded"), "stale_lease")
	f.want(202, "POST", "/tasks/"+taskID+"/resume", key, "alice", map[string]any{"input": "continue", "idempotency_key": "resume"})
	b := f.claim(200, node, token, "second-claim")
	if b.AttemptID == a.AttemptID || b.LeaseVersion != a.LeaseVersion+1 || !reflect.DeepEqual(b.AgentResources, a.AgentResources) {
		t.Fatalf("second claim changed the frozen manifest or did not create a new lease: %+v", b)
	}
	second := f.want(200, "POST", nodePath+"/attempts/"+b.AttemptID+"/agent-resources/loaded", token, "", map[string]any{
		"lease_version": b.LeaseVersion, "event_id": "load-1", "manifest_sha256": digest, "status": "failed", "error_code": "digest_mismatch",
	})
	failedReceipt := unpack[agentresources.LoadReceipt](t, second)
	f.finish(200, node, token, b, "failed", "")
	history := readConfig().AgentResourceDeliveries
	if len(history) != 2 || history[0].AttemptID != a.AttemptID || history[1].AttemptID != b.AttemptID ||
		!history[0].DispatchedAt.Equal(first[0].DispatchedAt) || history[1].DispatchedAt.Before(history[0].DispatchedAt) ||
		!reflect.DeepEqual(history[0].LoadedEvent, &firstReceipt) || !reflect.DeepEqual(history[1].LoadedEvent, &failedReceipt) {
		t.Fatalf("delivery history = %+v", history)
	}
	operator, _ := ea3OpenScoped(t, f, func(r *http.Request) (AdminIdentity, error) {
		workspace := r.Header.Get("X-EA3-Actor")
		return AdminIdentity{Actor: Actor{Kind: "human", ID: workspace}, Assignments: []RoleAssignment{
			{Role: workbenchWorkspaceManager, Scope: Scope{ProjectID: "alpha", WorkspaceID: workspace}},
		}}, nil
	})
	projected := ea3Scoped(t, operator, 200, "GET", taskPath, "qa", nil)
	ea3NoSensitive(t, projected, resourceDispatchHarness, "B3-SKILL", "text_body", "asset_id", "alice")
	if task := unpack[Task](t, projected); !reflect.DeepEqual(task.AgentResourceDelivery, &history[1]) {
		t.Fatalf("latest delivery = %s", projected.body)
	}
	checkFault(t, ea3Scoped(t, operator, 404, "GET", taskPath, "ops", nil), "not_found")
}

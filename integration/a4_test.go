package integration

import (
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/agentresources"
)

const (
	otherWorkspace = "restricted"
)

type externalFixture struct {
	harness
	project       project
	other         project
	domain        *domainService
	nodeID, token string
	agentID       string
	config        object
}

func setUpExternal(t *testing.T, name string, disconnectTool bool, tools ...string) externalFixture {
	t.Helper()
	id := "a4-" + name
	agentID := id + "-external"
	nodeID := id + "-worker"
	scope := project{id: id, workspace: workspace}
	h := newHarness(t, nil, fixtureResourceHost(scope, nodeID, "external"))
	h.createWorkspace(t, workspace)
	h.createWorkspace(t, otherWorkspace)
	models := []string{externalModelID, modelID}
	allowedTools := []string{readTool, deleteTool}
	p := h.createProject(t, workspace, id, id+"-pool", models, allowedTools)
	other := h.createProject(t, otherWorkspace, id+"-outside", p.pool, models, allowedTools)
	h.admin.want(t, 200, "PUT", "/v1/admin/resource-pools/"+p.pool, object{"capacity": 1})
	providerID := id + "-manager"
	h.externalProvider(t, workspace, providerID, externalModelID)
	h.grantProvider(t, otherWorkspace, providerID)
	h.createAgent(t, agentID, "external", providerID, externalModelID, tools, fixedPrice(priceMinor))
	h.assignAgent(t, p, agentID)
	h.assignAgent(t, other, agentID)
	revision := h.publish(t, p, agentID)
	otherRevision := h.publish(t, other, agentID)
	p.consumer, other.consumer = h.projectKey(t, p), h.projectKey(t, other)
	p.requireAgentTarget(t, revision, agentID)
	other.requireAgentTarget(t, otherRevision, agentID)
	domain := newDomain(t, p.id, p.consumer, disconnectTool)
	token := h.issueNode(t, nodeID, p.pool, "self_managed", "external", p)
	local := domain.config()
	local["tool_urls"] = object{readTool: domain.url + "/tools/" + readTool, deleteTool: domain.url + "/tools/" + deleteTool}
	cfg := h.nodeConfig(nodeID, "external", p.nodeProject(local))
	cfg["worker_pools"] = []object{{
		"pool_id": "qa", "capacity": 1, "provider_id": providerID, "model": externalModelID,
		"host": object{"command": []string{"/bin/true"}, "working_dir": t.TempDir(),
			"agent_resource_capabilities": fixtureResourceCapabilities()},
	}}
	cfg["state_dir"] = filepath.Join(t.TempDir(), "private-state")
	schema := object{
		"type": "object", "properties": object{"note_id": object{"type": "string"}},
		"required": []string{"note_id"}, "additionalProperties": false,
	}
	cfg["tools"] = []object{
		{"id": readTool, "name": "read_note", "description": "Read a fixture note", "parameters": schema},
		{"id": deleteTool, "name": "delete_note", "description": "Delete a fixture note", "parameters": schema},
	}
	return externalFixture{harness: h, project: p, other: other, domain: domain, nodeID: nodeID, token: token, agentID: agentID, config: cfg}
}

func (f externalFixture) startBridge(t *testing.T, binary string) *stdioSession {
	t.Helper()
	return startStdio(t, command(t, binary, f.token, f.config))
}

func resourceCheckIn() object {
	return object{"agent_resource_capabilities": fixtureResourceCapabilities()}
}

func (f externalFixture) checkIn(t *testing.T, m *stdioSession) {
	t.Helper()
	ready := readJSON[struct {
		Status  string
		NodeID  string `json:"node_id"`
		Version int    `json:"contract_version"`
	}](t, m.ok(t, "check_in", resourceCheckIn()))
	expect(t, "bridge check-in", ready.Status, "ready")
	expect(t, "checked-in node", ready.NodeID, f.nodeID)
	expect(t, "Worker MCP contract version", ready.Version, 1)
}

func (f externalFixture) occupied(t *testing.T, want int) {
	t.Helper()
	pool := readJSON[struct {
		Occupied int `json:"occupied_slots"`
	}](t, f.admin.want(t, 200, "GET", "/v1/admin/resource-pools/"+f.project.pool, nil))
	expect(t, "pool occupied slots", pool.Occupied, want)
}

type workerAssignment struct {
	TaskID    string                         `json:"task_id"`
	AttemptID string                         `json:"attempt_id"`
	Resources *agentresources.PolicyManifest `json:"agent_resources"`
	Project   string                         `json:"project_id"`
	Workspace string                         `json:"workspace_id"`
	AgentID   string                         `json:"agent_id"`
	Expires   time.Time                      `json:"expires_at"`
	Tools     []struct {
		ID     string `json:"tool_id"`
		Schema object `json:"input_schema"`
	}
}

func (f externalFixture) claim(t *testing.T, m *stdioSession, taskID string) workerAssignment {
	t.Helper()
	claimed := readJSON[struct {
		Status     string
		Assignment json.RawMessage
	}](t, m.ok(t, "claim", object{}))
	expect(t, "bridge claim", claimed.Status, "assigned")
	fields := readJSON[object](t, response{body: claimed.Assignment})
	for _, name := range []string{"lease_version", "user_id", "node_token", "result_url", "pricing"} {
		if _, found := fields[name]; found {
			t.Fatalf("bridge exposed private assignment field %s", name)
		}
	}
	a := readJSON[workerAssignment](t, response{body: claimed.Assignment})
	if a.TaskID != taskID || a.AttemptID == "" || a.Project != f.project.id || a.Workspace != workspace || !a.Expires.After(time.Now()) {
		t.Fatal("bridge assignment did not match the submitted task, scope and live lease")
	}
	expect(t, "bridge assignment's company Agent", a.AgentID, f.agentID)
	if m := a.Resources; m == nil || !m.VerifyText() {
		t.Fatal("bridge did not return a valid resource manifest")
	}
	m.ok(t, "resources_loaded", object{
		"attempt_id": a.AttemptID, "event_id": "fixture-loaded", "status": "loaded",
		"manifest_sha256": a.Resources.ManifestSHA256, "policy_snapshot_digest": a.Resources.PolicySnapshotDigest,
	})
	return a
}

func toolArgs(attempt, call, tool string) object {
	return object{"attempt_id": attempt, "call_id": call, "tool_id": tool, "arguments": object{"note_id": "welcome"}}
}

func TestA4(t *testing.T) {
	binary := fixtureBinary(t, "CORGI_INTEGRATION_WORKER_MCP")
	t.Run("complete_after_lost_replies", func(t *testing.T) {
		f := setUpExternal(t, "complete", false, readTool)
		id := f.project.submit(t, "complete", f.agentID)
		m := f.startBridge(t, binary)
		f.checkIn(t, m)
		base := "/v1/nodes/" + f.nodeID
		f.proxy.dropNextOK(base + "/claim")
		m.call(t, "claim", object{}, "gateway_unavailable", true)
		committed := f.project.task(t, id)
		if committed.Status != "running" || committed.Attempt == nil {
			t.Fatal("claim must commit before its response is dropped")
		}
		a := f.claim(t, m, id)
		expect(t, "replayed claim attempt", a.AttemptID, committed.Attempt.ID)
		f.admin.want(t, 200, "PATCH", companyAgentsPath+"/"+f.agentID, object{"pricing": fixedPrice(250)})
		claims := make(map[string]bool)
		for _, event := range f.audit(t, f.project.workspace, f.project.id) {
			if event.TaskID == id && event.Action == "attempt.claim" {
				claims[event.AttemptID] = true
			}
		}
		expect(t, "distinct claimed attempts", len(claims), 1)
		if len(a.Tools) != 1 || a.Tools[0].ID != readTool || a.Tools[0].Schema["type"] != "object" {
			t.Fatal("assignment did not expose exactly its authorized domain tool")
		}

		m.call(t, "call_tool", toolArgs(a.AttemptID, "delete-1", deleteTool), "policy_denied", false)
		m.call(t, "call_tool", toolArgs("another-attempt", "read-1", readTool), "not_found", false)
		forged := toolArgs(a.AttemptID, "read-1", readTool)
		forged["workspace_id"] = otherWorkspace
		m.call(t, "call_tool", forged, "invalid_request", false)
		expect(t, "callbacks for unauthorized tool calls", f.domain.counts().ToolPosts, 0)
		args := toolArgs(a.AttemptID, "read-1", readTool)
		tool := readJSON[struct{ Output struct{ Text string } }](t, m.ok(t, "call_tool", args))
		expect(t, "result of grant-authorized domain tool", tool.Output.Text, noteText)
		m.ok(t, "call_tool", args)
		expect(t, "domain tool runs after replay", f.domain.counts().ToolRuns, 1)
		expect(t, "domain tool posts after replay", f.domain.counts().ToolPosts, 1)

		output := "External worker summary: " + tool.Output.Text
		finish := object{"attempt_id": a.AttemptID, "status": "succeeded", "output": output}
		f.domain.dropNextResult()
		m.call(t, "finish", finish, "result_store_unavailable", true)
		expect(t, "stored writes before lost callback reply", f.domain.counts().ResultWrites, 1)
		expect(t, "result reference before Gateway finish", f.project.task(t, id).ResultRef, "")
		assertTaskCharge(t, f.admin, id, 0, 0, "")
		finishPath := base + "/attempts/" + a.AttemptID + "/finish"
		f.proxy.dropNextOK(finishPath)
		m.call(t, "finish", finish, "gateway_unavailable", true)
		finished := f.project.task(t, id)
		expect(t, "task state after lost finish reply", finished.Status, "succeeded")
		assertTaskCharge(t, f.admin, id, 1, priceMinor, priceCurrency)
		assertMCPStatus(t, m.ok(t, "finish", finish), a.AttemptID, "succeeded", "")
		expect(t, "committed and replayed finish responses", f.proxy.count(finishPath, 200), 2)
		expect(t, "idempotent result callback posts", f.domain.counts().ResultPosts, 2)
		expect(t, "idempotent result writes", f.domain.counts().ResultWrites, 1)
		f.domain.verifyOwnerRead(t, f.project, f.agentID, finished, output)
		f.occupied(t, 0)
		expect(t, "replayed task submission", f.project.submit(t, "complete", f.agentID), id)
		assertTaskCharge(t, f.admin, id, 1, priceMinor, priceCurrency)
		m.close(t)
		t.Logf("A4 task=%s attempt=%s claims=1 tool_runs=1 result_posts=2 result_writes=1 finish_responses=2 owner_result=200 charge=%d %s minor units", id, a.AttemptID, priceMinor, priceCurrency)
	})

	t.Run("no_eligible_task", func(t *testing.T) {
		f := setUpExternal(t, "empty", false)
		f.configureGatewayModel(t, workspace, otherWorkspace)
		const managedAgent = "a4-empty-managed"
		f.createAgent(t, managedAgent, "gateway", gatewayProviderID, modelID, nil, nil)
		f.assignAgent(t, f.project, managedAgent)
		f.assignAgent(t, f.other, managedAgent)
		f.publish(t, f.project, f.agentID, managedAgent)
		f.publish(t, f.other, f.agentID, managedAgent)
		managed := f.project.submit(t, "managed", managedAgent)
		outside := f.other.submit(t, "other-workspace", f.agentID)
		m := f.startBridge(t, binary)
		f.checkIn(t, m)
		out := readJSON[struct{ Status string }](t, m.ok(t, "claim", object{}))
		expect(t, "bridge with only ineligible work", out.Status, "empty")
		for _, queued := range []task{f.project.task(t, managed), f.other.task(t, outside)} {
			if queued.Status != "queued" || queued.Attempt != nil {
				t.Fatalf("ineligible task %s left the queue", queued.ID)
			}
		}
		f.occupied(t, 0)
		m.close(t)
		t.Log("A4 claim=empty with managed and out-of-Workspace tasks still queued")
	})

	t.Run("failure_does_not_charge", func(t *testing.T) {
		f := setUpExternal(t, "failed", false)
		id := f.project.submit(t, "failed", f.agentID)
		m := f.startBridge(t, binary)
		f.checkIn(t, m)
		a := f.claim(t, m, id)
		finish := object{"attempt_id": a.AttemptID, "status": "failed"}
		assertMCPStatus(t, m.ok(t, "finish", finish), a.AttemptID, "failed", "")
		assertMCPStatus(t, m.ok(t, "finish", finish), a.AttemptID, "failed", "")
		expect(t, "failed task", f.project.task(t, id).Status, "failed")
		expect(t, "failed task result callback posts", f.domain.counts().ResultPosts, 0)
		assertTaskCharge(t, f.admin, id, 0, 0, "")
		m.close(t)
	})

	t.Run("cancel_and_reclaim", func(t *testing.T) {
		f := setUpExternal(t, "cancel", false)
		id := f.project.submit(t, "cancel", f.agentID)
		m := f.startBridge(t, binary)
		f.checkIn(t, m)
		a := f.claim(t, m, id)
		f.project.consumer.want(t, 200, "POST", f.project.httpPath(f.agentID)+"/tasks/"+id+":cancel", object{})
		assertMCPStatus(t, m.ok(t, "status", object{"attempt_id": a.AttemptID}), a.AttemptID, "cancelling", "cancelled")
		m.call(t, "finish", object{"attempt_id": a.AttemptID, "status": "succeeded", "output": "late"}, "stale_lease", false)
		f.occupied(t, 1)
		assertMCPStatus(t, m.ok(t, "finish", object{"attempt_id": a.AttemptID, "status": "cancelled"}), a.AttemptID, "cancelled", "")
		f.occupied(t, 0)
		f.project.checkState(t, f.agentID, id, "TASK_STATE_CANCELED")
		cancelled := f.project.task(t, id)
		expect(t, "cancelled task", cancelled.Status, "cancelled")
		expect(t, "cancelled result reference", cancelled.ResultRef, "")
		expect(t, "cancelled result callback posts", f.domain.counts().ResultPosts, 0)
		assertTaskCharge(t, f.admin, id, 0, 0, "")
		m.close(t)
		t.Logf("A4 task=%s attempt=%s cancelling -> stale success refused -> cancelled; occupied_slots=0", id, a.AttemptID)
	})

	t.Run("disconnect_expire_and_retain_seat", func(t *testing.T) {
		f := setUpExternal(t, "expire", true, readTool)
		id := f.project.submit(t, "expire", f.agentID)
		m := f.startBridge(t, binary)
		f.checkIn(t, m)
		a := f.claim(t, m, id)
		m.call(t, "call_tool", toolArgs(a.AttemptID, "read-1", readTool), "tool_outcome_unknown", false)
		m.call(t, "call_tool", toolArgs(a.AttemptID, "read-retry", readTool), "tool_outcome_unknown", false)
		expect(t, "outstanding domain operations", f.domain.counts().OutstandingTools, 1)
		expect(t, "domain posts after an unknown outcome", f.domain.counts().ToolPosts, 1)

		f.proxy.setDown(true)
		expired := f.project.waitForTask(t, id, "cancelling")
		expect(t, "Gateway cancellation reason", expired.Reason, "lease_expired")
		f.proxy.setDown(false)
		assertMCPStatus(t, m.ok(t, "status", object{"attempt_id": a.AttemptID}), a.AttemptID, "cancelling", "lease_expired")
		m.call(t, "finish", object{"attempt_id": a.AttemptID, "status": "succeeded", "output": "expired"}, "stale_lease", false)
		m.close(t)
		f.occupied(t, 1)

		m = f.startBridge(t, binary)
		m.call(t, "check_in", resourceCheckIn(), "reclaim_pending", true)
		m.close(t)
		f.occupied(t, 1)
		stillHeld := f.project.task(t, id)
		expect(t, "unreclaimed task", stillHeld.Status, "cancelling")
		expect(t, "expired result reference", stillHeld.ResultRef, "")
		expect(t, "expired result callback posts", f.domain.counts().ResultPosts, 0)
		t.Logf("A4 task=%s attempt=%s lease_expired stale_lease reclaim_pending after reconnect; occupied_slots=1", id, a.AttemptID)
	})
}

func assertMCPStatus(t *testing.T, r response, attempt, status, reason string) {
	t.Helper()
	got := readJSON[struct {
		Attempt string    `json:"attempt_id"`
		Status  string    `json:"status"`
		Reason  string    `json:"reason_code"`
		Expires time.Time `json:"expires_at"`
	}](t, r)
	expect(t, "bridge status attempt", got.Attempt, attempt)
	expect(t, "bridge attempt status", got.Status, status)
	expect(t, "bridge attempt reason", got.Reason, reason)
	if status == "cancelling" && got.Expires.IsZero() {
		t.Fatal("cancelling bridge status omitted the lease deadline")
	}
}

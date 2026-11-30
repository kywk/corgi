package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/lib/pq"
)

const (
	otherWorkspace = "restricted"
	priceMinor     = 125
	priceCurrency  = "TWD"
)

type externalFixture struct {
	harness
	project       project
	domain        *domainService
	nodeID, token string
	agentID       string
	config        object
}

func setUpExternal(t *testing.T, name string, disconnectTool bool, tools ...string) externalFixture {
	t.Helper()
	h := newHarness(t)
	id := "a4-" + name
	p := h.setUpProject(t, id, id+"-pool", []string{workspace, otherWorkspace}, []string{readTool, deleteTool})
	h.admin.want(t, 200, "PUT", "/v1/admin/resource-pools/"+p.pool, object{"capacity": 1})
	agentID := id + "-external"
	h.createAgent(t, agentID, "external", "", tools, fixedPrice(priceMinor))
	h.assignAgent(t, p, workspace, agentID)
	h.assignAgent(t, p, otherWorkspace, agentID)
	domain := newDomain(t, h, p.id, h.projectKey(t, p.id, workspace), disconnectTool)
	nodeID := id + "-worker"
	token := h.issueNode(t, nodeID, p.pool, "self_managed", "external", []string{p.id}, []string{workspace})
	local := domain.config()
	local["tool_urls"] = object{readTool: domain.url + "/tools/" + readTool, deleteTool: domain.url + "/tools/" + deleteTool}
	cfg := h.nodeConfig(nodeID, "external", object{p.id: local})
	cfg["state_dir"] = filepath.Join(t.TempDir(), "private-state")
	schema := object{
		"type": "object", "properties": object{"note_id": object{"type": "string"}},
		"required": []string{"note_id"}, "additionalProperties": false,
	}
	cfg["tools"] = []object{
		{"id": readTool, "name": "read_note", "description": "Read a fixture note", "parameters": schema},
		{"id": deleteTool, "name": "delete_note", "description": "Delete a fixture note", "parameters": schema},
	}
	return externalFixture{harness: h, project: p, domain: domain, nodeID: nodeID, token: token, agentID: agentID, config: cfg}
}

func fixedPrice(amount int) object {
	return object{"kind": "fixed", "amount_minor": amount, "currency": priceCurrency}
}

func assertTaskCharge(t *testing.T, taskID string, count, amount int, currency string) {
	t.Helper()
	dsn := os.Getenv("CORGI_N6_DATABASE")
	if dsn == "" {
		t.Fatal("fixture PostgreSQL connection is required to check task charges")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var gotCount, gotAmount int
	var gotCurrency string
	err = db.QueryRowContext(ctx, `SELECT count(*), COALESCE(sum(amount_minor), 0), COALESCE(min(currency), '')
		FROM gateway_task_charges WHERE task_id = $1`, taskID).Scan(&gotCount, &gotAmount, &gotCurrency)
	if err != nil {
		t.Fatal(err)
	}
	expect(t, "task charge count", gotCount, count)
	expect(t, "task charge total in minor units", gotAmount, amount)
	expect(t, "task charge currency", gotCurrency, currency)
}

func (f externalFixture) startBridge(t *testing.T) *stdioSession {
	t.Helper()
	return startStdio(t, command(t, "worker-mcp", f.token, f.config))
}

func (f externalFixture) checkIn(t *testing.T, m *stdioSession) {
	t.Helper()
	ready := readJSON[struct {
		Status  string
		NodeID  string `json:"node_id"`
		Version int    `json:"contract_version"`
	}](t, m.ok(t, "check_in", object{}))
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
	TaskID    string    `json:"task_id"`
	AttemptID string    `json:"attempt_id"`
	Project   string    `json:"project_id"`
	Workspace string    `json:"workspace_id"`
	AgentID   string    `json:"agent_id"`
	Expires   time.Time `json:"expires_at"`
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
	return a
}

func toolArgs(attempt, call, tool string) object {
	return object{"attempt_id": attempt, "call_id": call, "tool_id": tool, "arguments": object{"note_id": "welcome"}}
}

func TestA4(t *testing.T) {
	t.Run("complete_after_lost_replies", func(t *testing.T) {
		f := setUpExternal(t, "complete", false, readTool)
		id := f.project.submit(t, "complete", workspace, f.agentID)
		m := f.startBridge(t)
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
		for _, event := range f.audit(t, f.project.id) {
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
		assertTaskCharge(t, id, 0, 0, "")
		finishPath := base + "/attempts/" + a.AttemptID + "/finish"
		f.proxy.dropNextOK(finishPath)
		m.call(t, "finish", finish, "gateway_unavailable", true)
		finished := f.project.task(t, id)
		expect(t, "task state after lost finish reply", finished.Status, "succeeded")
		assertTaskCharge(t, id, 1, priceMinor, priceCurrency)
		assertMCPStatus(t, m.ok(t, "finish", finish), a.AttemptID, "succeeded", "")
		expect(t, "committed and replayed finish responses", f.proxy.count(finishPath, 200), 2)
		expect(t, "idempotent result callback posts", f.domain.counts().ResultPosts, 2)
		expect(t, "idempotent result writes", f.domain.counts().ResultWrites, 1)
		f.domain.verifyOwnerRead(t, f.project, finished, output)
		f.occupied(t, 0)
		expect(t, "replayed task submission", f.project.submit(t, "complete", workspace, f.agentID), id)
		assertTaskCharge(t, id, 1, priceMinor, priceCurrency)
		m.close(t)
		t.Logf("A4 task=%s attempt=%s claims=1 tool_runs=1 result_posts=2 result_writes=1 finish_responses=2 owner_result=200 charge=%d %s minor units", id, a.AttemptID, priceMinor, priceCurrency)
	})

	t.Run("no_eligible_task", func(t *testing.T) {
		f := setUpExternal(t, "empty", false)
		f.configureDirectModel(t, f.project.id)
		const managedAgent = "a4-empty-managed"
		f.createAgent(t, managedAgent, "node_direct", modelID, nil, nil)
		f.assignAgent(t, f.project, workspace, managedAgent)
		managed := f.project.submit(t, "managed", workspace, managedAgent)
		outside := f.project.submit(t, "other-workspace", otherWorkspace, f.agentID)
		m := f.startBridge(t)
		f.checkIn(t, m)
		out := readJSON[struct{ Status string }](t, m.ok(t, "claim", object{}))
		expect(t, "bridge with only ineligible work", out.Status, "empty")
		for _, queued := range []task{f.project.task(t, managed), f.project.taskIn(t, otherWorkspace, outside)} {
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
		id := f.project.submit(t, "failed", workspace, f.agentID)
		m := f.startBridge(t)
		f.checkIn(t, m)
		a := f.claim(t, m, id)
		finish := object{"attempt_id": a.AttemptID, "status": "failed"}
		assertMCPStatus(t, m.ok(t, "finish", finish), a.AttemptID, "failed", "")
		assertMCPStatus(t, m.ok(t, "finish", finish), a.AttemptID, "failed", "")
		expect(t, "failed task", f.project.task(t, id).Status, "failed")
		expect(t, "failed task result callback posts", f.domain.counts().ResultPosts, 0)
		assertTaskCharge(t, id, 0, 0, "")
		m.close(t)
	})

	t.Run("cancel_and_reclaim", func(t *testing.T) {
		f := setUpExternal(t, "cancel", false)
		id := f.project.submit(t, "cancel", workspace, f.agentID)
		m := f.startBridge(t)
		f.checkIn(t, m)
		a := f.claim(t, m, id)
		f.project.consumers[workspace].want(t, 200, "POST", "/v1/tasks/"+id+"/cancel", object{})
		assertMCPStatus(t, m.ok(t, "status", object{"attempt_id": a.AttemptID}), a.AttemptID, "cancelling", "cancelled")
		m.call(t, "finish", object{"attempt_id": a.AttemptID, "status": "succeeded", "output": "late"}, "stale_lease", false)
		f.occupied(t, 1)
		assertMCPStatus(t, m.ok(t, "finish", object{"attempt_id": a.AttemptID, "status": "cancelled"}), a.AttemptID, "cancelled", "")
		f.occupied(t, 0)
		cancelled := f.project.task(t, id)
		expect(t, "cancelled task", cancelled.Status, "cancelled")
		expect(t, "cancelled result reference", cancelled.ResultRef, "")
		expect(t, "cancelled result callback posts", f.domain.counts().ResultPosts, 0)
		assertTaskCharge(t, id, 0, 0, "")
		m.close(t)
		t.Logf("A4 task=%s attempt=%s cancelling -> stale success refused -> cancelled; occupied_slots=0", id, a.AttemptID)
	})

	t.Run("disconnect_expire_and_retain_seat", func(t *testing.T) {
		f := setUpExternal(t, "expire", true, readTool)
		id := f.project.submit(t, "expire", workspace, f.agentID)
		m := f.startBridge(t)
		f.checkIn(t, m)
		a := f.claim(t, m, id)
		m.call(t, "call_tool", toolArgs(a.AttemptID, "read-1", readTool), "tool_outcome_unknown", false)
		m.call(t, "call_tool", toolArgs(a.AttemptID, "read-retry", readTool), "tool_outcome_unknown", false)
		expect(t, "outstanding domain operations", f.domain.counts().OutstandingTools, 1)
		expect(t, "domain posts after an unknown outcome", f.domain.counts().ToolPosts, 1)

		f.proxy.setDown(true)
		m.call(t, "status", object{"attempt_id": a.AttemptID}, "gateway_unavailable", true)
		expired := f.project.waitForTask(t, id, "cancelling")
		expect(t, "Gateway cancellation reason", expired.Reason, "lease_expired")
		f.proxy.setDown(false)
		assertMCPStatus(t, m.ok(t, "status", object{"attempt_id": a.AttemptID}), a.AttemptID, "cancelling", "lease_expired")
		m.call(t, "finish", object{"attempt_id": a.AttemptID, "status": "succeeded", "output": "expired"}, "stale_lease", false)
		m.call(t, "finish", object{"attempt_id": a.AttemptID, "status": "cancelled"}, "reclaim_pending", true)
		m.close(t)
		f.occupied(t, 1)

		m = f.startBridge(t)
		m.call(t, "check_in", object{}, "reclaim_pending", true)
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

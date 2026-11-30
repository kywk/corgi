package gateway

import (
	"database/sql"
	"encoding/json"
	"slices"
	"sync"
	"testing"
)

func TestPostgresCompanyTaskSnapshotAndCharges(t *testing.T) {
	f := postgresFixture(t)
	other := f
	other.base = other.start()
	policy := basicPolicy("qa", "ops")
	policy.ModelRequestBudget = 10
	f.project("alpha", policy, policy)
	key := f.key("alpha", RoleProject, "qa", "ops").Token
	admin := f.key("alpha", RoleProjectAdmin).Token
	const catalog = "/admin/company-agents/" + testAgent
	const assignmentPath = "/admin/projects/alpha/workspaces/qa/agents/" + testAgent
	f.addAgent(testAgent, "work", routeNone, 0, "records.read")
	initialPrice := AgentPricing{Kind: "fixed", AmountMinor: 125, Currency: "TWD"}
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]any{
		"harness": "Original platform instructions.", "skills": []string{"screen", "summarize"}, "pricing": initialPrice,
	})
	input := taskInput("ordered-task")
	checkFault(t, f.want(404, "POST", "/tasks", key, "alice", input), "not_found")
	f.want(200, "PUT", assignmentPath, testAdmin, "", map[string]bool{"allow_project_customization": true})
	f.want(200, "PATCH", assignmentPath, admin, "", map[string]any{
		"domain_instructions": "Use local terminology.", "skills": []string{"screen"},
	})
	discover := func(ws string, want ...CompanyAgentSummary) {
		t.Helper()
		res := f.want(200, "GET", "/agents?workspace_id="+ws, key, "alice", nil)
		agents := unpack[map[string][]CompanyAgentSummary](t, res)["agents"]
		if agents == nil || !slices.Equal(agents, want) {
			t.Fatalf("workspace %s returned %s", ws, res.body)
		}
	}
	discover("qa", CompanyAgentSummary{ID: testAgent, Name: testAgent})
	discover("ops")
	wrongWorkspace := input
	wrongWorkspace.WorkspaceID = "ops"
	checkFault(t, f.want(404, "POST", "/tasks", key, "alice", wrongWorkspace), "not_found")
	checkFault(t, f.want(400, "POST", "/tasks", key, "alice", map[string]any{
		"workspace_id": "qa", "capability": "work", "input": "old", "idempotency_key": "old-format",
	}), "invalid_request")
	checkFault(t, f.want(400, "POST", "/tasks?model_id=assist", key, "alice", input), "invalid_request")
	for _, field := range []string{"capability", "model_id", "model_route", "model_requests", "tools", "harness", "skills", "pricing", "domain_instructions", "node_id"} {
		body := map[string]any{"workspace_id": "qa", "agent_id": testAgent, "input": input.Input, "idempotency_key": input.IdempotencyKey}
		body[field] = nil
		checkFault(t, f.want(400, "POST", "/tasks", key, "alice", body), "invalid_request")
	}
	checkFault(t, f.want(403, "POST", "/tasks", admin, "alice", input), "forbidden")
	checkFault(t, f.want(403, "PATCH", assignmentPath, key, "alice", map[string]string{"domain_instructions": "client override"}), "forbidden")

	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	checkCharge := func(id string, count int, price AgentPricing) {
		t.Helper()
		var gotCount int
		var amount int64
		var currency string
		err := db.QueryRow(`SELECT count(*), COALESCE(max(amount_minor),0), COALESCE(max(currency),'')
			FROM gateway_task_charges WHERE task_id=$1`, id).Scan(&gotCount, &amount, &currency)
		if err != nil || gotCount != count || amount != price.AmountMinor || currency != price.Currency {
			t.Fatalf("task %s charge rows %d, amount %d, currency %q, error %v", id, gotCount, amount, currency, err)
		}
	}
	checkOriginalWork := func(work assignment, taskID string) {
		t.Helper()
		if work.TaskID != taskID || work.AgentID != testAgent || work.ModelRoute != routeNone || work.ModelID != "" ||
			work.Harness != "Original platform instructions." || work.DomainInstructions != "Use local terminology." ||
			!slices.Equal(work.Tools, []string{"records.read"}) || !slices.Equal(work.Skills, []string{"screen"}) {
			t.Fatalf("original configuration changed: %+v", work.AssignmentWork)
		}
	}
	const originalNode = "original-worker"
	const newNode = "new-worker"
	originalToken := f.node(originalNode, "self_managed", "alpha")
	newToken := f.node(newNode, "managed", "alpha")
	id := f.submit(key, input)
	first := f.claim(200, originalNode, originalToken, "first")
	checkOriginalWork(first, id)
	checkCharge(id, 0, AgentPricing{})

	f.gatewayModel("alpha", true)
	newPrice := AgentPricing{Kind: "fixed", AmountMinor: 325, Currency: "USD"}
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]any{
		"harness": "New platform instructions.", "skills": []string{"summarize"}, "pricing": newPrice,
		"tools": []string{}, "model_route": routeGateway, "model_id": "assist", "model_requests": 2,
	})
	f.want(200, "PATCH", assignmentPath, admin, "", map[string]any{
		"domain_instructions": "Use updated terminology.", "skills": []string{"summarize"},
	})
	beat := unpack[nodeHeartbeat](t, f.want(200, "POST", "/nodes/"+originalNode+"/heartbeat", originalToken, "", nil))
	if len(beat.Assignments) != 1 {
		t.Fatalf("running work disappeared after an edit: %+v", beat)
	}
	checkOriginalWork(beat.Assignments[0], id)
	if replay := f.submit(key, input); replay != id {
		t.Fatalf("an edited configuration changed the replay ID to %s", replay)
	}
	f.finish(200, originalNode, originalToken, first, "waiting_input", "ref:prompt")
	checkCharge(id, 0, AgentPricing{})
	f.want(202, "POST", "/tasks/"+id+"/resume", key, "alice", map[string]any{"input": "answer", "idempotency_key": "answer"})
	f.claim(204, newNode, newToken, "wrong-route")
	second := f.claim(200, originalNode, originalToken, "second")
	checkOriginalWork(second, id)

	var replies [2]wireResponse
	var errs [2]error
	var concurrent sync.WaitGroup
	for i, instance := range []fixture{f, other} {
		concurrent.Add(1)
		go func() {
			defer concurrent.Done()
			replies[i], errs[i] = instance.exchange("POST", "/nodes/"+originalNode+"/attempts/"+second.AttemptID+"/finish", originalToken, "", map[string]any{
				"lease_version": second.LeaseVersion, "reclaimed": true, "status": "succeeded", "result_ref": "ref:answer",
			})
		}()
	}
	concurrent.Wait()
	for i, res := range replies {
		if errs[i] != nil || res.code != 200 || unpack[Task](t, res).Status != "succeeded" {
			t.Fatalf("finish %d returned %d %s (%v)", i, res.code, res.body, errs[i])
		}
	}
	checkCharge(id, 1, initialPrice)

	input.IdempotencyKey = "after-update"
	newID := f.submit(key, input)
	f.claim(204, originalNode, originalToken, "new-route")
	updated := f.claim(200, newNode, newToken, "new-route")
	if updated.TaskID != newID || updated.ModelRoute != routeGateway || updated.ModelID != "assist" || updated.ModelRequests != 2 ||
		updated.Harness != "New platform instructions." || updated.DomainInstructions != "Use updated terminology." ||
		len(updated.Tools) != 0 || !slices.Equal(updated.Skills, []string{"summarize"}) {
		t.Fatalf("fresh submission did not use the edited agent: %+v", updated.AssignmentWork)
	}
	f.finish(200, newNode, newToken, updated, "failed", "")
	checkCharge(newID, 0, AgentPricing{})
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]bool{"enabled": false})
	discover("qa")
	checkFault(t, f.want(404, "POST", "/tasks", key, "alice", input), "not_found")
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]bool{"enabled": true})
	f.want(204, "DELETE", assignmentPath, testAdmin, "", nil)
	discover("qa")
	checkFault(t, f.want(404, "POST", "/tasks", key, "alice", input), "not_found")
	if got := f.task(key, id); got.Status != "succeeded" || got.AgentID != testAgent || got.ResultRef != "ref:answer" {
		t.Fatalf("revocation hid an owned completed task: %+v", got)
	}
	checkCharge(id, 1, initialPrice)
	var snapshot CompanyAgentSnapshot
	var raw []byte
	if err := db.QueryRow(`SELECT agent_snapshot FROM gateway_tasks WHERE id=$1`, id).Scan(&raw); err != nil ||
		json.Unmarshal(raw, &snapshot) != nil || snapshot.Pricing != initialPrice {
		t.Fatalf("original pricing snapshot was changed: %s (%v)", raw, err)
	}
}

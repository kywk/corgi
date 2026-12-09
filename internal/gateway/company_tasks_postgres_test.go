package gateway

import (
	"encoding/json"
	"slices"
	"sync"
	"testing"
	"time"
)

func TestPostgresCompanyTaskSnapshotAndCharges(t *testing.T) {
	scope := Scope{WorkspaceID: "alpha", ProjectID: "qa"}
	f := newPostgresFixture(t).withResourceHosts(routeGateway, []Scope{scope}, "original-worker")
	f.config.LeaseTTL = 30 * time.Second
	f.base = f.start()
	policy := basicPolicy()
	policy.ModelRequestBudget = 10
	f.project("alpha", policy, policy, "qa", "ops")
	issued := f.key("alpha", "qa")
	key := issued.Token
	const catalog = "/admin/company-agents/" + testAgent
	initialPrice := AgentPricing{Kind: "fixed", AmountMinor: 125, Currency: "TWD"}
	input := taskInput("ordered-task")
	checkFault(t, f.want(404, "POST", "/tasks", key, "alice", input), "not_found")
	db := f.releaseDB()
	initial := consumerFixtureSnapshot(testAgent, "work", 1)
	initial.Harness, initial.DomainInstructions, initial.Pricing = "Original platform instructions.", "Use local terminology.", initialPrice
	initial.Tools, initial.Skills = []string{"records.read"}, []string{"screen"}
	seedConsumerModel(t, db, scope.WorkspaceID, ProviderModelRef{ProviderID: initial.ProviderID, ModelID: initial.ModelID})
	f.addConsumerAgent(initial)
	seedConsumerAgent(t, db, scope, testAgent)
	publication := consumerFixturePublication{scope: {initial}}
	f, other := pw06Start(f, publication), pw06Start(f, publication)
	checkFault(t, f.want(400, "POST", "/tasks", key, "alice", map[string]any{
		"workspace_id": "qa", "agent_id": testAgent, "input": "old", "idempotency_key": "old-format",
	}), "invalid_request")
	checkFault(t, f.want(400, "POST", "/tasks?model_id=assist", key, "alice", input), "invalid_request")
	for _, field := range []string{"workspace_id", "agent_id", "capability", "model_id", "model_route", "model_requests", "tools", "harness", "skills", "pricing", "domain_instructions", "node_id"} {
		body := map[string]any{"target": input.Target, "input": input.Input, "idempotency_key": input.IdempotencyKey}
		body[field] = nil
		checkFault(t, f.want(400, "POST", "/tasks", key, "alice", body), "invalid_request")
	}
	checkFault(t, f.want(403, "POST", "/tasks", testAdmin, "alice", input), "forbidden")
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
	checkInstructions := func(work assignment, snapshot CompanyAgentSnapshot) {
		t.Helper()
		if work.PolicyAgentResources == nil || !work.PolicyAgentResources.VerifyText() {
			t.Fatal("assignment lacks a valid v2 resource manifest")
		}
		var text []string
		for _, layer := range work.PolicyAgentResources.InstructionLayers {
			for _, entry := range layer.Entries {
				text = append(text, entry.TextBody)
			}
		}
		for _, want := range []string{snapshot.Harness, snapshot.DomainInstructions} {
			if !slices.Contains(text, want) {
				t.Fatalf("expected instructions missing from the v2 manifest: %q", want)
			}
		}
	}
	checkOriginalWork := func(work assignment, taskID string) {
		t.Helper()
		if work.TaskID != taskID || work.AgentID != testAgent || work.ModelRoute != routeGateway || work.ModelID != initial.ModelID ||
			!slices.Equal(work.Tools, []string{"records.read"}) || !slices.Equal(work.Skills, []string{"screen"}) {
			t.Fatalf("original configuration changed: %+v", work.AssignmentWork)
		}
		checkInstructions(work, initial)
	}
	const originalNode = "original-worker"
	originalToken := f.node(originalNode, "managed", "alpha")
	id := f.submit(key, input)
	first := f.claimLoaded(originalNode, originalToken, "first")
	checkOriginalWork(first, id)
	checkCharge(id, 0, AgentPricing{})
	rotationPath := "/admin/workspaces/alpha/projects/qa/keys/" + issued.Key.ID + "/rotate"
	rotated := unpack[issuedKey](t, f.want(201, "POST", rotationPath, testAdmin, "", nil))
	releaseExec(t, db, `UPDATE gateway_keys SET expires_at=clock_timestamp() WHERE id=$1`, issued.Key.ID)
	f.want(401, "GET", "/tasks/"+id, key, "alice", nil)
	key = rotated.Token

	newPrice := AgentPricing{Kind: "fixed", AmountMinor: 325, Currency: "USD"}
	f.want(200, "PATCH", catalog, testAdmin, "", map[string]any{
		"harness": "New platform instructions.", "skills": []string{"summarize"}, "pricing": newPrice,
		"tools": []string{}, "model_requests": 2,
	})
	beat := unpack[nodeHeartbeat](t, f.beat("/nodes/"+originalNode, originalToken, nil))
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
	second := f.claimLoaded(originalNode, originalToken, "second")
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

	updatedSnapshot := initial
	updatedSnapshot.Harness, updatedSnapshot.DomainInstructions, updatedSnapshot.Pricing = "New platform instructions.", "Use updated terminology.", newPrice
	updatedSnapshot.ModelRequests, updatedSnapshot.AgentRevision = 2, 2
	updatedSnapshot.Tools, updatedSnapshot.Skills = []string{}, []string{"summarize"}
	newer := pw06Start(f, consumerFixturePublication{scope: {updatedSnapshot}})
	input.IdempotencyKey = "after-update"
	newID := newer.submit(key, input)
	updated := newer.claimLoaded(originalNode, originalToken, "new-publication")
	if updated.TaskID != newID || updated.ModelRoute != routeGateway || updated.ModelID != "assist" || updated.ModelRequests != 2 ||
		len(updated.Tools) != 0 || !slices.Equal(updated.Skills, []string{"summarize"}) {
		t.Fatalf("fresh submission did not use the edited agent: %+v", updated.AssignmentWork)
	}
	checkInstructions(updated, updatedSnapshot)
	newer.finish(200, originalNode, originalToken, updated, "failed", "")
	checkCharge(newID, 0, AgentPricing{})
	withdrawn := pw06Start(f, consumerFixturePublication{})
	checkFault(t, withdrawn.want(404, "POST", "/tasks", key, "alice", input), "not_found")
	if got := withdrawn.task(key, id); got.Status != "succeeded" || got.AgentID != testAgent || got.ResultRef != "ref:answer" {
		t.Fatalf("withdrawing a publication hid an owned completed task: %+v", got)
	}
	checkCharge(id, 1, initialPrice)
	var snapshot CompanyAgentSnapshot
	var raw []byte
	if err := db.QueryRow(`SELECT agent_snapshot FROM gateway_tasks WHERE id=$1`, id).Scan(&raw); err != nil ||
		json.Unmarshal(raw, &snapshot) != nil || snapshot.Pricing != initialPrice {
		t.Fatalf("original pricing snapshot was changed: %s (%v)", raw, err)
	}
}

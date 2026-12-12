package integration

import (
	"testing"
)

func TestWorkbench(t *testing.T) {
	const nodeID = "workbench-worker"
	scope := project{id: "workbench-primary", workspace: workspace}
	h := newHarness(t, nil, fixtureResourceHost(scope, nodeID, "gateway"))
	h.createWorkspace(t, workspace)
	h.createWorkspace(t, otherWorkspace)
	const agent = "workbench-agent"
	primary := h.createProject(t, workspace, "workbench-primary", "default", []string{modelID}, nil)
	other := h.createProject(t, workspace, "workbench-other", "default", []string{modelID}, nil)
	foreign := h.createProject(t, otherWorkspace, "workbench-foreign", "default", []string{modelID}, nil)
	h.configureGatewayModel(t, workspace)
	h.createAgent(t, agent, "gateway", gatewayProviderID, modelID, nil, fixedPrice(priceMinor))

	assignment := object{"allow_project_customization": false}
	wantError(t, h.admin, 403, "policy_denied", "PUT", projectPath(foreign.workspace, foreign.id)+"/agents/"+agent, assignment)
	h.assignAgent(t, primary, agent)
	revision := h.publish(t, primary, agent)
	primaryKeys := projectPath(primary.workspace, primary.id) + "/keys"
	key := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", primaryKeys, governanceKeyBody("workbench-key")))
	primary.consumer = h.serviceKey(key.Token)
	other.consumer = h.projectKey(t, other)
	primary.requireAgentTarget(t, revision, agent)
	other.consumer.want(t, 404, "GET", primary.cardPath(agent), nil)
	base := primary.httpPath(agent)
	other.consumer.want(t, 404, "POST", base+"/message:send", noteMessage("outside"))
	primary.consumer.want(t, 400, "POST", base+"/message:send", message("invalid", object{"note_id": "welcome", "model_id": modelID}))

	id := primary.submit(t, "workbench-submit", agent)
	other.consumer.want(t, 404, "GET", base+"/tasks/"+id, nil)
	rpc := readJSON[struct{ Result struct{ Task a2aTask } }](t, primary.consumer.want(t, 200, "POST", "/agents/"+primary.alias(agent)+"/a2a", object{"jsonrpc": "2.0", "id": 1, "method": "SendMessage", "params": noteMessage("workbench-submit")}))
	expect(t, "same message across A2A bindings", rpc.Result.Task.ID, id)
	node := registerGatewayFixtureNode(t, h, primary, nodeID)
	assignmentResult := claimFixtureTask(t, node, nodeID, id)
	finishFixtureTask(t, node, nodeID, assignmentResult, "succeeded")
	result := readJSON[struct {
		Artifacts []struct {
			Parts []struct{ Data struct{ Summary string } }
		}
	}](t, primary.consumer.want(t, 200, "GET", base+"/tasks/"+id, nil))
	if len(result.Artifacts) != 1 || len(result.Artifacts[0].Parts) != 1 || result.Artifacts[0].Parts[0].Data.Summary != "fixture result" {
		t.Fatal("missing verified result in A2A artifact")
	}
	completed := primary.task(t, id)
	expect(t, "finished task", completed.Status, "succeeded")
	expect(t, "task's Workspace", completed.Workspace, workspace)
	expect(t, "task's Project", completed.Project, primary.id)
	expect(t, "task's Agent", completed.AgentID, agent)
	assertTaskCharge(t, h.admin, id, 1, priceMinor, priceCurrency)

	unrelated := h.projectKey(t, primary)
	unrelated.want(t, 404, "GET", base+"/tasks/"+id, nil)
	rotated := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", primaryKeys+"/"+key.Key.ID+"/rotate", nil))
	expect(t, "rotation preserves lineage", rotated.Key.LineageID, key.Key.LineageID)
	primary.consumer.token = rotated.Token
	expect(t, "resubmission keeps the original task", primary.submit(t, "workbench-submit", agent), id)
	primary.checkState(t, agent, id, "TASK_STATE_COMPLETED")

	actions := make(map[string]bool)
	for _, event := range h.audit(t, primary.workspace, primary.id) {
		if event.TaskID == id {
			actions[event.Action] = true
		}
	}
	for _, action := range []string{"task.create", "attempt.claim", "attempt.finish"} {
		if !actions[action] {
			t.Errorf("task audit is missing %s (got %v)", action, actions)
		}
	}
}

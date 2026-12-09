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
	primary.consumer = api{base: h.admin.base, client: h.admin.client, token: key.Token, user: owner}
	other.consumer = h.projectKey(t, other)
	type target struct{ Type, ID string }
	type catalog struct {
		Revision int64 `json:"publication_revision"`
		Targets  []target
	}
	list := readJSON[catalog](t, primary.consumer.want(t, 200, "GET", "/v1/targets", nil))
	expect(t, "discovery publication revision", list.Revision, revision)
	if len(list.Targets) != 1 || list.Targets[0] != (target{"agent", agent}) {
		t.Fatal("discovery did not return the published Agent")
	}
	list = readJSON[catalog](t, other.consumer.want(t, 200, "GET", "/v1/targets", nil))
	expect(t, "unpublished Project discovery", len(list.Targets), 0)
	wantError(t, other.consumer, 404, "not_found", "POST", "/v1/tasks", taskRequest("outside", agent))

	id := primary.submit(t, "workbench-submit", agent)
	wantError(t, other.consumer, 404, "not_found", "GET", "/v1/tasks/"+id, nil)
	node := registerGatewayFixtureNode(t, h, primary, nodeID)
	assignmentResult := claimFixtureTask(t, node, nodeID, id)
	finishFixtureTask(t, node, nodeID, assignmentResult, "succeeded")
	completed := primary.task(t, id)
	expect(t, "finished task", completed.Status, "succeeded")
	expect(t, "task's Workspace", completed.Workspace, workspace)
	expect(t, "task's Project", completed.Project, primary.id)
	expect(t, "task's Agent", completed.AgentID, agent)
	assertTaskCharge(t, h.admin, id, 1, priceMinor, priceCurrency)

	unrelated := h.projectKey(t, primary)
	wantError(t, unrelated, 404, "not_found", "GET", "/v1/tasks/"+id, nil)
	rotated := readJSON[consumerEventKey](t, h.admin.want(t, 201, "POST", primaryKeys+"/"+key.Key.ID+"/rotate", nil))
	expect(t, "rotation preserves lineage", rotated.Key.LineageID, key.Key.LineageID)
	primary.consumer.token = rotated.Token
	expect(t, "resubmission keeps the original task", primary.submit(t, "workbench-submit", agent), id)
	expect(t, "rotated Key can read the original task", primary.task(t, id).ID, id)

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

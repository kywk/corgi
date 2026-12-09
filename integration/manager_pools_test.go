package integration

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/whippet/corgi/runtime"
)

func TestManagerPools(t *testing.T) {
	raw, err := os.ReadFile("../contracts/fixtures/node-sessions/manager-pools.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		AdminNode struct {
			Request object
		} `json:"admin_node"`
		CompanyAgent struct {
			Provider string `json:"provider_id"`
			Model    string `json:"model_id"`
		} `json:"company_agent"`
		Placement []struct {
			Name  string               `json:"name"`
			Pools []runtime.WorkerPool `json:"pools"`
		} `json:"placement"`
		Register struct {
			Request object
		}
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	var pools []runtime.WorkerPool
	for _, scenario := range fixture.Placement {
		if scenario.Name == "same_model_across_providers" {
			pools = scenario.Pools
			break
		}
	}
	if len(pools) != 2 {
		t.Fatal("fixture is missing the same-model scenario")
	}
	const nodeID, agent = "notes-team", "pool-notes"
	scope := project{id: "notes-project", workspace: "notes-ws"}
	h := newHarness(t, nil, fixtureResourceHost(scope, nodeID, "external"))
	ref := fixture.CompanyAgent
	h.createWorkspace(t, scope.workspace)
	p := h.createProject(t, scope.workspace, scope.id, "default", []string{ref.Model}, nil)
	for _, pool := range pools {
		h.externalProvider(t, p.workspace, pool.ProviderID, pool.Model)
	}
	h.createAgent(t, agent, "external", ref.Provider, ref.Model, nil, nil)
	h.assignAgent(t, p, agent)
	revision := h.publish(t, p, agent)
	p.consumer = h.projectKey(t, p)
	p.requireAgentTarget(t, revision, agent)

	node := h.admin
	node.actor = ""
	node.token = readJSON[struct{ Token string }](t, h.admin.want(t, 201, "POST", "/v1/admin/nodes", fixture.AdminNode.Request)).Token
	path := "/v1/nodes/" + nodeID
	fixture.Register.Request["worker_pools"] = pools
	fixture.Register.Request["agent_resource_capabilities"] = fixtureResourceCapabilities()
	node.want(t, 200, "POST", path+"/register", fixture.Register.Request)
	id := p.submit(t, "pool-task", agent)
	claim := func(pool string) object {
		return object{"request_id": "claim-" + pool, "task_id": id, "worker_pool": pool, "worker_slot": 0}
	}
	node.want(t, 204, "POST", path+"/claim", claim("claude"))
	claimed := node.want(t, 200, "POST", path+"/claim", claim("codex"))
	// runtime.Assignment has its own UnmarshalJSON, which an embedding struct
	// inherits; decode the seat fields separately, as cmd/worker-mcp does.
	result := readJSON[struct{ Assignment runtime.Assignment }](t, claimed).Assignment
	seat := readJSON[struct {
		Assignment struct {
			Pool  string `json:"worker_pool"`
			Model string `json:"worker_model"`
		}
	}](t, claimed).Assignment
	expect(t, "claimed task", result.TaskID, id)
	expect(t, "claimed pool", seat.Pool, "codex")
	expect(t, "pool model", seat.Model, ref.Model)
	expect(t, "pool Provider", result.WorkerProviderID, ref.Provider)
}

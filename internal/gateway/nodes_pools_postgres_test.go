package gateway

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/whippet/corgi/internal/agentresources"
)

type poolFixture struct {
	AdminNode struct {
		Request map[string]any `json:"request"`
		Invalid []struct {
			Name    string         `json:"name"`
			Request map[string]any `json:"request"`
		} `json:"invalid"`
	} `json:"admin_node"`
	Register struct {
		Request map[string]any `json:"request"`
	} `json:"register"`
	HeartbeatPools struct {
		After []workerPool `json:"after"`
	} `json:"heartbeat_pools"`
	PoolErrors []struct {
		Name  string       `json:"name"`
		Pools []workerPool `json:"worker_pools"`
	} `json:"pool_errors"`
	Placement []struct {
		Name  string `json:"name"`
		Tasks []struct {
			ID      string `json:"task_id"`
			ModelID string `json:"model_id"`
		} `json:"tasks"`
		Expected struct {
			Running int            `json:"running"`
			Queued  int            `json:"queued"`
			ByPool  map[string]int `json:"by_pool"`
		} `json:"expected"`
	} `json:"placement"`
}

func readPoolFixture(t *testing.T) poolFixture {
	t.Helper()
	raw, err := os.ReadFile("../../contracts/fixtures/node-sessions/manager-pools.json")
	if err != nil {
		t.Fatal(err)
	}
	var out poolFixture
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	out.AdminNode.Request["projects"] = []NodeProject{{WorkspaceID: managerWorkspace, ProjectID: managerProject}}
	for _, invalid := range out.AdminNode.Invalid {
		invalid.Request["projects"] = out.AdminNode.Request["projects"]
	}
	return out
}

type managerEnv struct {
	f      fixture
	app    *Gateway
	fx     poolFixture
	key    issuedKey
	token  string
	agents map[string]CompanyAgentSnapshot
}

const (
	managerNode      = "/nodes/notes-team"
	managerWorkspace = "notes-ws"
	managerProject   = fixtureNotesProject
	managerProvider  = "fixture-manager"
	managerClaude    = "claude-opus-5-5"
	managerCodex     = "gpt-6.2-sol"
)

// newManagerEnv creates the fixture's Project and registered five-slot manager.
func newManagerEnv(t *testing.T) managerEnv {
	t.Helper()
	f := newPostgresFixture(t).withResourceHosts(routeExternal, []Scope{{WorkspaceID: managerWorkspace, ProjectID: managerProject}}, "notes-team", "solo")
	f.base = f.start()
	policy := basicPolicy()
	policy.Capabilities, policy.ResourcePools, policy.MaxConcurrency = []string{"notes.summarize"}, []string{"default"}, 10
	policy.ModelIDs = []string{managerClaude, managerCodex, "unknown-model"}
	f.project(managerWorkspace, policy, policy, managerProject)
	f.externalProvider(managerWorkspace, managerProvider, policy.ModelIDs...)
	e := managerEnv{
		f: f, app: openEnterprise(t, f.config, f.adminConfig()), fx: readPoolFixture(t),
		key: f.key(managerWorkspace, managerProject), agents: make(map[string]CompanyAgentSnapshot),
	}
	e.token = unpack[struct {
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", e.fx.AdminNode.Request)).Token
	e.fx.Register.Request["agent_resource_capabilities"] = resourceCapabilities(agentresources.MaxResolveBytes)
	f.want(200, "POST", managerNode+"/register", e.token, "", e.fx.Register.Request)
	return e
}

func (e managerEnv) agent(id, model string) {
	e.f.t.Helper()
	snapshot := consumerFixtureSnapshot(id, "notes.summarize", 0)
	snapshot.ProviderID, snapshot.ModelID, snapshot.ModelRoute = managerProvider, model, routeExternal
	e.f.addConsumerAgent(snapshot)
	e.f.assignAgent(managerWorkspace, managerProject, id)
	e.agents[id] = snapshot
}

func (e managerEnv) submit(agent, key string) string {
	e.f.t.Helper()
	id, err := seedAgentTask(e.f.t, e.app, e.key.Key, e.agents[agent], key)
	if err != nil {
		e.f.t.Fatal(err)
	}
	return id
}

func (e managerEnv) claimSlot(code int, id, pool string, slot int) assignment {
	e.f.t.Helper()
	response := e.f.want(code, "POST", managerNode+"/claim", e.token, "",
		map[string]any{"request_id": id, "worker_pool": pool, "worker_slot": slot})
	if code != 200 {
		return assignment{}
	}
	a := unpack[map[string]assignment](e.f.t, response)["assignment"]
	e.f.loadTaskResources("notes-team", e.token, a)
	return a
}

func (e managerEnv) node() Node {
	e.f.t.Helper()
	nodes := unpack[map[string][]Node](e.f.t, e.f.want(200, "GET", "/admin/nodes", testAdmin, "", nil))["nodes"]
	return nodes[slices.IndexFunc(nodes, func(n Node) bool { return n.ID == "notes-team" })]
}

func TestPostgresManagerDeclarations(t *testing.T) {
	e := newManagerEnv(t)
	f := e.f
	for _, c := range e.fx.AdminNode.Invalid {
		c.Request["name"], c.Request["pool_id"] = c.Name, "default"
		checkFault(t, f.want(400, "POST", "/admin/nodes", testAdmin, "", c.Request), "invalid_request")
	}
	register := func(pools any) map[string]any {
		return map[string]any{"kind": "manager", "model_route": routeExternal, "capabilities": []string{"notes.summarize"}, "worker_pools": pools}
	}
	tooMany := make([]workerPool, 17)
	for i := range tooMany {
		tooMany[i] = workerPool{PoolID: fmt.Sprint("p", i), Capacity: 1}
	}
	for _, c := range e.fx.PoolErrors {
		checkFault(t, f.want(400, "POST", managerNode+"/register", e.token, "", register(c.Pools)), "invalid_request")
		checkFault(t, f.beatWant(400, managerNode, e.token, map[string]any{"worker_pools": c.Pools}), "invalid_request")
	}
	checkFault(t, f.want(400, "POST", managerNode+"/register", e.token, "", register(tooMany)), "invalid_request")
	if n := e.node(); len(n.WorkerPools) != 2 || n.WorkerPools[0].HostType != "claude_code" || n.WorkerPools[0].ProviderID != managerProvider || n.AvailableSlots != 5 {
		t.Fatalf("rejected declarations changed the pools: %+v", n.WorkerPools)
	}
	// Omitting the field keeps the declaration on heartbeat and resets it on register.
	hb := unpack[nodeHeartbeat](t, f.beatWant(200, managerNode, e.token, map[string]any{}))
	if len(hb.Agent.WorkerPools) != 2 {
		t.Fatalf("heartbeat dropped the pools: %+v", hb.Agent)
	}
	f.want(200, "POST", managerNode+"/register", e.token, "", register(nil))
	want := []WorkerPoolStatus{{PoolID: "default", Capacity: 5}}
	if n := e.node(); !slices.Equal(n.WorkerPools, want) {
		t.Fatalf("default pool: %+v", n.WorkerPools)
	}
	// A manager with more than one seat must name the pool and slot.
	checkFault(t, f.want(400, "POST", managerNode+"/claim", e.token, "", map[string]any{"request_id": "no-slot"}), "invalid_request")
	e.claimSlot(204, "default-4", "default", 4)
	e.claimSlot(400, "default-5", "default", 5)

	managed := f.node("plain", "managed", managerWorkspace)
	checkFault(t, f.want(400, "POST", "/nodes/plain/register", managed, "", map[string]any{
		"worker_pools": []workerPool{{PoolID: "p", Capacity: 1}}}), "invalid_request")
	f.want(200, "POST", "/nodes/plain/register", managed, "", map[string]any{})
	checkFault(t, f.want(400, "POST", "/nodes/plain/claim", managed, "", map[string]any{
		"request_id": "r", "worker_pool": "default", "worker_slot": 0}), "invalid_request")
}

func TestPostgresManagerPoolClaims(t *testing.T) {
	e := newManagerEnv(t)
	f := e.f
	e.agent("claude-only", managerClaude)
	e.agent("codex-only", managerCodex)

	first := e.submit("claude-only", "t1")
	a := e.claimSlot(200, "claim-claude-0-118", "claude", 0)
	if a.TaskID != first || *a.WorkerPool != "claude" || *a.WorkerSlot != 0 || *a.WorkerModel != "claude-opus-5-5" {
		t.Fatalf("assignment: %+v", a)
	}
	e.claimSlot(204, "claim-claude-1-119", "claude", 1)
	checkFault(t, f.want(409, "POST", managerNode+"/claim", e.token, "",
		map[string]any{"request_id": "claim-claude-0-120", "worker_pool": "claude", "worker_slot": 0}), "capacity_exhausted")
	e.submit("codex-only", "c1")
	e.submit("codex-only", "c2")
	e.claimSlot(200, "codex-0", "codex", 0)
	e.claimSlot(200, "codex-1", "codex", 1)
	e.claimSlot(409, "claim-codex-0-121", "codex", 0)
	e.claimSlot(400, "claim-x-0-122", "missing", 0)
	e.claimSlot(400, "claim-claude-3-123", "claude", 3)
	f.want(400, "POST", managerNode+"/claim", e.token, "", map[string]any{"request_id": "claim-124", "worker_slot": 0})
	if replay := e.claimSlot(200, "claim-claude-0-118", "claude", 0); replay.AttemptID != a.AttemptID {
		t.Fatalf("replay: %+v", replay)
	}
	e.claimSlot(409, "claim-claude-0-118", "claude", 1)

	hb := unpack[nodeHeartbeat](t, f.beatWant(200, managerNode, e.token, map[string]any{}))
	if !slices.Equal(hb.Agent.WorkerPools, []AgentWorkerPool{
		{PoolID: "claude", ProviderID: managerProvider, Model: managerClaude, Capacity: 3, Busy: 1},
		{PoolID: "codex", ProviderID: managerProvider, Model: managerCodex, Capacity: 2, Busy: 2},
	}) ||
		len(hb.Assignments) != 3 || hb.Assignments[0].WorkerPool == nil {
		t.Fatalf("heartbeat state: %+v", hb)
	}

	// Task detail and diagnostics show the pool and worker; consumer views do not.
	for _, path := range []string{"/admin/tasks/" + first, "/admin/tasks/" + first + "/diagnostics"} {
		body := string(f.want(200, "GET", path, testAdmin, "", nil).body)
		for _, field := range []string{`"worker_pool":"claude"`, `"worker_slot":0`, `"worker_provider_id":"fixture-manager"`, `"worker_model":"claude-opus-5-5"`} {
			if !strings.Contains(body, field) {
				t.Fatalf("%s is missing %s", path, field)
			}
		}
	}
	// Queue reasons follow the accepting pools, not the node total.
	e.agent("nobody", "unknown-model")
	for agent, reason := range map[string]string{"codex-only": reasonCapacity, "nobody": reasonNoNode} {
		id := e.submit(agent, "queued-"+agent)
		if got := f.adminTask(id); got.Status != "queued" || got.ReasonCode != reason {
			t.Fatalf("%s: status %s reason %s", agent, got.Status, got.ReasonCode)
		}
		listed := string(f.want(200, "GET", "/admin/tasks/"+id, testAdmin, "", nil).body)
		if !strings.Contains(listed, `"reason_code":"`+reason+`"`) {
			t.Fatalf("admin reason for %s: %s", agent, reason)
		}
	}
}

func TestPostgresManagerPoolsMatchProviderForSameModel(t *testing.T) {
	e := newManagerEnv(t)
	f := e.f
	const otherProvider = "other-manager"
	const otherWorkspace = "other-workspace"
	policy := basicPolicy()
	policy.ModelIDs = []string{managerCodex}
	f.project(otherWorkspace, policy, policy, fixtureOtherProject)
	f.externalProvider(otherWorkspace, otherProvider, managerCodex)
	wrong := workerPool{PoolID: "wrong", ProviderID: otherProvider, Model: managerCodex, Capacity: 1}
	right := workerPool{PoolID: "right", ProviderID: managerProvider, Model: managerCodex, Capacity: 1}
	pools := []workerPool{wrong, right}
	e.fx.Register.Request["worker_pools"] = pools
	checkFault(t, f.want(400, "POST", managerNode+"/register", e.token, "", e.fx.Register.Request), "invalid_request")
	checkFault(t, f.beatWant(400, managerNode, e.token, map[string]any{"worker_pools": pools}), "invalid_request")

	f.grantProvider(managerWorkspace, otherProvider)
	f.want(200, "POST", managerNode+"/register", e.token, "", e.fx.Register.Request)
	e.agent("codex-only", managerCodex)
	first := e.submit("codex-only", "first")
	e.claimSlot(204, "wrong-provider", "wrong", 0)
	a := e.claimSlot(200, "right-provider", "right", 0)
	if a.TaskID != first || a.WorkerProviderID == nil || *a.WorkerProviderID != managerProvider {
		t.Fatalf("claim lost the pool's Provider: %+v", a)
	}

	second := e.submit("codex-only", "second")
	env := nodeSessionEnv{f: f}
	sid := env.open("notes-team", e.token).SessionID
	code, state := env.poll("notes-team", e.token, sid, map[string]any{"leases": []leaseReference{{a.AttemptID, a.LeaseVersion}}})
	if code != 200 || state["work_available"] != false {
		t.Fatalf("wrong Provider raised a work hint: HTTP %d, %v", code, state)
	}
	if task := f.adminTask(second); task.Status != "queued" || task.ReasonCode != reasonCapacity {
		t.Fatalf("wrong Provider counted as available capacity: %+v", task)
	}
	f.finish(200, "notes-team", e.token, a, "succeeded", "ref:done")
	code, state = env.poll("notes-team", e.token, sid, map[string]any{})
	if code != 200 || state["work_available"] != true {
		t.Fatalf("matching Provider has a free seat: HTTP %d, %v", code, state)
	}
}

func TestPostgresManagerPoolShrinkOverSession(t *testing.T) {
	e := newManagerEnv(t)
	e.agent("claude-only", managerClaude)
	var running []assignment
	for i := range 4 {
		e.submit("claude-only", fmt.Sprint("t", i))
		if i < 3 {
			running = append(running, e.claimSlot(200, fmt.Sprint("c", i), "claude", i))
		}
	}
	env := nodeSessionEnv{f: e.f}
	sid := env.open("notes-team", e.token).SessionID
	leases := []leaseReference{}
	for _, a := range running {
		leases = append(leases, leaseReference{a.AttemptID, a.LeaseVersion})
	}
	// The lease mismatch makes this poll answer at once.
	code, state := env.poll("notes-team", e.token, sid, map[string]any{"worker_pools": e.fx.HeartbeatPools.After, "leases": leases[:1]})
	if code != 200 || len(state["assignments"].([]any)) != 3 {
		t.Fatalf("running attempts must continue: %d %v", code, state["assignments"])
	}
	if p := e.node().WorkerPools; p[0].Capacity != 1 || p[0].Busy != 3 {
		t.Fatalf("pools after session heartbeat: %+v", p)
	}
	e.claimSlot(409, "over-0", "claude", 0)
	e.f.finish(200, "notes-team", e.token, running[0], "succeeded", "ref:0")
	e.f.finish(200, "notes-team", e.token, running[1], "succeeded", "ref:1")
	e.claimSlot(409, "over-1", "claude", 0) // slot 0 is free but the pool is still full
	e.f.finish(200, "notes-team", e.token, running[2], "succeeded", "ref:2")
	e.claimSlot(200, "after", "claude", 0)
}

func TestPostgresManagerPlacement(t *testing.T) {
	for _, c := range readPoolFixture(t).Placement {
		t.Run(c.Name, func(t *testing.T) {
			e := newManagerEnv(t)
			for i, task := range c.Tasks {
				agent := fmt.Sprint("agent-", i)
				e.agent(agent, task.ModelID)
				e.submit(agent, task.ID)
			}
			byPool := map[string]int{"claude": 0, "codex": 0}
			running := 0
			for _, pool := range []struct {
				id       string
				capacity int
			}{{"claude", 3}, {"codex", 2}} {
				for slot := range pool.capacity {
					got, err := e.f.exchange("POST", managerNode+"/claim", e.token, "",
						map[string]any{"request_id": fmt.Sprint(pool.id, "-", slot), "worker_pool": pool.id, "worker_slot": slot})
					if err != nil || got.code != 200 && got.code != 204 {
						t.Fatalf("claim %s %d: %v %d", pool.id, slot, err, got.code)
					}
					if got.code == 200 {
						byPool[pool.id]++
						running++
					}
				}
			}
			if running != c.Expected.Running || len(c.Tasks)-running != c.Expected.Queued ||
				byPool["claude"] != c.Expected.ByPool["claude"] || byPool["codex"] != c.Expected.ByPool["codex"] {
				t.Fatalf("placement %d %v", running, byPool)
			}
		})
	}
}

func TestPostgresExternalWorkerPoolAndAgentModels(t *testing.T) {
	e := newManagerEnv(t)
	f := e.f
	e.agent("claude-only", managerClaude)
	issued := unpack[struct {
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": "solo", "name": "Solo", "kind": "worker", "mode": "self_managed", "model_route": routeExternal,
		"pool_id": "default", "capacity": 1, "projects": []NodeProject{{WorkspaceID: managerWorkspace, ProjectID: managerProject}},
	}))
	register := map[string]any{"kind": "worker", "model_route": routeExternal, "capabilities": []string{"notes.summarize"}}
	hb := f.want(200, "POST", "/nodes/solo/register", issued.Token, "", register)
	if strings.Contains(string(hb.body), "worker_pools") {
		t.Fatal("an undeclared external worker reported a pool")
	}
	e.submit("claude-only", "one")
	f.claim(204, "solo", issued.Token, "undeclared-pool")
	register["agent_resource_capabilities"] = resourceCapabilities(agentresources.MaxResolveBytes)
	register["worker_pools"] = []workerPool{{PoolID: "main", ProviderID: managerProvider, Model: managerClaude, Capacity: 1}}
	f.want(200, "POST", "/nodes/solo/register", issued.Token, "", register)
	a := f.claimLoaded("solo", issued.Token, "declared")
	if a.WorkerPool == nil || *a.WorkerPool != "main" || *a.WorkerSlot != 0 {
		t.Fatalf("capacity-one claim: %+v", a)
	}
	f.claim(204, "solo", issued.Token, "full")

}

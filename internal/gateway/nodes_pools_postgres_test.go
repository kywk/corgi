package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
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
			ID     string   `json:"task_id"`
			Models []string `json:"external_models"`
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
	return out
}

type managerEnv struct {
	f     fixture
	fx    poolFixture
	key   string
	token string
}

const managerNode = "/nodes/notes-team"

// newManagerEnv creates the fixture's Project and registered five-slot manager.
func newManagerEnv(t *testing.T, f fixture) managerEnv {
	t.Helper()
	policy := basicPolicy("notes-ws")
	policy.Capabilities, policy.ResourcePools, policy.MaxConcurrency = []string{"notes.summarize"}, []string{"default"}, 10
	f.project("notes-project", policy, policy)
	e := managerEnv{f: f, fx: readPoolFixture(t), key: f.key("notes-project", RoleProject, "notes-ws").Token}
	e.token = unpack[struct {
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", e.fx.AdminNode.Request)).Token
	f.want(200, "POST", managerNode+"/register", e.token, "", e.fx.Register.Request)
	return e
}

func (e managerEnv) agent(id string, models []string) {
	e.f.t.Helper()
	e.f.want(201, "POST", "/admin/company-agents", testAdmin, "", map[string]any{
		"id": id, "name": id, "enabled": true, "capability": "notes.summarize", "model_route": routeExternal,
		"pricing": map[string]any{"kind": "free"}, "external_models": models,
	})
	e.f.assignAgent("notes-project", "notes-ws", id)
}

func (e managerEnv) submit(agent, key string) string {
	e.f.t.Helper()
	return e.f.submit(e.key, submitTask{WorkspaceID: "notes-ws", AgentID: agent, Input: json.RawMessage(`{"x":1}`), IdempotencyKey: key})
}

func (e managerEnv) claimSlot(code int, id, pool string, slot int) assignment {
	e.f.t.Helper()
	response := e.f.want(code, "POST", managerNode+"/claim", e.token, "",
		map[string]any{"request_id": id, "worker_pool": pool, "worker_slot": slot})
	if code != 200 {
		return assignment{}
	}
	return unpack[map[string]assignment](e.f.t, response)["assignment"]
}

func (e managerEnv) node() Node {
	e.f.t.Helper()
	nodes := unpack[map[string][]Node](e.f.t, e.f.want(200, "GET", "/admin/nodes", testAdmin, "", nil))["nodes"]
	return nodes[slices.IndexFunc(nodes, func(n Node) bool { return n.ID == "notes-team" })]
}

func TestPostgresManagerDeclarations(t *testing.T) {
	e := newManagerEnv(t, postgresFixture(t))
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
		checkFault(t, f.want(400, "POST", managerNode+"/heartbeat", e.token, "", map[string]any{"worker_pools": c.Pools}), "invalid_request")
	}
	checkFault(t, f.want(400, "POST", managerNode+"/register", e.token, "", register(tooMany)), "invalid_request")
	if n := e.node(); len(n.WorkerPools) != 2 || n.WorkerPools[0].HostType != "claude_code" || n.AvailableSlots != 5 {
		t.Fatalf("rejected declarations changed the pools: %+v", n.WorkerPools)
	}
	// Omitting the field keeps the declaration on heartbeat and resets it on register.
	hb := unpack[nodeHeartbeat](t, f.want(200, "POST", managerNode+"/heartbeat", e.token, "", map[string]any{}))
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

	managed := f.node("plain", "managed", "notes-project")
	checkFault(t, f.want(400, "POST", "/nodes/plain/register", managed, "", map[string]any{
		"worker_pools": []workerPool{{PoolID: "p", Capacity: 1}}}), "invalid_request")
	f.want(200, "POST", "/nodes/plain/register", managed, "", map[string]any{})
	checkFault(t, f.want(400, "POST", "/nodes/plain/claim", managed, "", map[string]any{
		"request_id": "r", "worker_pool": "default", "worker_slot": 0}), "invalid_request")
}

func TestPostgresManagerPoolClaims(t *testing.T) {
	e := newManagerEnv(t, postgresFixture(t))
	f := e.f
	e.agent("any", nil)
	e.agent("codex-only", []string{"gpt-6.2-sol"})

	first := e.submit("any", "t1")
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

	hb := unpack[nodeHeartbeat](t, f.want(200, "POST", managerNode+"/heartbeat", e.token, "", map[string]any{}))
	if !slices.Equal(hb.Agent.WorkerPools, []AgentWorkerPool{{"claude", "claude-opus-5-5", 3, 1}, {"codex", "gpt-6.2-sol", 2, 2}}) ||
		len(hb.Assignments) != 3 || hb.Assignments[0].WorkerPool == nil {
		t.Fatalf("heartbeat state: %+v", hb)
	}

	// Task detail and diagnostics show the pool and worker; consumer views do not.
	for _, path := range []string{"/admin/tasks/" + first, "/admin/tasks/" + first + "/diagnostics"} {
		body := string(f.want(200, "GET", path, testAdmin, "", nil).body)
		for _, field := range []string{`"worker_pool":"claude"`, `"worker_slot":0`, `"worker_model":"claude-opus-5-5"`} {
			if !strings.Contains(body, field) {
				t.Fatalf("%s is missing %s", path, field)
			}
		}
	}
	if body := string(f.want(200, "GET", "/tasks/"+first, e.key, "alice", nil).body); strings.Contains(body, "worker_pool") {
		t.Fatal("consumer task view exposes the worker pool")
	}

	// Queue reasons follow the accepting pools, not the node total.
	e.agent("nobody", []string{"unknown-model"})
	for agent, reason := range map[string]string{"codex-only": reasonCapacity, "nobody": reasonNoNode} {
		id := e.submit(agent, "queued-"+agent)
		if got := f.task(e.key, id); got.Status != "queued" || got.ReasonCode != reason {
			t.Fatalf("%s: status %s reason %s", agent, got.Status, got.ReasonCode)
		}
		listed := string(f.want(200, "GET", "/admin/tasks/"+id, testAdmin, "", nil).body)
		if !strings.Contains(listed, `"reason_code":"`+reason+`"`) {
			t.Fatalf("admin reason for %s: %s", agent, reason)
		}
	}
}

func TestPostgresManagerPoolShrinkOverSession(t *testing.T) {
	e := newManagerEnv(t, postgresFixture(t))
	e.agent("any", nil)
	var running []assignment
	for i := range 4 {
		e.submit("any", fmt.Sprint("t", i))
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
			e := newManagerEnv(t, postgresFixture(t))
			for i, task := range c.Tasks {
				agent := fmt.Sprint("agent-", i)
				e.agent(agent, task.Models)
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
	e := newManagerEnv(t, postgresFixture(t))
	f := e.f
	e.agent("claude-only", []string{"claude-opus-5-5"})
	issued := unpack[struct {
		Token string `json:"token"`
	}](t, f.want(201, "POST", "/admin/nodes", testAdmin, "", map[string]any{
		"id": "solo", "name": "Solo", "kind": "worker", "mode": "self_managed", "model_route": routeExternal,
		"pool_id": "default", "capacity": 1, "project_ids": []string{"notes-project"}, "workspace_ids": []string{"notes-ws"},
	}))
	register := map[string]any{"kind": "worker", "model_route": routeExternal, "capabilities": []string{"notes.summarize"}}
	hb := f.want(200, "POST", "/nodes/solo/register", issued.Token, "", register)
	if strings.Contains(string(hb.body), "worker_pools") {
		t.Fatal("an undeclared external worker must keep the old response")
	}
	e.submit("claude-only", "one")
	f.claim(204, "solo", issued.Token, "unrestricted-only")
	register["worker_pools"] = []workerPool{{PoolID: "main", Model: "claude-opus-5-5", Capacity: 1}}
	f.want(200, "POST", "/nodes/solo/register", issued.Token, "", register)
	a := f.claim(200, "solo", issued.Token, "declared")
	if a.WorkerPool == nil || *a.WorkerPool != "main" || *a.WorkerSlot != 0 {
		t.Fatalf("capacity-one claim: %+v", a)
	}
	f.claim(204, "solo", issued.Token, "full")

	// external_models: validation, update semantics, and the release record.
	path := "/admin/company-agents/claude-only"
	checkFault(t, f.want(400, "POST", "/admin/company-agents", testAdmin, "", map[string]any{
		"id": "bad", "name": "bad", "enabled": true, "capability": "notes.summarize", "model_route": routeNone,
		"pricing": map[string]any{"kind": "free"}, "external_models": []string{"m"},
	}), "invalid_request")
	many := make([]string, 17)
	for i := range many {
		many[i] = fmt.Sprint("m", i)
	}
	checkFault(t, f.want(400, "PATCH", path, testAdmin, "", map[string]any{"external_models": many}), "invalid_request")
	kept := unpack[CompanyAgent](t, f.want(200, "PATCH", path, testAdmin, "", map[string]any{"name": "renamed"}))
	if !slices.Equal(kept.ExternalModels, []string{"claude-opus-5-5"}) {
		t.Fatalf("PATCH without the field: %v", kept.ExternalModels)
	}
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var recorded string
	if err := db.QueryRow(`SELECT settings->>'external_models' FROM gateway_release_revisions
		WHERE project_id='' AND agent_id='claude-only' ORDER BY revision DESC LIMIT 1`).Scan(&recorded); err != nil ||
		recorded != `["claude-opus-5-5"]` {
		t.Fatalf("release revision: %q %v", recorded, err)
	}
	cleared := unpack[CompanyAgent](t, f.want(200, "PATCH", path, testAdmin, "", map[string]any{"external_models": []string{}}))
	if cleared.ExternalModels != nil {
		t.Fatalf("clear: %v", cleared.ExternalModels)
	}
	f.want(200, "PATCH", path, testAdmin, "", map[string]any{"external_models": []string{"x"}})
	f.want(200, "PATCH", path, testAdmin, "", map[string]any{"model_route": routeNone})
}

func TestPostgresWorkerPoolMetricsAndMigration(t *testing.T) {
	f := newPostgresFixture(t)
	g, err := OpenWithMetrics(context.Background(), f.config, AdminConfig{})
	if err != nil {
		t.Fatal(err)
	}
	defer g.Close()
	server := httptest.NewServer(g.Handler())
	defer server.Close()
	f.base = server.URL
	e := newManagerEnv(t, f)
	e.agent("any", nil)
	e.submit("any", "one")
	e.claimSlot(200, "one", "codex", 1)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	recorder := httptest.NewRecorder()
	g.MetricsHandler().ServeHTTP(recorder, httptest.NewRequestWithContext(ctx, "GET", "/metrics", nil))
	for _, line := range []string{
		`gateway_worker_pool_slots{node_id="notes-team",pool_id="claude",state="capacity"} 3`,
		`gateway_worker_pool_slots{node_id="notes-team",pool_id="codex",state="busy"} 1`,
	} {
		if !strings.Contains(recorder.Body.String(), line) {
			t.Fatalf("metrics lack %s", line)
		}
	}
	body, err := migrations.ReadFile("migrations/036.sql")
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("postgres", f.config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.ExecContext(ctx, string(body)); err != nil {
		t.Fatalf("036 must be repeatable: %v", err)
	}
}

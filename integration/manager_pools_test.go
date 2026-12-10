package integration

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"testing"
	"time"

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
	cfg := governanceTestConfig(t)
	h := openHarness(t, cfg, "", nil, fixtureResourceHost(scope, nodeID, "external"))
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ref := fixture.CompanyAgent
	h.createWorkspace(t, scope.workspace)
	p := h.createProject(t, scope.workspace, scope.id, "default", []string{ref.Model}, nil)
	var provider *runtime.ProviderSession
	var providerCapacity int
	for _, pool := range pools {
		if pool.ProviderID != ref.Provider {
			h.externalProvider(t, p.workspace, pool.ProviderID, pool.Model)
			continue
		}
		providerPath := providersPath + "/" + pool.ProviderID
		h.admin.want(t, 200, "PUT", providerPath, object{
			"kind": "mcp_manager", "name": pool.ProviderID, "connection_mode": "outbound", "enabled": true, "expected_version": 0,
		})
		issued := readJSON[struct{ Token string }](t, h.admin.want(t, 201, "POST", providerPath+"/credentials", nil))
		provider, err = runtime.NewProviderSession(runtime.ProviderSessionConfig{
			GatewayURL: h.admin.base, ProviderID: pool.ProviderID, Credential: issued.Token, StateDir: t.TempDir(),
			Models: []string{pool.Model}, MaxWorkers: pool.Capacity, BusyWorkers: func() int { return 0 }, HTTPClient: h.admin.client,
		})
		if err != nil {
			t.Fatal(err)
		}
		providerCapacity = pool.Capacity
		h.grantProvider(t, p.workspace, pool.ProviderID)
	}
	if provider == nil {
		t.Fatal("fixture is missing the Agent's Provider")
	}
	startProvider := func() func() {
		ctx, stop := context.WithCancel(context.Background())
		done := make(chan struct{})
		var runErr error
		go func() {
			runErr = provider.Run(ctx)
			close(done)
		}()
		stopProvider := func() {
			stop()
			select {
			case <-done:
				if runErr != nil {
					t.Error(runErr)
				}
			case <-time.After(retriesFor):
				t.Error("Provider session did not stop")
			}
		}
		t.Cleanup(stopProvider)
		eventually(t, "outbound Provider with group capacity", func() bool {
			result := readJSON[struct {
				Providers []struct {
					ID              string `json:"id"`
					ConnectionState string `json:"connection_state"`
					MaxWorkers      int    `json:"max_workers"`
				}
			}](t, h.admin.want(t, 200, "GET", providersPath, nil))
			for _, item := range result.Providers {
				if item.ID == ref.Provider {
					return item.ConnectionState == "connected" && item.MaxWorkers == providerCapacity
				}
			}
			return false
		})
		return stopProvider
	}
	stopProvider := startProvider()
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
	claim := func(taskID, pool string, slot int) object {
		return object{"request_id": taskID + "-" + pool, "task_id": taskID, "worker_pool": pool, "worker_slot": slot}
	}
	node.want(t, 204, "POST", path+"/claim", claim(id, "claude", 0))
	claimed := node.want(t, 200, "POST", path+"/claim", claim(id, "codex", 0))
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
	if manifest := result.PolicyResources; manifest != nil {
		node.want(t, 200, "POST", path+"/attempts/"+result.AttemptID+"/agent-resources/loaded", object{
			"lease_version": result.LeaseVersion, "event_id": "fixture-loaded", "status": "loaded",
			"manifest_sha256": manifest.ManifestSHA256, "policy_snapshot_digest": manifest.PolicySnapshotDigest,
		})
	}
	finishFixtureTask(t, node, nodeID, result, "succeeded")

	queued := p.submit(t, "pool-before-expiry", agent)
	stopProvider()
	// Advance the stopped Provider fixture past its 60s window without delaying the suite.
	updated, err := db.Exec(`UPDATE gateway_providers SET last_seen_at=last_seen_at-interval '61 seconds',
		available_until=available_until-interval '61 seconds'
		WHERE id=$1 AND available_until=last_seen_at+interval '60 seconds'`, ref.Provider)
	if err != nil {
		t.Fatal(err)
	}
	if n, err := updated.RowsAffected(); err != nil || n != 1 {
		t.Fatalf("Provider did not have a 60-second availability window (%v, rows %d)", err, n)
	}
	// Keep the node online while only its Provider is unavailable.
	node.want(t, 200, "POST", path+"/register", fixture.Register.Request)
	node.want(t, 204, "POST", path+"/claim", claim(queued, "codex", 1))
	wantError(t, p.consumer, 403, "policy_denied", "POST", "/v1/tasks", taskRequest("pool-offline", agent))

	startProvider()
	id = p.submit(t, "pool-restored", agent)
	node.want(t, 200, "POST", path+"/claim", claim(id, "codex", 1))
}

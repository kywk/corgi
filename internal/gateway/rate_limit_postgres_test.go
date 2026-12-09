package gateway

import (
	"net/http"
	"sync"
	"testing"
)

const trafficProjectPath = "/admin/projects/alpha"

func TestPostgresKeyLimitsAndMigration056(t *testing.T) {
	fixture, app, _ := keyGovernanceGateway(t)
	key := fixture.key("alpha", RoleProject, "qa")
	path := trafficProjectPath + "/keys/" + key.Key.ID
	if key.Key.RateLimitRPS != 0 || key.Key.MaxConcurrency != 0 {
		t.Fatal("a new Key should have unlimited traffic")
	}
	fixture.want(200, "GET", "/agents?workspace_id=qa", key.Token, "alice", nil)
	fixture.want(200, "GET", "/agents?workspace_id=qa", key.Token, "alice", nil)

	project := unpack[Project](t, fixture.want(200, "GET", trafficProjectPath, testAdmin, "", nil))
	if projectRateLimit(project.Limits) != 0 {
		t.Fatal("Project traffic ceiling should default to unlimited")
	}
	updateCeiling := func(actor string, status int, value *int64) {
		t.Helper()
		limits := project.Limits
		limits.RateLimitRPS = value
		result := governanceRequest(t, app, status, actor, http.MethodPut, "/v1"+trafficProjectPath+"/policy", map[string]any{
			"expected_version": project.PolicyVersion, "policy": project.Policy, "limits": limits,
		})
		if status == http.StatusOK {
			project = governanceResult[Project](t, result)
		}
	}
	var negative, ceiling int64 = -1, 4
	updateCeiling("project", 403, &ceiling)
	updateCeiling("platform", 400, &negative)
	updateCeiling("platform", 200, &ceiling)
	updateCeiling("platform", 200, nil)
	if projectRateLimit(project.Limits) != ceiling {
		t.Fatal("legacy Project policy update erased the traffic ceiling")
	}

	for _, patch := range []map[string]any{
		{"rate_limit_rps": ceiling + 1},
		{"max_concurrency": project.Limits.MaxConcurrency + 1},
		{"rate_limit_rps": -1},
		{"rate_limit_rps": nil},
		{"max_concurrency": 1.5},
	} {
		checkFault(t, fixture.want(400, "PATCH", path, testAdmin, "", patch), "invalid_request")
	}
	governanceRequest(t, app, 404, "other", http.MethodPatch, "/v1"+path, map[string]int{"rate_limit_rps": 1})
	saved := unpack[ProjectKey](t, fixture.want(200, "PATCH", path, testAdmin, "", map[string]int{
		"rate_limit_rps": 2, "max_concurrency": 1,
	}))
	if saved.RateLimitRPS != 2 || saved.MaxConcurrency != 1 {
		t.Fatal("Key PATCH did not return both limits")
	}
	saved = unpack[ProjectKey](t, fixture.want(200, "PATCH", path, testAdmin, "", map[string]string{"description": "Traffic fixture"}))
	if saved.RateLimitRPS != 2 || saved.MaxConcurrency != 1 {
		t.Fatal("metadata-only PATCH changed traffic limits")
	}

	// Reapply the SQL directly to exercise DDL idempotence, including rows
	// explicitly configured since the first migration.
	migration, err := migrations.ReadFile("migrations/056.sql")
	if err != nil {
		t.Fatal("read migration 056")
	}
	for range 2 {
		if _, err := app.db.Exec(string(migration)); err != nil {
			t.Fatalf("reapply migration 056: %v", err)
		}
	}
	wanted := fixture.key("alpha", RoleProject, "qa")
	keys := unpack[struct{ Keys []ProjectKey }](t, fixture.want(200, "GET", trafficProjectPath+"/keys", testAdmin, "", nil))
	wantByID := map[string][2]int64{key.Key.ID: {2, 1}, wanted.Key.ID: {0, 0}}
	for _, item := range keys.Keys {
		if want, ok := wantByID[item.ID]; !ok || want != [2]int64{item.RateLimitRPS, item.MaxConcurrency} {
			t.Fatal("migration rerun changed configured or default Key limits")
		}
		delete(wantByID, item.ID)
	}
	if len(wantByID) != 0 {
		t.Fatal("migration rerun lost Keys")
	}
	saved = unpack[ProjectKey](t, fixture.want(200, "PATCH", path, testAdmin, "", map[string]int{
		"rate_limit_rps": 0, "max_concurrency": 0,
	}))
	if saved.RateLimitRPS != 0 || saved.MaxConcurrency != 0 {
		t.Fatal("explicit zero did not clear the Key limits")
	}
}

func TestPostgresKeyConcurrencyAcrossGatewayInstances(t *testing.T) {
	f := postgresFixture(t)
	peer := f
	peer.base = peer.start()
	policy := basicPolicy("qa")
	policy.MaxConcurrency = 3
	f.project("alpha", policy, policy)
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", testAgent)
	nodeOne := f.node("claim-one", "self_managed", "alpha")
	nodeTwo := f.node("claim-two", "self_managed", "alpha")

	old := f.key("alpha", RoleProject, "qa")
	path := trafficProjectPath + "/keys/" + old.Key.ID
	f.backfillKeyForRotation(path)
	f.want(200, "PATCH", path, testAdmin, "", map[string]int{"max_concurrency": 1})
	next := unpack[issuedKey](t, f.want(201, "POST", path+"/rotate", testAdmin, "", nil))
	if next.Key.LineageID != old.Key.LineageID || next.Key.MaxConcurrency != 1 {
		t.Fatal("rotation did not inherit the lineage and concurrency limit")
	}

	oldTask := f.submit(old.Token, taskInput("before-rotation"))
	newTask := peer.submit(next.Token, taskInput("after-rotation"))
	type claim struct {
		response wireResponse
		err      error
	}
	claims := make([]claim, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		claims[0].response, claims[0].err = f.exchange("POST", "/nodes/claim-one/claim", nodeOne, "", map[string]string{"request_id": "claim-alpha", "task_id": oldTask})
	}()
	go func() {
		defer wg.Done()
		claims[1].response, claims[1].err = peer.exchange("POST", "/nodes/claim-two/claim", nodeTwo, "", map[string]string{"request_id": "claim-beta", "task_id": newTask})
	}()
	wg.Wait()
	if claims[0].err != nil || claims[1].err != nil {
		t.Fatal("could not claim through both Gateways")
	}
	running, blocked, runningNode, runningCredential := claims[0].response, claims[1].response, "claim-one", nodeOne
	waitingID := newTask
	if running.code == http.StatusNoContent {
		running, blocked, runningNode, runningCredential = blocked, running, "claim-two", nodeTwo
		waitingID = oldTask
	}
	if running.code != http.StatusOK || blocked.code != http.StatusNoContent {
		t.Fatalf("concurrent claim statuses %d and %d, expected one lease", claims[0].response.code, claims[1].response.code)
	}
	if waiting := peer.task(next.Token, waitingID); waiting.Status != "queued" || waiting.ReasonCode != reasonKeyConcurrency {
		t.Fatal("queued task did not report the Key concurrency reason")
	}

	unlimited := f.key("alpha", RoleProject, "qa")
	otherTask := f.submit(unlimited.Token, taskInput("unlimited-lineage"))
	availableNode, availableCredential := "claim-two", nodeTwo
	if runningNode == availableNode {
		availableNode, availableCredential = "claim-one", nodeOne
	}
	if got := peer.claim(200, availableNode, availableCredential, "other-lineage"); got.TaskID != otherTask {
		t.Fatal("exhausted lineage blocked another lineage")
	}
	assigned := unpack[map[string]assignment](t, running)["assignment"]
	f.finish(200, runningNode, runningCredential, assigned, "failed", "")
	if got := peer.claim(200, runningNode, runningCredential, "lineage-retry"); got.TaskID != waitingID {
		t.Fatal("reclaiming the attempt did not release the lineage's quota")
	}
}

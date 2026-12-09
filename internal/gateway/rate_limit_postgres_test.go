package gateway

import (
	"net/http"
	"sync"
	"testing"
	"time"
)

const trafficProjectPath = "/admin/workspaces/alpha/projects/qa"

func TestPostgresKeyConcurrencyAcrossGatewayInstances(t *testing.T) {
	f, app := startConsumerLineageFixture(newPostgresFixture(t), AdminConfig{Identity: testAdminIdentity}, time.Now)
	peer := f
	peer.base = peer.start()
	policy := basicPolicy()
	policy.MaxConcurrency = 3
	f.project("alpha", policy, policy, "qa")
	otherPolicy := basicPolicy()
	f.project("beta", otherPolicy, otherPolicy, "qa")
	f.addAgent(testAgent, "work", routeNone, 0)
	seedGovernanceAgent(t, app.db, "alpha", "qa", testAgent)
	seedGovernanceAgent(t, app.db, "beta", "qa", testAgent)
	nodeOne := f.node("claim-one", "self_managed", "alpha")
	nodeTwo := f.node("claim-two", "self_managed", "alpha")

	old := f.scopeKey("alpha", "qa")
	path := trafficProjectPath + "/keys/" + old.Key.ID
	f.want(200, "PATCH", path, testAdmin, "", map[string]int{"max_concurrency": 1})
	next := unpack[issuedKey](t, f.want(201, "POST", path+"/rotate", testAdmin, "", nil))
	if next.Key.LineageID != old.Key.LineageID || next.Key.MaxConcurrency != 1 {
		t.Fatal("rotation did not inherit the lineage and concurrency limit")
	}

	oldTask := seedGovernedTask(t, app, old.Key, governedTask("before-rotation"), nil)
	newTask := seedGovernedTask(t, app, next.Key, governedTask("after-rotation"), nil)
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

	beta := f.scopeKey("beta", "qa")
	betaInput := governedTask("same-project-id-other-workspace")
	betaInput.WorkspaceID = "beta"
	betaTask := seedGovernedTask(t, app, beta.Key, betaInput, nil)
	betaWorker := f.node("claim-beta-workspace", "self_managed", "beta")
	if got := peer.claim(200, "claim-beta-workspace", betaWorker, "other-workspace"); got.TaskID != betaTask {
		t.Fatal("capacity from a same-named Project in another Workspace blocked the claim")
	}

	unlimited := f.scopeKey("alpha", "qa")
	otherTask := seedGovernedTask(t, app, unlimited.Key, governedTask("unlimited-lineage"), nil)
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

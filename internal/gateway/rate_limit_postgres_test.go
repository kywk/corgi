package gateway

import (
	"net/http"
	"sync"
	"testing"
)

const trafficProjectPath = "/admin/projects/alpha"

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

package gateway

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

func TestPostgresKeyConcurrencyAcrossGatewayInstances(t *testing.T) {
	f, app := startConsumerLineageFixture(newPostgresFixture(t), AdminConfig{Identity: testAdminIdentity}, time.Now)
	peer := f
	peer.base = peer.start()
	policy := basicPolicy()
	policy.MaxConcurrency = 3
	f.project("alpha", policy, policy, "qa")
	otherPolicy := basicPolicy()
	f.project("beta", otherPolicy, otherPolicy, "qa")
	nodeOne := f.node("claim-one", "self_managed", "alpha")
	nodeTwo := f.node("claim-two", "self_managed", "alpha")

	old := f.scopeKey("alpha", "qa")
	path := "/admin/workspaces/alpha/api-keys/" + old.Key.LineageID
	f.want(200, "PATCH", path, testAdmin, "", map[string]any{"maxConcurrency": 1, "revision": old.Key.Revision})
	next := unpack[issuedKey](t, f.want(201, "POST", path+"/rotate", testAdmin, "", map[string]any{"revision": old.Key.Revision + 1}))
	if next.Key.LineageID != old.Key.LineageID || next.Key.MaxConcurrency != 1 {
		t.Fatal("rotation did not inherit the lineage and concurrency limit")
	}

	oldTask := seedGovernedTask(t, app, old, "before-rotation")
	newTask := seedGovernedTask(t, app, next, "after-rotation")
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
	if waiting := peer.adminTask(waitingID); waiting.Status != "queued" || waiting.ReasonCode != reasonKeyConcurrency {
		t.Fatal("queued task did not report the Key concurrency reason")
	}

	beta := f.scopeKey("beta", "qa")
	betaTask := seedGovernedTask(t, app, beta, "same-project-id-other-workspace")
	betaWorker := f.node("claim-beta-workspace", "self_managed", "beta")
	if got := peer.claim(200, "claim-beta-workspace", betaWorker, "other-workspace"); got.TaskID != betaTask {
		t.Fatal("capacity from a same-named Project in another Workspace blocked the claim")
	}

	unlimited := f.scopeKey("alpha", "qa")
	otherTask := seedGovernedTask(t, app, unlimited, "unlimited-lineage")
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

func TestPA12LineageRate(t *testing.T) {
	g := keyFixture(t)
	now := time.Now()
	g.clock = func() time.Time { return now }
	path, old := issuePA12(t, g)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"maxConcurrency":6}`, 400)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":1,"rateLimitRps":1,"maxConcurrency":2}`, 200)
	next := keyCall(t, g, "alice", "POST", path+"/rotate", `{"revision":2}`, 201)["token"].(string)
	g.route("GET /v1/projects/{project}/agents", gateConsumer, "", func(*operation) (reply, error) { return respond(200, nil), nil })
	for i, token := range []string{old, next} {
		r := httptest.NewRequest("GET", "/v1/projects/"+[]string{"alpha", "beta"}[i]+"/agents", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		g.ServeHTTP(w, r)
		if i == 0 && w.Code != 200 || i == 1 && (w.Code != 429 || w.Header().Get("Retry-After") == "") {
			t.Fatal("rate result", w.Code)
		}
	}
}

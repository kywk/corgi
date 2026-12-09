package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"os"
	"sync/atomic"
	"testing"
	"time"
)

func startConsumerLineageFixture(f fixture, admin AdminConfig, clock func() time.Time) (fixture, *Gateway) {
	f.t.Helper()
	app, err := open(context.Background(), f.config, admin, false, clock)
	if err != nil {
		f.t.Fatalf("open lineage fixture: %v", err)
	}
	app.workbenchDispatch = consumerFixturePublication{
		{WorkspaceID: "alpha", ProjectID: "qa"}: {consumerFixtureSnapshot(testAgent, "work", 1)},
	}
	server := httptest.NewServer(app.Handler())
	f.t.Cleanup(func() {
		server.Close()
		app.Close()
	})
	f.base = server.URL
	return f, app
}

func lineageFixture(t *testing.T) (fixture, *Gateway, *atomic.Int64, time.Time) {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.LeaseTTL = 10 * time.Minute
	f.config.A2A = &A2AConfig{PublicURL: "https://agent.example.test/a2a", WorkspaceID: "alpha", ProjectID: "qa",
		AgentID: testAgent, Description: "Consumer lineage fixture"}
	start := time.Now().UTC().Truncate(time.Second)
	clock := new(atomic.Int64)
	clock.Store(start.Unix())
	f, app := startConsumerLineageFixture(f, AdminConfig{}, func() time.Time { return time.Unix(clock.Load(), 0) })
	p := basicPolicy()
	f.project("alpha", p, p, "qa", "ops")
	f.seedGovernanceAgent(app.db, "alpha")
	return f, app, clock, start
}

func (f fixture) seedGovernanceAgent(db *sql.DB, workspaces ...string) {
	f.t.Helper()
	ref := ProviderModelRef{ProviderID: testProvider, ModelID: testModel}
	for _, workspace := range workspaces {
		seedConsumerModel(f.t, db, workspace, ref)
	}
	f.addAgent(testAgent, "work", routeGateway, 1)
	for _, workspace := range workspaces {
		seedConsumerAgent(f.t, db, Scope{WorkspaceID: workspace, ProjectID: "qa"}, testAgent)
	}
}

func governedTask(key string) WorkbenchTaskSubmission {
	return taskInput(key)
}

// Seed a task for Key lifecycle assertions that do not exercise Agent admission.
func seedGovernedTask(t *testing.T, app *Gateway, key ProjectKey, body WorkbenchTaskSubmission, a2aContext *string) string {
	t.Helper()
	ctx := context.Background()
	tx, now, err := app.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: app}
	op.actor.UserID, op.actor.keyID, op.actor.keyLineageID = "alice", key.ID, key.LineageID
	p, err := op.project(key.WorkspaceID, key.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := randomID("task-")
	if err != nil {
		t.Fatal(err)
	}
	scope := Scope{WorkspaceID: p.WorkspaceID, ProjectID: p.ID}
	if _, err := op.exec(`INSERT INTO gateway_tasks
		(id,workspace_id,project_id,user_id,key_id,key_lineage_id,capability,tools,model_id,model_requests,
		 input,background,policy_version,status,idempotency_key,request_hash,a2a_context_id,created_at,updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,'work','{}','',0,$7,$8,$9,'queued',$10,$11,$12,$13,$13)`,
		id, scope.WorkspaceID, scope.ProjectID, op.actor.UserID, key.ID, key.LineageID,
		[]byte(body.Input), p.Background, p.PolicyVersion, body.IdempotencyKey, taskSubmissionHash(scope, op.actor, body, a2aContext), a2aContext, now); err != nil {
		t.Fatal(err)
	}
	if err := op.commit(); err != nil {
		t.Fatal(err)
	}
	return id
}

type lineageFixtureFailure struct {
	Status int
	Error  apiError
}

func governanceLineageFixture(t *testing.T) map[string]lineageFixtureFailure {
	t.Helper()
	data, err := os.ReadFile("../../contracts/fixtures/consumer-governance/http.json")
	if err != nil {
		t.Fatal(err)
	}
	var frozen struct {
		Errors []struct {
			Case string
			lineageFixtureFailure
		}
	}
	if err := json.Unmarshal(data, &frozen); err != nil {
		t.Fatal(err)
	}
	failures := make(map[string]lineageFixtureFailure)
	for _, example := range frozen.Errors {
		failures[example.Case] = example.lineageFixtureFailure
	}
	return failures
}

func TestPostgresConsumerLineageGA1(t *testing.T) {
	f, app, _, _ := lineageFixture(t)
	frozen := governanceLineageFixture(t)
	root := f.scopeKey("alpha", "qa")
	other := f.scopeKey("alpha", "qa")
	otherProject := f.scopeKey("alpha", "ops")
	if root.Key.LineageID != root.Key.ID || other.Key.LineageID != other.Key.ID {
		t.Fatal("newly issued keys must begin their own lineages")
	}
	rotate := "/admin/workspaces/alpha/projects/qa/keys/" + root.Key.ID + "/rotate"
	request := governedTask("shared-request")
	id := seedGovernedTask(t, app, root.Key, request, nil)
	worker := f.node("lineage-worker", "self_managed", "alpha")
	f.finish(200, "lineage-worker", worker, f.claim(200, "lineage-worker", worker, "first-attempt"), "succeeded", "result/first")
	reserve := map[string]any{"node_id": "lineage-worker", "idempotency_key": "first-lease"}
	lease := unpack[ResourceLease](t, f.want(201, "POST", "/resources/leases", root.Token, "alice", reserve))
	leasePath := "/resources/leases/" + lease.ID
	rotated := unpack[issuedKey](t, f.want(201, "POST", rotate, testAdmin, "", nil))
	if rotated.Key.ID == root.Key.ID || rotated.Key.LineageID != root.Key.LineageID {
		t.Fatal("rotation must use a new key ID in the original lineage")
	}
	if replay := f.submit(rotated.Token, request); replay != id {
		t.Fatalf("same-lineage retry returned %q, want %q", replay, id)
	}
	if ref := f.task(rotated.Token, id).ResultRef; ref != "result/first" {
		t.Fatalf("rotated key returned result reference %q", ref)
	}
	f.want(200, "GET", leasePath, rotated.Token, "alice", nil)
	f.want(401, "GET", leasePath, "", "", nil)
	f.want(200, "POST", leasePath+"/renew", rotated.Token, "alice", map[string]int{"lease_version": 1})
	f.want(201, "POST", "/resources/leases", rotated.Token, "alice", reserve)
	taskPath := "/tasks/" + id
	f.want(401, "GET", taskPath, "", "", nil)
	f.want(401, "POST", "/tasks", "", "", request)
	for _, scope := range []struct {
		name, key, user string
	}{
		{"same-user-other-lineage", other.Token, "alice"},
		{"other-user", rotated.Token, "bob"},
	} {
		expected := frozen[scope.name]
		got := f.want(expected.Status, "GET", taskPath, scope.key, scope.user, nil)
		if unpack[map[string]apiError](t, got)["error"] != expected.Error {
			t.Fatalf("task denial differs from frozen case %s", scope.name)
		}
		f.want(404, "GET", taskPath+"/result", scope.key, scope.user, nil)
		f.want(404, "POST", taskPath+"/cancel", scope.key, scope.user, nil)
		f.want(404, "POST", taskPath+"/resume", scope.key, scope.user,
			map[string]any{"input": map[string]string{"reply": "ready"}, "idempotency_key": "resume"})
		f.want(404, "GET", leasePath, scope.key, scope.user, nil)
		f.want(404, "POST", leasePath+"/renew", scope.key, scope.user, map[string]int{"lease_version": 1})
		f.want(404, "POST", leasePath+"/release", scope.key, scope.user, map[string]any{"lease_version": 1, "reclaimed": true})
	}
	f.want(404, "GET", taskPath, otherProject.Token, "alice", nil)
	otherID := seedGovernedTask(t, app, other.Key, request, nil)
	if otherID == id || f.submit(other.Token, request) != otherID {
		t.Fatal("different lineages must have independent task receipts")
	}
	f.want(202, "POST", "/tasks", rotated.Token, "bob", request)

	t.Run("A2A", func(t *testing.T) {
		f := f
		f.t = t
		contextID := "lineage-context"
		taskID := seedGovernedTask(t, app, root.Key, governedTask("lineage-message"), &contextID)
		get := map[string]string{"id": taskID}
		f.a2aResult(200, 0, rotated.Token, "alice", "GetTask", get)
		f.a2aResult(401, -32000, "", "", "GetTask", get)
		f.a2aResult(200, -32001, other.Token, "alice", "GetTask", get)
		f.a2aResult(200, -32001, other.Token, "alice", "CancelTask", get)
		resume := a2aTestMessage("lineage-resume", taskID, "", `[{"text":"fixture"}]`)
		f.a2aResult(200, -32001, other.Token, "alice", "SendMessage", resume)
		list := unpack[a2aListResponse](t, f.a2aResult(200, 0, other.Token, "alice", "ListTasks", map[string]string{"contextId": contextID}))
		if list.TotalSize != 0 || len(list.Tasks) != 0 {
			t.Fatal("A2A listed a task in another lineage")
		}
	})

	f.want(200, "POST", leasePath+"/release", rotated.Token, "alice", map[string]any{"lease_version": 1, "reclaimed": true})

	keys := unpack[map[string][]ProjectKey](t, f.want(200, "GET", "/admin/workspaces/alpha/projects/qa/keys", testAdmin, "", nil))["keys"]
	for _, key := range keys {
		if key.ID == rotated.Key.ID {
			if key.LineageID != root.Key.ID || key.ExpiresAt == nil || key.LastUsedAt == nil {
				t.Fatal("rotated key list entry is missing lineage or timestamps")
			}
			return
		}
	}
	t.Fatal("rotated key missing from Key list")
}

func TestPostgresConsumerLineageD7(t *testing.T) {
	f, app, clock, start := lineageFixture(t)
	key := f.scopeKey("alpha", "qa", func(m map[string]any) {
		m["name"] = "Short expiry"
		m["expires_at"] = start.Add(time.Second)
	})
	const workerID = "lineage-worker"
	worker := f.node(workerID, "self_managed", "alpha")
	id := seedGovernedTask(t, app, key.Key, governedTask("in-flight-at-expiry"), nil)
	attempt := f.claim(200, workerID, worker, "expire-claim")
	clock.Store(start.Add(time.Second).Unix())
	f.want(401, "POST", "/tasks", key.Token, "alice", governedTask("after-expiry"))
	finished := unpack[Task](t, f.finish(200, workerID, worker, attempt, "succeeded", "result/finished"))
	adminTask := func(id string) Task {
		return unpack[Task](t, f.want(200, "GET", "/admin/tasks/"+id, testAdmin, "", nil))
	}
	if task := adminTask(id); task.Status != "succeeded" || finished.ResultRef != "result/finished" {
		t.Fatalf("credential expiry changed the completed task: status %s, result %q", task.Status, finished.ResultRef)
	}
	key = f.scopeKey("alpha", "qa")
	id = seedGovernedTask(t, app, key.Key, governedTask("in-flight-at-revoke"), nil)
	attempt = f.claim(200, workerID, worker, "revoke-claim")
	f.want(204, "DELETE", "/admin/workspaces/alpha/projects/qa/keys/"+key.Key.ID, testAdmin, "", nil)
	task := adminTask(id)
	if task.Status != "cancelling" || task.ReasonCode != "policy_revoked" {
		t.Fatal("credential revocation did not stop the active attempt")
	}
	checkFault(t, f.finish(409, workerID, worker, attempt, "succeeded", "result/late"), "stale_lease")
}

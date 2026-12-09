package gateway

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	f.addAgent(testAgent, "work", routeNone, 0)
	seedGovernanceAgent(t, app.db, "alpha", "qa", testAgent)
	return f, app, clock, start
}

func seedGovernanceAgent(t *testing.T, db *sql.DB, workspaceID, projectID, agentID string) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO gateway_project_agents (workspace_id,project_id,agent_id,allow_project_customization)
		VALUES ($1,$2,$3,false)`, workspaceID, projectID, agentID); err != nil {
		t.Fatal(err)
	}
}

func governedTask(key string) submitTask {
	body := taskInput(key)
	body.WorkspaceID = "alpha"
	return body
}

// Seed the accepted task at the consumer boundary without resolving Agent resources.
func seedGovernedTask(t *testing.T, app *Gateway, key ProjectKey, body submitTask, a2aContext *string) string {
	t.Helper()
	ctx := context.Background()
	tx, now, err := app.transaction(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: app}
	op.actor.UserID = "alice"
	p, err := op.project(key.WorkspaceID, key.ProjectID)
	if err != nil {
		t.Fatal(err)
	}
	id, err := randomID("task-")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := CompanyAgentSnapshot{AgentID: body.AgentID, Capability: "work", ModelRoute: routeNone,
		Tools: []string{}, Pricing: AgentPricing{Kind: "free"}}
	if err := op.insertTask(id, p, body, snapshot, key.ID, taskSubmissionHash(op.actor.UserID, body, a2aContext), a2aContext); err != nil {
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
	reserve := map[string]any{"workspace_id": "alpha", "node_id": "lineage-worker", "idempotency_key": "first-lease"}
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
	for _, credential := range []string{rotated.Token, ""} {
		f.want(200, "GET", leasePath, credential, "alice", nil)
	}
	f.want(200, "POST", leasePath+"/renew", rotated.Token, "alice", map[string]int{"lease_version": 1})
	f.want(201, "POST", "/resources/leases", rotated.Token, "alice", reserve)
	if ref := f.task("", id).ResultRef; ref != "result/first" {
		t.Fatal("embedded owner could not read the task")
	}
	if replay := f.submit("", request); replay != id {
		t.Fatal("embedded owner lost its Project-scoped retry")
	}

	taskPath := "/tasks/" + id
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
	f.want(404, "POST", "/resources/leases", other.Token, "alice", reserve)
	f.want(404, "GET", taskPath, otherProject.Token, "alice", nil)
	otherID := seedGovernedTask(t, app, other.Key, request, nil)
	if otherID == id || f.submit(other.Token, request) != otherID {
		t.Fatal("different lineages must have independent task receipts")
	}
	f.want(409, "POST", "/tasks", rotated.Token, "bob", request)

	// Embedded host keyless tasks are not visible to consumer keys.
	hostOnly := governedTask("host-only-request")
	hostID := seedGovernedTask(t, app, ProjectKey{WorkspaceID: "alpha", ProjectID: "qa"}, hostOnly, nil)
	f.want(404, "GET", "/tasks/"+hostID, root.Token, "alice", nil)
	tx, now, err := app.transaction(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	op := operation{ctx: context.Background(), tx: tx, now: now, gateway: app}
	op.actor.keyLineageID = root.Key.LineageID
	_, _, err = op.taskSubmission("alpha", "qa", hostOnly.IdempotencyKey)
	if rollbackErr := tx.Rollback(); rollbackErr != nil || !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("consumer key matched a keyless embedded host task: %v", err)
	}

	t.Run("A2A", func(t *testing.T) {
		f := f
		f.t = t
		contextID := "lineage-context"
		taskID := seedGovernedTask(t, app, root.Key, governedTask("lineage-message"), &contextID)
		get := map[string]string{"id": taskID}
		f.a2aResult(200, 0, rotated.Token, "alice", "GetTask", get)
		f.a2aResult(200, 0, "", "", "GetTask", get)
		f.a2aResult(200, -32001, other.Token, "alice", "GetTask", get)
		f.a2aResult(200, -32001, other.Token, "alice", "CancelTask", get)
		resume := a2aTestMessage("lineage-resume", taskID, "", `[{"text":"fixture"}]`)
		f.a2aResult(200, -32001, other.Token, "alice", "SendMessage", resume)
		list := unpack[a2aListResponse](t, f.a2aResult(200, 0, other.Token, "alice", "ListTasks", struct{}{}))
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
	f.finish(200, workerID, worker, attempt, "succeeded", "result/finished")
	if task := f.task("", id); task.Status != "succeeded" || task.ResultRef != "result/finished" {
		t.Fatal("credential expiry interrupted an active attempt")
	}
	key = f.scopeKey("alpha", "qa")
	id = seedGovernedTask(t, app, key.Key, governedTask("in-flight-at-revoke"), nil)
	attempt = f.claim(200, workerID, worker, "revoke-claim")
	f.want(204, "DELETE", "/admin/workspaces/alpha/projects/qa/keys/"+key.Key.ID, testAdmin, "", nil)
	task := f.task("", id)
	if task.Status != "cancelling" || task.ReasonCode != "policy_revoked" {
		t.Fatal("credential revocation did not stop the active attempt")
	}
	checkFault(t, f.finish(409, workerID, worker, attempt, "succeeded", "result/late"), "stale_lease")
}

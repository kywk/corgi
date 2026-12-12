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
	f.app = app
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
	start := time.Now().UTC().Truncate(time.Second)
	clock := new(atomic.Int64)
	clock.Store(start.Unix())
	f, app := startConsumerLineageFixture(f, AdminConfig{}, func() time.Time { return time.Unix(clock.Load(), 0) })
	p := basicPolicy()
	f.project("alpha", p, p, "qa", "ops")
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

// Key lifecycle tests need a queued task without a model or Agent.
func seedGovernedTask(t *testing.T, app *Gateway, key issuedKey, name string) string {
	t.Helper()
	id, err := randomID("task-")
	if err != nil {
		t.Fatal(err)
	}
	err = app.evaluationTx(t.Context(), func(op *operation) error {
		a, err := op.resolveConsumer(key.Token)
		if err != nil {
			return err
		}
		_, err = op.exec(`INSERT INTO gateway_tasks
 (id,workspace_id,project_id,user_id,key_id,key_lineage_id,capability,tools,model_id,model_requests,
 input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at)
 SELECT $1,workspace_id,id,$2,$3,$4,'work','{}','',0,$5,background,policy_version,'queued',$6,$7,$8,$8
 FROM gateway_projects WHERE workspace_id=$9 AND id=$10`, id, a.principalID, a.keyID, a.keyLineageID, []byte("{}"), name, jsonHash(name), op.now, a.WorkspaceID, a.ProjectID)
		return err
	})
	if err != nil {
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
	f, _, _, _ := lineageFixture(t)
	root := f.scopeKey("alpha", "qa")
	other := f.scopeKey("alpha", "qa")
	otherProject := f.scopeKey("alpha", "ops")
	if root.Key.LineageID != root.Key.ID || other.Key.LineageID != other.Key.ID {
		t.Fatal("newly issued keys must begin their own lineages")
	}
	rotate := "/admin/workspaces/alpha/projects/qa/keys/" + root.Key.ID + "/rotate"
	f.node("lineage-worker", "self_managed", "alpha")
	reserve := map[string]any{"node_id": "lineage-worker", "idempotency_key": "first-lease"}
	lease := unpack[ResourceLease](t, f.want(201, "POST", "/resources/leases", root.Token, "", reserve))
	leasePath := "/resources/leases/" + lease.ID
	rotated := unpack[issuedKey](t, f.want(201, "POST", rotate, testAdmin, "", nil))
	if rotated.Key.ID == root.Key.ID || rotated.Key.LineageID != root.Key.LineageID {
		t.Fatal("rotation must use a new key ID in the original lineage")
	}
	f.want(200, "GET", leasePath, rotated.Token, "", nil)
	f.want(401, "GET", leasePath, "", "", nil)
	f.want(200, "POST", leasePath+"/renew", rotated.Token, "", map[string]int{"lease_version": 1})
	if replay := unpack[ResourceLease](t, f.want(201, "POST", "/resources/leases", rotated.Token, "", reserve)); replay.ID != lease.ID || replay.UserID != lease.UserID || lease.UserID == "" {
		t.Fatal("rotation changed the service or its lease")
	}
	for _, key := range []issuedKey{other, otherProject} {
		f.want(404, "GET", leasePath, key.Token, "", nil)
		f.want(404, "POST", leasePath+"/renew", key.Token, "", map[string]int{"lease_version": 1})
		f.want(404, "POST", leasePath+"/release", key.Token, "", map[string]any{"lease_version": 1, "reclaimed": true})
	}
	f.want(200, "POST", leasePath+"/release", rotated.Token, "", map[string]any{"lease_version": 1, "reclaimed": true})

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
	id := seedGovernedTask(t, app, key, "in-flight-at-expiry")
	attempt := f.claim(200, workerID, worker, "expire-claim")
	clock.Store(start.Add(time.Second).Unix())
	f.want(401, "GET", "/resources/leases/missing", key.Token, "", nil)
	finished := unpack[Task](t, f.finish(200, workerID, worker, attempt, "succeeded", "result/finished"))
	adminTask := func(id string) Task {
		return unpack[Task](t, f.want(200, "GET", "/admin/tasks/"+id, testAdmin, "", nil))
	}
	if task := adminTask(id); task.Status != "succeeded" || finished.ResultRef != "result/finished" {
		t.Fatalf("credential expiry changed the completed task: status %s, result %q", task.Status, finished.ResultRef)
	}
	key = f.scopeKey("alpha", "qa")
	id = seedGovernedTask(t, app, key, "in-flight-at-revoke")
	attempt = f.claim(200, workerID, worker, "revoke-claim")
	f.want(204, "DELETE", "/admin/workspaces/alpha/projects/qa/keys/"+key.Key.ID, testAdmin, "", nil)
	task := adminTask(id)
	if task.Status != "cancelling" || task.ReasonCode != "policy_revoked" {
		t.Fatal("credential revocation did not stop the active attempt")
	}
	checkFault(t, f.finish(409, workerID, worker, attempt, "succeeded", "result/late"), "stale_lease")
}

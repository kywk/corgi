package integration

import (
	"context"
	"database/sql"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/gateway"
	"github.com/whippet/corgi/runtime"
)

const expiryProject = "key-expiry-sample"

func keyExpiryFixture(t *testing.T, adminDir string) (harness, *sql.DB) {
	t.Helper()
	cfg := governanceTestConfig(t)
	cfg.LeaseTTL = time.Minute
	base := governanceTestGateway(t, cfg, adminDir, "ga5-operator")
	db, err := sql.Open("postgres", cfg.DatabaseURL)
	if err != nil {
		t.Fatal("could not open the isolated Key expiry fixture")
	}
	t.Cleanup(func() { db.Close() })
	return harness{admin: api{base: base, client: &http.Client{Timeout: 5 * time.Second}}}, db
}

func expiryFixtureKey(t *testing.T, h harness, name string) (api, gateway.ProjectKey) {
	t.Helper()
	issued := readJSON[struct {
		Key   gateway.ProjectKey
		Token string
	}](t, h.admin.want(t, 201, "POST", "/v1/admin/projects/"+expiryProject+"/keys", object{
		"name": name, "workspace_ids": []string{workspace},
	}))
	return api{base: h.admin.base, client: h.admin.client, token: issued.Token, user: owner}, issued.Key
}

func fixtureExpireKey(t *testing.T, db *sql.DB, id string) time.Time {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var expired time.Time
	if err := db.QueryRowContext(ctx, `UPDATE gateway_keys SET expires_at=CURRENT_TIMESTAMP WHERE id=$1
		RETURNING expires_at`, id).Scan(&expired); err != nil {
		t.Fatal("could not advance the fixture Key to its expiration")
	}
	return expired.UTC()
}

func TestGA5ConsumerKeyLifecycle(t *testing.T) {
	h, db := keyExpiryFixture(t, "")
	p := h.setUpProject(t, expiryProject, "shared", []string{workspace}, nil)
	const agentID, nodeID = "expiry-agent", "expiry-worker"
	h.createAgent(t, agentID, "none", "", nil, nil)
	h.assignAgent(t, p, workspace, agentID)
	worker := h.admin
	worker.token = h.issueNode(t, nodeID, p.pool, "self_managed", "none", []string{p.id}, nil)
	nodePath := "/v1/nodes/" + nodeID
	worker.want(t, 200, "POST", nodePath+"/register", object{"capabilities": []string{capability}})
	claim := func(id, requestID string) runtime.Assignment {
		t.Helper()
		work := readJSON[struct{ Assignment runtime.Assignment }](t, worker.want(t, 200, "POST", nodePath+"/claim",
			object{"request_id": requestID, "task_id": id})).Assignment
		expect(t, "claimed task", work.TaskID, id)
		return work
	}
	readTask := func(id string) task {
		t.Helper()
		return readJSON[task](t, h.admin.want(t, 200, "GET", "/v1/admin/tasks/"+id, nil))
	}

	expiring, key := expiryFixtureKey(t, h, "Expiring fixture Key")
	id := readJSON[task](t, expiring.want(t, 202, "POST", "/v1/tasks", taskRequest("before-expiry", workspace, agentID))).ID
	work := claim(id, "expiry-claim")
	fixtureExpireKey(t, db, key.ID)
	ptError(t, expiring, 401, "unauthenticated", "POST", "/v1/tasks", taskRequest("after-expiry", workspace, agentID))
	ptError(t, expiring, 401, "unauthenticated", "GET", "/v1/tasks/"+id, nil)
	finished := readJSON[task](t, worker.want(t, 200, "POST", nodePath+"/attempts/"+work.AttemptID+"/finish", object{
		"lease_version": work.LeaseVersion, "status": "succeeded", "reclaimed": true, "result_ref": "result/expiry",
	}))
	expect(t, "task status after Key expiry", finished.Status, "succeeded")
	expect(t, "task result after Key expiry", finished.ResultRef, "result/expiry")
	expect(t, "stored task status after Key expiry", readTask(id).Status, "succeeded")
	ptError(t, p.consumers[workspace], 404, "not_found", "GET", "/v1/tasks/"+id, nil)

	revoking, key := expiryFixtureKey(t, h, "Revoking fixture Key")
	id = readJSON[task](t, revoking.want(t, 202, "POST", "/v1/tasks", taskRequest("before-revoke", workspace, agentID))).ID
	work = claim(id, "revocation-claim")
	h.admin.want(t, 204, "DELETE", "/v1/admin/projects/"+p.id+"/keys/"+key.ID, nil)
	stopped := readTask(id)
	expect(t, "task status at Key revocation", stopped.Status, "cancelling")
	expect(t, "task reason at Key revocation", stopped.Reason, "policy_revoked")
	beat := readJSON[struct{ Assignments []runtime.Assignment }](t, worker.want(t, 200, "POST", nodePath+"/heartbeat", nil))
	if len(beat.Assignments) != 1 || beat.Assignments[0].Lease != work.Lease ||
		!beat.Assignments[0].CancelRequested || beat.Assignments[0].ReasonCode != "policy_revoked" {
		t.Fatal("worker did not receive cancellation of the original lease")
	}
	finishPath := nodePath + "/attempts/" + work.AttemptID + "/finish"
	ptError(t, worker, 409, "stale_lease", "POST", finishPath, object{
		"lease_version": work.LeaseVersion, "status": "succeeded", "reclaimed": true, "result_ref": "result/late",
	})
	reclaimed := readJSON[task](t, worker.want(t, 200, "POST", finishPath, object{
		"lease_version": work.LeaseVersion, "status": "cancelled", "reclaimed": true,
	}))
	stopped = readTask(id)
	expect(t, "task status after reclamation", stopped.Status, "cancelled")
	expect(t, "task reason after reclamation", stopped.Reason, "policy_revoked")
	expect(t, "cancelled task result reference", reclaimed.ResultRef, "")
	ptError(t, revoking, 401, "unauthenticated", "POST", "/v1/tasks", taskRequest("after-revoke", workspace, agentID))
}

func TestGA5ConsumerKeyAdminBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_EXPIRY_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_EXPIRY_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	h, db := keyExpiryFixture(t, adminDir)
	h.setUpProject(t, expiryProject, "shared", []string{workspace}, nil)
	_, key := expiryFixtureKey(t, h, "Expiry browser fixture")
	expired := fixtureExpireKey(t, db, key.ID)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "testdata/consumer-key-expiry-browser.py", h.admin.base, expiryProject,
		key.ID, expired.Format(time.RFC3339Nano))
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Key expiry browser verification failed: %s", output)
	}
	t.Log(string(output))
}

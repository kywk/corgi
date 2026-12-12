package integration

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/gateway"
	"github.com/whippet/corgi/runtime"
)

const expiryProject = "key-expiry-sample"
const expiryProjectPath = "/v1/admin/workspaces/" + workspace + "/projects/" + expiryProject

const expiryAgent = "expiry-agent"
const expiryNode = "expiry-worker"

func keyExpiryFixture(t *testing.T, adminDir string) (harness, project) {
	t.Helper()
	cfg := governanceTestConfig(t)
	cfg.LeaseTTL = time.Minute
	p := project{id: expiryProject, workspace: workspace, pool: "default"}
	h := openHarness(t, cfg, adminDir, nil, fixtureResourceHost(p, expiryNode, "gateway"))
	h.createWorkspace(t, p.workspace)
	p = h.createProject(t, p.workspace, p.id, p.pool, []string{modelID}, nil)
	h.configureGatewayModel(t, p.workspace)
	h.createAgent(t, expiryAgent, "gateway", gatewayProviderID, modelID, nil, nil)
	h.assignAgent(t, p, expiryAgent)
	h.publish(t, p, expiryAgent)
	return h, p
}

func expiryFixtureKey(t *testing.T, h harness, name string, expires *time.Time) (api, gateway.ProjectKey) {
	t.Helper()
	body := governanceKeyBody(name)
	if expires != nil {
		body["expires_at"] = expires.UTC()
	}
	issued := readJSON[struct {
		Key   gateway.ProjectKey
		Token string
	}](t, h.admin.want(t, 201, "POST", expiryProjectPath+"/keys", body))
	return api{base: h.admin.base, client: h.admin.client, token: issued.Token, user: owner}, issued.Key
}

func TestGA5ConsumerKeyLifecycle(t *testing.T) {
	h, p := keyExpiryFixture(t, "")
	worker := registerGatewayFixtureNode(t, h, p, expiryNode)
	nodePath := "/v1/nodes/" + expiryNode
	registration := gatewayFixtureRegistration()

	readTask := func(id string) task {
		t.Helper()
		return readJSON[task](t, h.admin.want(t, 200, "GET", "/v1/admin/tasks/"+id, nil))
	}

	expires := time.Now().Add(3 * time.Second).UTC()
	expiring, _ := expiryFixtureKey(t, h, "Expiring fixture Key", &expires)
	p.consumer = expiring
	id := p.submit(t, "task-before-expiry", expiryAgent)
	work := claimFixtureTask(t, worker, expiryNode, id)
	eventually(t, "Key expiry", func() bool {
		result, err := expiring.request(context.Background(), "GET", trafficTargetList, nil)
		return err == nil && result.status == 401
	})

	wantError(t, expiring, 401, "unauthenticated", "POST", "/v1/tasks", object{})
	wantError(t, expiring, 401, "unauthenticated", "GET", "/v1/tasks/"+id, nil)
	finished := readJSON[task](t, worker.want(t, 200, "POST", nodePath+"/attempts/"+work.AttemptID+"/finish", object{
		"lease_version": work.LeaseVersion, "status": "succeeded", "reclaimed": true, "result_ref": "result/expiry",
	}))
	expect(t, "task status after Key expiry", finished.Status, "succeeded")
	expect(t, "task result after Key expiry", finished.ResultRef, "result/expiry")
	expect(t, "stored task status after Key expiry", readTask(id).Status, "succeeded")
	other, _ := expiryFixtureKey(t, h, "Unrelated consumer Key", nil)
	wantError(t, other, 404, "not_found", "GET", "/v1/tasks/"+id, nil)

	deadline := time.Now().Add(6 * 24 * time.Hour)
	revoking, key := expiryFixtureKey(t, h, "Revoking fixture Key", &deadline)
	checkInbox := func(want bool) {
		t.Helper()
		page := readJSON[struct {
			Items []struct {
				ID     string `json:"source_id"`
				Reason string `json:"reason_code"`
			}
		}](t, h.admin.want(t, 200, "GET", "/v1/admin/operations/inbox?kind=key&workspace_id="+workspace+"&project_id="+expiryProject, nil))
		found := false
		for _, item := range page.Items {
			if item.ID == key.ID {
				expect(t, "expiry milestone", item.Reason, "key_expiring_7d")
				found = true
			}
		}
		expect(t, "expiring Key in inbox", found, want)
	}
	checkInbox(true)
	p.consumer = revoking
	id = p.submit(t, "task-before-revoke", expiryAgent)
	work = claimFixtureTask(t, worker, expiryNode, id)
	h.admin.want(t, 204, "DELETE", expiryProjectPath+"/keys/"+key.ID, nil)
	checkInbox(false)
	stopped := readTask(id)
	expect(t, "task status at Key revocation", stopped.Status, "cancelling")
	expect(t, "task reason at Key revocation", stopped.Reason, "policy_revoked")
	beat := readJSON[struct{ Assignments []runtime.Assignment }](t, worker.want(t, 200, "POST", nodePath+"/register", registration))
	if len(beat.Assignments) != 1 || beat.Assignments[0].Lease != work.Lease ||
		!beat.Assignments[0].CancelRequested || beat.Assignments[0].ReasonCode != "policy_revoked" {
		t.Fatal("worker did not receive cancellation of the original lease")
	}
	finishPath := nodePath + "/attempts/" + work.AttemptID + "/finish"
	wantError(t, worker, 409, "stale_lease", "POST", finishPath, object{
		"lease_version": work.LeaseVersion, "status": "succeeded", "reclaimed": true, "result_ref": "result/late",
	})
	reclaimed := readJSON[task](t, worker.want(t, 200, "POST", finishPath, object{
		"lease_version": work.LeaseVersion, "status": "cancelled", "reclaimed": true,
	}))
	stopped = readTask(id)
	expect(t, "task status after reclamation", stopped.Status, "cancelled")
	expect(t, "task reason after reclamation", stopped.Reason, "policy_revoked")
	expect(t, "cancelled task result reference", reclaimed.ResultRef, "")
	wantError(t, revoking, 401, "unauthenticated", "POST", "/v1/tasks", object{})
}

func TestGA5ConsumerKeyAdminBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_EXPIRY_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_EXPIRY_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	h, _ := keyExpiryFixture(t, adminDir)
	expires := time.Now().Add(2 * time.Second).UTC()
	consumer, key := expiryFixtureKey(t, h, "Expiry browser fixture", &expires)
	eventually(t, "Key expiry", func() bool {
		result, err := consumer.request(context.Background(), "GET", trafficTargetList, nil)
		return err == nil && result.status == 401
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "testdata/consumer-key-expiry-browser.py", h.admin.base, expiryProject,
		key.ID, key.ExpiresAt.Format(time.RFC3339Nano))
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Key expiry browser verification failed: %s", output)
	}
	t.Log(string(output))
}

package integration

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"
)

const expiryProject = "key-expiry-sample"
const expiryAgent = "expiry-agent"
const expiryNode = "expiry-worker"

func keyExpiryFixture(t *testing.T, adminDir string) (harness, project) {
	t.Helper()
	cfg := governanceTestConfig(t)
	cfg.LeaseTTL = time.Minute
	h, p := workerHarness(t, cfg, adminDir, workspace, expiryProject, "default", []string{modelID}, nil, "gateway", expiryNode)
	h.configureGatewayModel(t, p.workspace)
	h.createAgent(t, expiryAgent, "gateway", gatewayProviderID, modelID, nil, nil)
	h.assignAgent(t, p, expiryAgent)
	h.publish(t, p, expiryAgent)
	return h, p
}

func expiryFixtureKey(t *testing.T, h harness, p project, name string, expires *time.Time, client string) (api, workspaceKey) {
	t.Helper()
	body := h.admin.keyBody(t, name, p)
	if client != "" {
		body["accessClient"] = client
	}
	if expires != nil {
		body["expiresAt"] = expires.UTC()
	}
	issued := readJSON[struct {
		Key   workspaceKey
		Token string
	}](t, h.admin.want(t, 201, "POST", workspaceKeys(p.workspace), body))
	return h.serviceKey(issued.Token), issued.Key
}

func TestGA5ConsumerKeyLifecycle(t *testing.T) {
	h, p := keyExpiryFixture(t, "")
	ci := h.applicant(t, "setup", p)
	p.consumer = h.serviceKey(ci.Token)
	h.assignDefault(t, p, expiryAgent)
	worker := registerGatewayFixtureNode(t, h, p, expiryNode)
	expires := time.Now().Add(3 * time.Second).UTC()
	expiring, _ := expiryFixtureKey(t, h, p, "Expiring fixture Key", &expires, ci.Key.AccessClient)
	p.consumer = expiring
	id := p.submit(t, "task-before-expiry", expiryAgent)
	work := claimFixtureTask(t, worker, expiryNode, id)
	eventually(t, "Key expiry", func() bool {
		result, err := expiring.request(context.Background(), "GET", p.cardPath(expiryAgent), nil)
		return err == nil && result.status == 401
	})

	expiring.want(t, 401, "POST", p.httpPath(expiryAgent)+"/message:send", noteMessage("denied"))
	expiring.want(t, 401, "GET", p.httpPath(expiryAgent)+"/tasks/"+id, nil)
	finishFixtureTask(t, worker, expiryNode, work, "succeeded")
	expect(t, "accepted task after expiry", p.task(t, id).Status, "succeeded")
	other, _ := expiryFixtureKey(t, h, p, "Unrelated consumer Key", nil, "")
	other.want(t, 404, "GET", p.httpPath(expiryAgent)+"/tasks/"+id, nil)

	deadline := time.Now().Add(6 * 24 * time.Hour)
	revoking, key := expiryFixtureKey(t, h, p, "Revoking fixture Key", &deadline, ci.Key.AccessClient)
	checkInbox := func(want bool) {
		t.Helper()
		page := readJSON[struct {
			Items []struct {
				ID     string `json:"source_id"`
				Reason string `json:"reason_code"`
			}
		}](t, h.admin.want(t, 200, "GET", "/v1/admin/operations/inbox?kind=key&workspace_id="+workspace, nil))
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
	h.admin.want(t, 200, "POST", workspaceKeys(p.workspace)+"/"+key.LineageID+"/revoke", object{"revision": h.admin.revision(t, p.workspace)})
	checkInbox(false)
	finishFixtureTask(t, worker, expiryNode, work, "succeeded")
	expect(t, "accepted task after revocation", p.task(t, id).Status, "succeeded")
	revoking.want(t, 401, "GET", p.httpPath(expiryAgent)+"/tasks/"+id, nil)
	revoking.want(t, 401, "POST", p.httpPath(expiryAgent)+"/message:send", noteMessage("denied"))
}

func TestGA5ConsumerKeyAdminBrowser(t *testing.T) {
	adminDir, python := os.Getenv("GATEWAY_TEST_EXPIRY_ADMIN_DIR"), os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
	if adminDir == "" || python == "" {
		t.Skip("set GATEWAY_TEST_EXPIRY_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
	}
	h, p := keyExpiryFixture(t, adminDir)
	expires := time.Now().Add(2 * time.Second).UTC()
	consumer, key := expiryFixtureKey(t, h, p, "Expiry browser fixture", &expires, "")
	eventually(t, "Key expiry", func() bool {
		result, err := consumer.request(context.Background(), "GET", p.cardPath(expiryAgent), nil)
		return err == nil && result.status == 401
	})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, "testdata/consumer-key-expiry-browser.py", h.admin.base, p.workspace, p.id, key.ID,
		key.LineageID, key.ExpiresAt.Format(time.RFC3339Nano))
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("Key expiry browser verification failed: %s", output)
	}
	t.Log(string(output))
}

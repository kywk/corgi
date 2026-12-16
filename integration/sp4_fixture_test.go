package integration

import (
	"fmt"
	"slices"
	"testing"
)

// sp4Target returns B's unrelated project. Its consumer has the same Access
// Client ID as the parent caller, but a different origin and key lineage.
func sp4Target(t *testing.T, f *spExecutionFixture) project {
	t.Helper()
	h := f.h
	h.createWorkspace(t, otherWorkspace)
	h.grantProvider(t, otherWorkspace, gatewayProviderID)
	other := h.createProject(t, otherWorkspace, "sp4-other", "default", []string{modelID}, nil)
	h.assignAgent(t, other, "writer")
	h.publish(t, other, "writer")
	key := spIssueClient(t, h, other, spSource)
	if key.Key.LineageID == "" || key.Key.LineageID == f.lineage || key.Token == "" {
		t.Fatal("expected an independent target credential")
	}
	other.consumer = f.caller
	other.consumer.token = key.Token
	h.assignDefault(t, other, "writer")
	return other
}

// Set the catalog price before f.enable (A1) or sp4Prepare (B2/A3).
// Already accepted tasks retain the price in their snapshot.
func sp4Price(t *testing.T, f *spExecutionFixture, minor int) {
	t.Helper()
	f.h.admin.want(t, 200, "PATCH", companyAgentsPath+"/writer", object{"pricing": fixedPrice(minor)})
}

func sp4Move(t *testing.T, f *spExecutionFixture, p project, source, target string) {
	t.Helper()
	admin := f.h.admin
	admin.actor = "fixture-both"
	path := projectPath(source, p.id) + "/transfers"
	current := readJSON[struct {
		Epoch, Revision      int
		CanAcceptImmediately []string
	}](t, admin.want(t, 200, "GET", path, nil))
	if current.Epoch < 1 || current.Revision < 1 || !slices.Contains(current.CanAcceptImmediately, target) {
		t.Fatalf("immediate transfer from %s to %s unavailable at epoch %d revision %d", source, target, current.Epoch, current.Revision)
	}
	req := spControlCase{
		Headers: map[string]string{"Idempotency-Key": fmt.Sprintf("move-%s-%d-%d", p.id, current.Epoch, current.Revision)},
		Body:    object{"targetWorkspaceId": target, "reason": "integration transfer", "epoch": current.Epoch, "revision": current.Revision, "acceptImmediately": true},
	}
	result := req.post(t, admin, path, 200, "")
	spCheckFields(t, result, object{"projectId": p.id, "sourceWorkspaceId": source, "targetWorkspaceId": target, "status": "accepted", "epoch": float64(current.Epoch), "revision": float64(current.Revision)})
}

func sp4Worker(p project, epoch int) string {
	if epoch == 1 {
		return spWorker(p)
	}
	return fmt.Sprintf("%s-e%d", spWorker(p), epoch)
}

// sp4Publish stops before binding so the workbench can perform approval.
// Keep f.workers intact for A1 tasks. Claim new work with the returned API
// and sp4Worker(p, epoch). The original consumer and SDK URLs stay live.
func sp4Publish(t *testing.T, f *spExecutionFixture, p project, w string) api {
	t.Helper()
	p.workspace = w
	var epoch, policyVersion int
	if err := f.db.QueryRowContext(t.Context(), `SELECT s.epoch,p.policy_version
 FROM gateway_subprojects s JOIN gateway_projects p ON p.workspace_id=s.workspace_id AND p.id=s.project_id
 WHERE s.project_id=$1 AND s.workspace_id=$2`, p.id, w).Scan(&epoch, &policyVersion); err != nil {
		t.Fatal(err)
	}
	node := sp4Worker(p, epoch)
	f.hosts = append(f.hosts, fixtureResourceHost(p, node, "gateway"))
	h := openHarness(t, f.h.cfg, "", f.hosts...)
	policy := fixturePolicy(p.pool, []string{modelID}, nil)
	policy["max_concurrency"] = 2
	h.admin.want(t, 200, "PUT", projectPath(w, p.id)+"/policy", object{"expected_version": policyVersion, "limits": policy, "policy": policy})
	h.assignAgent(t, p, "writer")
	// publish uses the latest release as its base even when the alias was retired.
	h.publish(t, p, "writer")
	worker := registerGatewayFixtureNode(t, h, p, node)
	f.route(t, h)
	f.h.admin = h.admin
	worker.base, worker.client = f.caller.base, f.caller.client

	return worker
}

func sp4Prepare(t *testing.T, f *spExecutionFixture, p project, w string) api {
	t.Helper()
	worker := sp4Publish(t, f, p, w)
	p.workspace = w
	owner := f.h.admin
	owner.actor = "fixture-both"
	local := &spExecutionFixture{db: f.db, caller: f.caller, owner: owner}
	local.configure(t, p, "writer", "writer", true)
	return worker
}

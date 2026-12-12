package integration

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/whippet/corgi/runtime"
)

const (
	priceMinor    = 125
	priceCurrency = "TWD"
)

func fixedPrice(amount int) object {
	return object{"kind": "fixed", "amount_minor": amount, "currency": priceCurrency}
}

func assertTaskCharge(t *testing.T, admin api, taskID string, count, amount int, currency string) {
	t.Helper()
	entries := readJSON[struct {
		Entries []struct {
			Fee      string `json:"task_fee_minor"`
			Currency string
		}
	}](t, admin.want(t, 200, "GET", "/v1/admin/costs?source=task_fee&task_id="+taskID, nil)).Entries
	expect(t, "task charge count", len(entries), count)
	if count == 1 {
		expect(t, "task fee", entries[0].Fee, strconv.Itoa(amount))
		expect(t, "task charge currency", entries[0].Currency, currency)
	}
}

func registerGatewayFixtureNode(t *testing.T, h harness, p project, nodeID string) api {
	t.Helper()
	node := h.admin
	node.actor = ""
	node.token = h.issueNode(t, nodeID, p.pool, "managed", "gateway", p)
	path := "/v1/nodes/" + nodeID
	node.want(t, http.StatusOK, "POST", path+"/register", gatewayFixtureRegistration())
	return node
}

func gatewayFixtureRegistration() object {
	return object{"kind": "worker", "model_route": "gateway", "ready_model_ids": []string{modelID},
		"agent_resource_capabilities": fixtureResourceCapabilities(), "capabilities": []string{capability}}
}

func claimFixtureTask(t *testing.T, node api, nodeID, taskID string) runtime.Assignment {
	t.Helper()
	path := "/v1/nodes/" + nodeID
	assignment := readJSON[struct{ Assignment runtime.Assignment }](t, node.want(t, 200, "POST", path+"/claim",
		object{"request_id": "claim-" + taskID, "task_id": taskID})).Assignment
	expect(t, "claimed task", assignment.TaskID, taskID)
	if manifest := assignment.PolicyResources; manifest != nil {
		if !manifest.VerifyText() {
			t.Fatal("claim returned an invalid resource manifest")
		}
		node.want(t, 200, "POST", path+"/attempts/"+assignment.AttemptID+"/agent-resources/loaded", object{
			"lease_version": assignment.LeaseVersion, "event_id": "fixture-loaded", "status": "loaded",
			"manifest_sha256": manifest.ManifestSHA256, "policy_snapshot_digest": manifest.PolicySnapshotDigest,
		})
	}
	return assignment
}

func finishFixtureTask(t *testing.T, node api, nodeID string, work runtime.Assignment, status string) {
	t.Helper()
	body := object{"lease_version": work.LeaseVersion, "status": status, "reclaimed": true}
	if status == "succeeded" {
		if !work.OutputRequired {
			t.Fatal("published assignment omitted output requirement")
		}
		body["output"] = `{"summary":"fixture result"}`
	}
	node.want(t, 200, "POST", "/v1/nodes/"+nodeID+"/attempts/"+work.AttemptID+"/finish", body)
}

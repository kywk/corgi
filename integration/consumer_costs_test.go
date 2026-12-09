package integration

import (
	"context"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGA14CostLineage(t *testing.T) {
	const costsPath = "/v1/admin/costs?"
	cfg := governanceTestConfig(t)
	adminDir := os.Getenv("GATEWAY_TEST_COST_ADMIN_DIR")
	const agent, nodeID = "cost-agent", "cost-worker"
	p := project{id: ga10Project, workspace: governanceWorkspace, pool: "default"}
	h := openHarness(t, cfg, adminDir, nil, fixtureResourceHost(p, nodeID, "gateway"))
	admin, base := h.admin, h.admin.base
	h.createWorkspace(t, p.workspace)
	p = h.createProject(t, p.workspace, p.id, p.pool, []string{modelID}, nil)
	h.configureGatewayModel(t, p.workspace)
	h.createAgent(t, agent, "gateway", gatewayProviderID, modelID, nil, fixedPrice(priceMinor))
	h.assignAgent(t, p, agent)
	h.publish(t, p, agent)
	keys := projectPath(p.workspace, p.id) + "/keys"
	first := readJSON[consumerEventKey](t, admin.want(t, 201, "POST", keys, governanceKeyBody("fixture-key")))
	second := readJSON[consumerEventKey](t, admin.want(t, 201, "POST", keys, governanceKeyBody("other-lineage")))
	rotated := readJSON[consumerEventKey](t, admin.want(t, 201, "POST", keys+"/"+first.Key.ID+"/rotate", nil))
	expect(t, "rotated Key lineage", rotated.Key.LineageID, first.Key.LineageID)
	node := registerGatewayFixtureNode(t, h, p, nodeID)
	expected := make(map[string]consumerEventKey)
	for i, key := range []consumerEventKey{first, rotated, second} {
		p.consumer = api{base: base, client: admin.client, token: key.Token, user: owner}
		id := p.submit(t, "sample-task-"+strconv.Itoa(i), agent)
		work := claimFixtureTask(t, node, nodeID, id)
		finishFixtureTask(t, node, nodeID, work, "succeeded")
		expected[id] = key
	}

	type costReport struct {
		Entries []struct {
			TaskID  string  `json:"task_id"`
			KeyID   *string `json:"key_id"`
			Lineage *string `json:"key_lineage_id"`
		}
		Totals []struct {
			Lineage *string `json:"key_lineage_id"`
			Fees    string  `json:"successful_task_fees_minor"`
		}
	}
	scope := "workspace_id=" + governanceWorkspace + "&project_id=" + ga10Project + "&currency=TWD"
	projectCosts := readJSON[costReport](t, admin.want(t, 200, "GET", costsPath+scope, nil))
	if len(projectCosts.Totals) != 1 || projectCosts.Totals[0].Fees != "375" {
		t.Fatal("Project costs must include charges from all three consumer Keys")
	}
	grouped := readJSON[costReport](t, admin.want(t, 200, "GET", costsPath+scope+"&group_by=key_lineage", nil))
	if len(grouped.Entries) != len(expected) || len(grouped.Totals) != 2 {
		t.Fatal("expected three charges grouped under two Key lineages")
	}
	for _, entry := range grouped.Entries {
		want, ok := expected[entry.TaskID]
		if !ok || entry.KeyID == nil || entry.Lineage == nil || *entry.KeyID != want.Key.ID || *entry.Lineage != want.Key.LineageID {
			t.Fatal("a task charge was assigned to the wrong Key or lineage")
		}
		delete(expected, entry.TaskID)
	}
	wantFees := map[string]string{first.Key.LineageID: "250", second.Key.LineageID: "125"}
	for _, total := range grouped.Totals {
		if total.Lineage == nil || wantFees[*total.Lineage] != total.Fees {
			t.Fatal("lineage totals did not reconcile with the Project total")
		}
		count := 1
		if *total.Lineage == first.Key.LineageID {
			count = 2
		}
		filtered := readJSON[costReport](t, admin.want(t, 200, "GET", costsPath+scope+"&key_lineage_id="+url.QueryEscape(*total.Lineage), nil))
		if len(filtered.Entries) != count || len(filtered.Totals) != 1 || filtered.Totals[0].Fees != total.Fees {
			t.Fatal("the exact lineage filter must apply to both details and totals")
		}
		for _, entry := range filtered.Entries {
			if entry.Lineage == nil || *entry.Lineage != *total.Lineage {
				t.Fatal("the lineage filter returned another lineage's charge")
			}
		}
		delete(wantFees, *total.Lineage)
	}

	t.Run("browser", func(t *testing.T) {
		python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
		if adminDir == "" || python == "" {
			t.Skip("set GATEWAY_TEST_COST_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		command := exec.CommandContext(ctx, python, "testdata/consumer-costs-browser.py",
			base, ga10Project, first.Key.LineageID, second.Key.LineageID)
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("GA14 browser failed at %s", strings.TrimSpace(string(output)))
		}
		t.Log("Cost grouping and filtering passed by keyboard at 1440px and 390px")
	})
}

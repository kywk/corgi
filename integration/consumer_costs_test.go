package integration

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/whippet/corgi/internal/gateway"
)

func TestGA14CostLineage(t *testing.T) {
	const costsPath = "/v1/admin/costs?"
	cfg := governanceTestConfig(t)
	adminDir := os.Getenv("GATEWAY_TEST_COST_ADMIN_DIR")
	base := governanceTestGateway(t, cfg, adminDir, "ga14-finance")
	admin := api{base: base, client: &http.Client{Timeout: 10 * time.Second}}
	ctx := context.Background()
	first := setupGovernanceKey(t, ctx, base)
	var second consumerEventKey
	ga10API(t, ctx, base, http.MethodPost, governanceProjectPath+"/keys", governanceKeyBody("other-lineage"), 201, &second)
	db := ga13Database(t, cfg)
	scopeKey := gateway.Scope{WorkspaceID: governanceWorkspace, ProjectID: ga10Project}
	var taskIDs []string
	for i, keyID := range []string{first.Key.ID, second.Key.ID, ""} {
		taskID := "sample-task-" + strconv.Itoa(i)
		seedConsumerGovernanceTask(t, db, taskID, scopeKey, keyID, "succeeded")
		if _, err := db.Exec(`INSERT INTO gateway_task_charges (task_id,amount_minor,currency,charged_at)
			VALUES ($1,125,'TWD',clock_timestamp())`, taskID); err != nil {
			t.Fatal(err)
		}
		taskIDs = append(taskIDs, taskID)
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
		t.Fatal("Project costs must include both consumer Keys and the embedded charge")
	}
	grouped := readJSON[costReport](t, admin.want(t, 200, "GET", costsPath+scope+"&group_by=key_lineage", nil))
	if len(grouped.Entries) != 3 || len(grouped.Totals) != 3 {
		t.Fatal("expected one charge and total for each Key lineage and the embedded identity")
	}
	byTask := make(map[string]string)
	for _, entry := range grouped.Entries {
		if entry.TaskID == taskIDs[2] {
			if entry.KeyID != nil || entry.Lineage != nil {
				t.Fatal("embedded charge must have null Key attribution")
			}
			continue
		}
		if entry.KeyID == nil || entry.Lineage == nil || *entry.KeyID != *entry.Lineage {
			t.Fatal("each newly issued consumer Key starts its own cost lineage")
		}
		byTask[entry.TaskID] = *entry.Lineage
	}
	if byTask[taskIDs[0]] == "" || byTask[taskIDs[1]] == "" || byTask[taskIDs[0]] == byTask[taskIDs[1]] {
		t.Fatal("costs must distinguish the lineages that submitted the tasks")
	}
	lineageFees, unassignedFees := 0, 0
	for _, total := range grouped.Totals {
		amount, err := strconv.Atoi(total.Fees)
		if err != nil || amount != 125 {
			t.Fatal("unexpected total for a lineage and currency")
		}
		if total.Lineage == nil {
			unassignedFees += amount
		} else {
			lineageFees += amount
		}
	}
	projectFees, _ := strconv.Atoi(projectCosts.Totals[0].Fees)
	if lineageFees != 250 || lineageFees != projectFees-unassignedFees {
		t.Fatal("lineage totals do not reconcile with the Project total")
	}
	for taskID, lineage := range byTask {
		filtered := readJSON[costReport](t, admin.want(t, 200, "GET", costsPath+scope+"&key_lineage_id="+url.QueryEscape(lineage), nil))
		if len(filtered.Entries) != 1 || filtered.Entries[0].TaskID != taskID ||
			len(filtered.Totals) != 1 || filtered.Totals[0].Fees != "125" {
			t.Fatal("the exact lineage filter must apply to both details and totals")
		}
	}

	t.Run("browser", func(t *testing.T) {
		python := os.Getenv("GATEWAY_TEST_BROWSER_PYTHON")
		if adminDir == "" || python == "" {
			t.Skip("set GATEWAY_TEST_COST_ADMIN_DIR and GATEWAY_TEST_BROWSER_PYTHON")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		command := exec.CommandContext(ctx, python, "testdata/consumer-costs-browser.py",
			base, ga10Project, byTask[taskIDs[0]], byTask[taskIDs[1]])
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("GA14 browser failed at %s", strings.TrimSpace(string(output)))
		}
		t.Log("Cost grouping and filtering passed by keyboard at 1440px and 390px")
	})
}

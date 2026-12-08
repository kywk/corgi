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
	const projectID = "sample-project"
	const agentID = "sample-agent"
	const poolID = "sample-pool"
	const nodeID = "cost-worker"
	const costsPath = "/v1/admin/costs?"
	cfg := governanceTestConfig(t)
	cfg.LeaseTTL = time.Minute
	cfg.Identity = func(r *http.Request) (gateway.Identity, error) {
		if r.Header.Get("X-Corgi-Fixture") == "embedded" {
			return gateway.Identity{Role: gateway.RoleProject, ProjectID: projectID, WorkspaceIDs: []string{workspace}, UserID: owner}, nil
		}
		return gateway.Identity{}, nil
	}
	adminDir := os.Getenv("GATEWAY_TEST_COST_ADMIN_DIR")
	base := governanceTestGateway(t, cfg, adminDir, "ga14-finance")
	h := harness{admin: api{base: base, client: &http.Client{Timeout: 10 * time.Second}}}
	p := h.setUpProject(t, projectID, poolID, []string{workspace}, nil)
	h.createAgent(t, agentID, "none", "", nil, object{"kind": "fixed", "amount_minor": 125, "currency": "TWD"})
	h.assignAgent(t, p, workspace, agentID)
	worker := h.admin
	worker.token = h.issueNode(t, nodeID, poolID, "self_managed", "none", []string{projectID}, nil)
	nodePath := "/v1/nodes/" + nodeID
	worker.want(t, 200, "POST", nodePath+"/register", object{"capabilities": []string{capability}})
	embedded := h.admin
	embedded.headers = map[string]string{"X-Corgi-Fixture": "embedded"}
	consumers := []api{p.consumers[workspace], h.projectKey(t, projectID, workspace), embedded}
	taskIDs := make([]string, 0, len(consumers))
	for i, consumer := range consumers {
		requestID := "sample-task-" + strconv.Itoa(i)
		task := readJSON[struct {
			ID string `json:"task_id"`
		}](t, consumer.want(t, 202, "POST", "/v1/tasks", taskRequest(requestID, workspace, agentID)))
		work := readJSON[struct {
			Assignment struct {
				AttemptID    string `json:"attempt_id"`
				LeaseVersion int64  `json:"lease_version"`
			}
		}](t, worker.want(t, 200, "POST", nodePath+"/claim",
			object{"request_id": requestID, "task_id": task.ID})).Assignment
		worker.want(t, 200, "POST", nodePath+"/attempts/"+work.AttemptID+"/finish", object{
			"lease_version": work.LeaseVersion, "reclaimed": true, "status": "succeeded", "result_ref": "sample/result",
		})
		taskIDs = append(taskIDs, task.ID)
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
	scope := "project_id=" + projectID + "&currency=TWD"
	projectCosts := readJSON[costReport](t, h.admin.want(t, 200, "GET", costsPath+scope, nil))
	if len(projectCosts.Totals) != 1 || projectCosts.Totals[0].Fees != "375" {
		t.Fatal("Project costs must include both consumer Keys and the embedded charge")
	}
	grouped := readJSON[costReport](t, h.admin.want(t, 200, "GET", costsPath+scope+"&group_by=key_lineage", nil))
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
		filtered := readJSON[costReport](t, h.admin.want(t, 200, "GET", costsPath+scope+"&key_lineage_id="+url.QueryEscape(lineage), nil))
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
			base, projectID, byTask[taskIDs[0]], byTask[taskIDs[1]])
		output, err := command.CombinedOutput()
		if err != nil {
			t.Fatalf("GA14 browser failed at %s", strings.TrimSpace(string(output)))
		}
		t.Log("Cost grouping and filtering passed by keyboard at 1440px and 390px")
	})
}

package gateway

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPostgresBudgetAlertModeChange(t *testing.T) {
	app := keyFixture(t)
	for _, workspace := range []string{"one", "two"} {
		project := projectA
		if workspace == "two" {
			project = projectD
		}
		for _, kind := range []string{"budget.warning", "budget.exhausted"} {
			if _, err := app.db.Exec(`INSERT INTO gateway_event_subscriptions (id,url,event_types,workspace_id,project_id,enabled)
				VALUES ($1,'https://example.invalid/events',ARRAY[$2::text],$3,$4,true)`, workspace+"-"+kind, kind, workspace, project); err != nil {
				t.Fatal(err)
			}
		}
	}
	const path = "/v1/admin/workspaces/one/projects/" + projectA + "/cost-budgets/TWD"
	count := func(workspace, kind string) int {
		t.Helper()
		var deliveries int
		if err := app.db.QueryRow(`SELECT count(*) FROM gateway_event_deliveries d JOIN gateway_event_outbox o ON o.id=d.event_id
			WHERE d.subscription_id=$1 AND o.workspace_id=$2  AND o.event_type=$3
				AND convert_from(o.body,'UTF8')::jsonb->>'workspace_id'=$2`, workspace+"-"+kind, workspace, kind).Scan(&deliveries); err != nil {
			t.Fatal(err)
		}
		return deliveries
	}
	settings := map[string]any{"expected_version": 0, "period": "month", "mode": "shadow", "warning_micros": "0", "limit_micros": "0"}
	put := func(path string) {
		body, _ := json.Marshal(settings)
		keyCall(t, app, "root", "PUT", path, string(body), 200)
	}
	put(path)
	if count("one", "budget.warning") != 1 || count("one", "budget.exhausted") != 0 {
		t.Fatal("a shadow limit produced the wrong budget events")
	}
	settings["mode"] = "hard"
	settings["expected_version"] = 1
	put(path)
	settings["expected_version"] = 2
	put(path)
	if count("one", "budget.warning") != 1 || count("one", "budget.exhausted") != 1 {
		t.Fatal("budget mode change did not preserve one event per state")
	}
	var crossed int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_event_deliveries WHERE subscription_id LIKE 'two-%'`).Scan(&crossed); err != nil || crossed != 0 {
		t.Fatalf("budget event crossed Workspace scope (%d deliveries, %v)", crossed, err)
	}
	settings["expected_version"] = 0
	put("/v1/admin/workspaces/two/projects/" + projectD + "/cost-budgets/TWD")
	if count("two", "budget.warning") != 1 || count("two", "budget.exhausted") != 1 {
		t.Fatal("budget event deduplication crossed Workspace scope")
	}
}

func TestPA12CostAlerts(t *testing.T) {
	g := keyFixture(t)
	path, _ := issuePA12(t, g)
	url := "/v1/admin/workspaces/one/projects/" + projectA + "/api-keys/" + strings.TrimPrefix(path, keyPath+"/") + "/cost-alerts/TWD"
	const body = `{"period":"month","warning_micros":"0"}`
	keyCall(t, g, "alice", "PUT", url, body, 200)
	keyCall(t, g, "alice", "POST", path+"/rotate", `{"revision":1}`, 201)
	keyCall(t, g, "alice", "PUT", url, body, 200)
	keyCall(t, g, "alice", "PATCH", path, `{"revision":2,"grants":[`+grantA+`]}`, 200)
	keyCall(t, g, "alice", "PUT", strings.Replace(url, projectA, projectB, 1), body, 404)
	keyCall(t, g, "alice", "DELETE", url, "", 204)
}

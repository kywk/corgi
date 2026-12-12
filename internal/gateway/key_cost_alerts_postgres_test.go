package gateway

import (
	"net/http"
	"testing"
)

func TestPostgresBudgetAlertModeChange(t *testing.T) {
	f := newPostgresFixture(t)
	app := eventTestGateway(t, f.config, newEventTestClock())
	for _, workspace := range []string{"reports", "other"} {
		eventAPI(t, app, http.MethodPost, "/v1/admin/workspaces", "", map[string]any{"id": workspace, "name": workspace}, http.StatusCreated, nil)
		eventAPI(t, app, http.MethodPost, "/v1/admin/workspaces/"+workspace+"/projects", "", map[string]any{
			"id": "alpha", "name": "alpha", "policy": basicPolicy(), "limits": basicPolicy(),
		}, http.StatusCreated, nil)
		for _, kind := range []string{"budget.warning", "budget.exhausted"} {
			if _, err := app.db.Exec(`INSERT INTO gateway_event_subscriptions (id,url,event_types,workspace_id,project_id,enabled)
				VALUES ($1,'https://example.invalid/events',ARRAY[$2::text],$3,'alpha',true)`, workspace+"-"+kind, kind, workspace); err != nil {
				t.Fatal(err)
			}
		}
	}
	const path = "/v1/admin/workspaces/reports/projects/alpha/cost-budgets/TWD"
	count := func(workspace, kind string) int {
		t.Helper()
		var deliveries int
		if err := app.db.QueryRow(`SELECT count(*) FROM gateway_event_deliveries d JOIN gateway_event_outbox o ON o.id=d.event_id
			WHERE d.subscription_id=$1 AND o.workspace_id=$2 AND o.project_id='alpha' AND o.event_type=$3
				AND convert_from(o.body,'UTF8')::jsonb->>'workspace_id'=$2`, workspace+"-"+kind, workspace, kind).Scan(&deliveries); err != nil {
			t.Fatal(err)
		}
		return deliveries
	}
	settings := map[string]any{"expected_version": 0, "period": "month", "mode": "shadow", "warning_micros": "0", "limit_micros": "0"}
	eventAPI(t, app, "PUT", path, "", settings, 200, nil)
	if count("reports", "budget.warning") != 1 || count("reports", "budget.exhausted") != 0 {
		t.Fatal("a shadow limit produced the wrong budget events")
	}
	settings["mode"] = "hard"
	settings["expected_version"] = 1
	eventAPI(t, app, "PUT", path, "", settings, 200, nil)
	settings["expected_version"] = 2
	eventAPI(t, app, "PUT", path, "", settings, 200, nil)
	if count("reports", "budget.warning") != 1 || count("reports", "budget.exhausted") != 1 {
		t.Fatal("budget mode change did not preserve one event per state")
	}
	var crossed int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_event_deliveries WHERE subscription_id LIKE 'other-%'`).Scan(&crossed); err != nil || crossed != 0 {
		t.Fatalf("budget event crossed Workspace scope (%d deliveries, %v)", crossed, err)
	}
	settings["expected_version"] = 0
	eventAPI(t, app, "PUT", "/v1/admin/workspaces/other/projects/alpha/cost-budgets/TWD", "", settings, 200, nil)
	if count("other", "budget.warning") != 1 || count("other", "budget.exhausted") != 1 {
		t.Fatal("budget event deduplication crossed Workspace scope")
	}
}

package gateway

import (
	"testing"
)

func TestPostgresBudgetAlertModeChange(t *testing.T) {
	f := newPostgresFixture(t)
	app := eventTestGateway(t, f.config, newEventTestClock())
	seedEventProject(t, app, "alpha")
	const path = "/v1/admin/projects/alpha/cost-budgets/TWD"
	for _, kind := range []string{"budget.warning", "budget.exhausted"} {
		eventAPI(t, app, "PUT", eventSubscriptionPath+kind, "",
			eventSubscriptionBody("https://example.invalid/events", "alpha", kind, true), 200, nil)
	}
	settings := map[string]string{"period": "month", "mode": "shadow", "warning_micros": "0", "limit_micros": "0"}
	eventAPI(t, app, "PUT", path, "", settings, 200, nil)
	if len(eventDeliveriesFor(t, app, "budget.warning")) != 1 || len(eventDeliveriesFor(t, app, "budget.exhausted")) != 0 {
		t.Fatal("a shadow limit produced the wrong budget events")
	}
	settings["mode"] = "hard"
	eventAPI(t, app, "PUT", path, "", settings, 200, nil)
	eventAPI(t, app, "PUT", path, "", settings, 200, nil)
	if len(eventDeliveriesFor(t, app, "budget.warning")) != 1 || len(eventDeliveriesFor(t, app, "budget.exhausted")) != 1 {
		t.Fatal("budget mode change did not preserve one event per state")
	}
}

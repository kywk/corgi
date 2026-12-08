package gateway

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestPostgresKeyCostAlertMigration052(t *testing.T) {
	f := newPostgresFixture(t)
	clock := newEventTestClock()
	app := eventTestGateway(t, f.config, clock)
	seedEventProject(t, app, "alpha")
	var issued struct{ Key ProjectKey }
	eventAPI(t, app, "POST", "/v1/admin/projects/alpha/keys", "", map[string]any{
		"name": "alert-fixture", "workspace_ids": []string{"reports"},
	}, 201, &issued)
	key := issued.Key
	const subscription = "key-cost-fixture"
	eventAPI(t, app, "PUT", eventSubscriptionPath+subscription, "",
		eventSubscriptionBody("https://example.invalid/events", "alpha", "key.cost_warning", true), 200, nil)
	alerts := "/v1/admin/projects/alpha/keys/" + key.ID + "/cost-alerts/"
	projectAdmin := "project-admin"
	threshold := keyCostAlert{Period: "day", WarningMicros: "1000000"}
	for _, bad := range []any{
		keyCostAlert{Period: "week", WarningMicros: "1"},
		keyCostAlert{Period: "day", WarningMicros: "-1"},
		keyCostAlert{Period: "day", WarningMicros: "1.5"},
		map[string]any{"period": "day", "warning_micros": 1},
		map[string]string{"period": "day", "warning_micros": "1", "limit_micros": "2"},
	} {
		eventAPI(t, app, "PUT", alerts+"TWD", projectAdmin, bad, 400, nil)
	}
	eventAPI(t, app, "PUT", alerts+"twd", projectAdmin, threshold, 400, nil)
	large := keyCostAlert{Period: "month", WarningMicros: strings.Repeat("9", 24)}
	var saved keyCostAlert
	eventAPI(t, app, "PUT", alerts+"JPY", projectAdmin, large, 200, &saved)
	if saved != large {
		t.Fatal("threshold lost decimal precision")
	}
	eventAPI(t, app, "PUT", alerts+"TWD", projectAdmin, threshold, 200, &saved)
	if saved != threshold {
		t.Fatal("stored period and warning differ from request")
	}

	charge := func(id, currency string, amount int, attributed, commit bool) {
		t.Helper()
		tx, err := app.db.BeginTx(context.Background(), nil)
		if err != nil {
			t.Fatal("begin accounting fixture transaction failed")
		}
		defer tx.Rollback()
		var keyID, lineage any
		if attributed {
			keyID, lineage = key.ID, key.LineageID
		}
		if _, err := tx.Exec(`INSERT INTO gateway_tasks (id,project_id,workspace_id,user_id,key_id,key_lineage_id,
			capability,tools,model_id,model_requests,input,background,policy_version,status,idempotency_key,request_hash,created_at,updated_at)
			VALUES ($1,'alpha','reports','fixture',$2,$3,'work','{}','',0,'{}','',1,'succeeded',$1,'',$4,$4)`,
			id, keyID, lineage, clock.now()); err != nil {
			t.Fatal("seed accounting fixture task failed")
		}
		if _, err := tx.Exec(`INSERT INTO gateway_task_charges (task_id,currency,amount_minor,charged_at) VALUES ($1,$2,$3,$4)`,
			id, currency, amount, clock.now()); err != nil {
			t.Fatal("insert task fee failed")
		}
		if commit {
			if err := tx.Commit(); err != nil {
				t.Fatal("commit task fee failed")
			}
		}
	}
	checkDeliveries := func(want int) {
		t.Helper()
		if got := len(eventDeliveriesFor(t, app, subscription)); got != want {
			t.Fatalf("found %d Key warning deliveries, want %d", got, want)
		}
	}
	charge("equals-threshold", "TWD", 1, true, true)
	charge("rolled-back", "TWD", 2, true, false)
	checkDeliveries(0)
	charge("first-crossing", "TWD", 1, true, true)
	checkDeliveries(1)

	migration, err := migrations.ReadFile("migrations/052.sql")
	if err != nil {
		t.Fatal("load migration 052 failed")
	}
	if _, err := app.db.Exec(string(migration)); err != nil {
		t.Fatalf("reapply migration 052 failed: %v", err)
	}
	charge("same-day-after-rerun", "TWD", 2, true, true)
	checkDeliveries(1)

	clock.advance(24 * time.Hour)
	charge("different-currency", "JPY", 2, true, true)
	charge("unattributed", "TWD", 2, false, true)
	checkDeliveries(1)
	charge("next-day", "TWD", 2, true, true)
	checkDeliveries(2)
	eventAPI(t, app, "DELETE", alerts+"TWD", projectAdmin, nil, 204, nil)
	eventAPI(t, app, "PUT", alerts+"TWD", projectAdmin, threshold, 200, nil)
	checkDeliveries(2)
	eventAPI(t, app, "DELETE", alerts+"TWD", projectAdmin, nil, 204, nil)
	eventAPI(t, app, "DELETE", alerts+"TWD", projectAdmin, nil, 204, nil)
	clock.advance(24 * time.Hour)
	charge("removed-threshold", "TWD", 2, true, true)
	checkDeliveries(2)
	eventAPI(t, app, "PUT", alerts+"TWD", projectAdmin, keyCostAlert{Period: "month", WarningMicros: "7000000"}, 200, nil)
	checkDeliveries(3)
}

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

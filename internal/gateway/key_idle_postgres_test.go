package gateway

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

const keyLifecycleTestDay = 24 * time.Hour

func TestPostgresKeyLifecycleGA13Idle(t *testing.T) {
	f, app, clock := keyGovernanceGateway(t)
	f.addAgent(testAgent, "work", routeNone, 0)
	f.assignAgent("alpha", "qa", testAgent)
	frozen := loadKeyGovernanceFixture(t)
	settings := frozen.Settings
	settings.IdleNonProdNotifyDays, settings.IdleNonProdSuspendDays = 2, 4
	settings.IdleProdNotifyDays, settings.IdleProdSuspendDays = 6, 9
	governanceRequest(t, app, 200, "platform", "PUT", governanceSettingsPath, settings)
	start := clock.now()
	idle := f.key("alpha", RoleProject, "qa")
	legacy := f.key("alpha", RoleProject, "qa").Key
	prod := f.key("alpha", RoleProject, "qa").Key
	path := func(id string) string { return "/v1" + rotationKeysPath + "/" + id }
	governanceRequest(t, app, 200, "platform", "PATCH", path(idle.Key.ID), frozen.Backfill.NonProd)
	governanceRequest(t, app, 200, "platform", "PATCH", path(prod.ID), frozen.Backfill.Prod)
	advance := func(elapsed time.Duration) {
		t.Helper()
		clock.advance(start.Add(elapsed).Sub(clock.now()))
		sweepKeyLifecycleForTest(t, app)
	}

	advance(2*keyLifecycleTestDay - time.Second)
	keyLifecycleEvents(t, app, idle.Key.ID, "key.idle", 0)
	advance(2 * keyLifecycleTestDay)
	sweepKeyLifecycleForTest(t, app)
	notice := keyLifecycleEvents(t, app, idle.Key.ID, "key.idle", 1)[0]
	assertIdleNotice(t, notice, nil, start.Add(4*keyLifecycleTestDay))
	keyLifecycleEvents(t, app, prod.ID, "key.idle", 0)
	keyLifecycleEvents(t, app, legacy.ID, "key.idle", 0)

	advance(3 * keyLifecycleTestDay)
	usedAt := clock.now()
	taskID := f.submit(idle.Token, taskInput("reused-after-idle-notice"))
	advance(4 * keyLifecycleTestDay)
	keyLifecycleEvents(t, app, idle.Key.ID, "key.idle", 1)
	keyLifecycleEvents(t, app, idle.Key.ID, "key.suspended", 0)
	advance(5 * keyLifecycleTestDay)
	notice = keyLifecycleEvents(t, app, idle.Key.ID, "key.idle", 2)[1]
	assertIdleNotice(t, notice, &usedAt, usedAt.Add(4*keyLifecycleTestDay))
	advance(6 * keyLifecycleTestDay)
	for _, key := range []ProjectKey{prod, legacy} {
		notice := keyLifecycleEvents(t, app, key.ID, "key.idle", 1)[0]
		assertIdleNotice(t, notice, nil, start.Add(9*keyLifecycleTestDay))
	}
	advance(7 * keyLifecycleTestDay)
	suspension := keyLifecycleEvents(t, app, idle.Key.ID, "key.suspended", 1)[0]
	if string(suspension["reason_code"]) != `"idle"` {
		t.Fatal("idle suspension reason differs from the event contract")
	}
	checkFault(t, f.want(401, "GET", "/tasks/"+taskID, idle.Token, "alice", nil), "credential_suspended")
	key := listedRotationKey(f, idle.Key.ID)
	if key.Status != "suspended" || key.LastUsedAt == nil || !key.LastUsedAt.Equal(usedAt) {
		t.Fatal("idle suspension must deny new requests and preserve the last use")
	}
	var audits int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_audit WHERE action='key.suspend' AND reason_code='idle'
		AND actor_kind='system' AND workspace_id='qa' AND credential_id=$1`, key.ID).Scan(&audits); err != nil || audits != 1 {
		t.Fatal("idle suspension is missing its scoped system audit")
	}
	governanceRequest(t, app, 200, "platform", "POST", path(key.ID)+"/resume", map[string]string{"reason": "Resume inactivity fixture"})
	sweepKeyLifecycleForTest(t, app)
	keyLifecycleEvents(t, app, key.ID, "key.suspended", 1)
	f.task(idle.Token, taskID)
	advance(9 * keyLifecycleTestDay)
	keyLifecycleEvents(t, app, key.ID, "key.idle", 3)
	advance(11 * keyLifecycleTestDay)
	keyLifecycleEvents(t, app, key.ID, "key.suspended", 2)
}

func TestPostgresKeyLifecycleGA13Expiry(t *testing.T) {
	f, app, clock := keyGovernanceGateway(t)
	_, peer := startConsumerLineageFixture(f, AdminConfig{}, clock.now)
	start := clock.now()
	expires := start.Add(40 * keyLifecycleTestDay)
	issue := func(at time.Time) ProjectKey {
		t.Helper()
		body := map[string]any{"name": "Expiry milestone fixture", "workspace_ids": []string{"qa"}, "expires_at": at}
		return governanceKeyResult(t, governanceRequest(t, app, 201, "project", "POST", "/v1"+rotationKeysPath, body))
	}
	key := issue(expires)
	path := "/v1" + rotationKeysPath + "/" + key.ID
	governanceRequest(t, app, 200, "platform", "POST", path+"/suspend", map[string]string{"reason": "Paused while expiry reminders continue"})
	revoked := issue(expires)
	governanceRequest(t, app, 204, "platform", "DELETE", "/v1"+rotationKeysPath+"/"+revoked.ID, nil)
	short := issue(start.Add(4 * keyLifecycleTestDay))
	expired := issue(start.Add(time.Minute))
	for index, days := range []int{30, 7, 1} {
		threshold := expires.AddDate(0, 0, -days)
		clock.advance(threshold.Add(-time.Second).Sub(clock.now()))
		sweepKeyLifecycleForTest(t, app)
		keyLifecycleEvents(t, app, key.ID, "key.expiring", index)
		clock.advance(time.Second)
		done := make(chan error, 2)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		for _, instance := range []*Gateway{app, peer} {
			go func() { done <- instance.sweepKeyLifecycle(ctx) }()
		}
		first, second := <-done, <-done
		cancel()
		if first != nil || second != nil {
			t.Fatal("concurrent expiry scans failed")
		}
		data := keyLifecycleEvents(t, app, key.ID, "key.expiring", index+1)[index]
		if len(data) != 1 || string(data["expires_at"]) != `"`+expires.Format(time.RFC3339)+`"` {
			t.Fatal("unexpected expiry reminder payload")
		}
	}
	clock.advance(expires.Sub(clock.now()))
	sweepKeyLifecycleForTest(t, peer)
	keyLifecycleEvents(t, app, key.ID, "key.expiring", 3)
	for _, key := range []ProjectKey{short, expired, revoked} {
		keyLifecycleEvents(t, app, key.ID, "key.expiring", 0)
	}

	// A Key issued within the 7-day window only generates that milestone.
	short = issue(clock.now().Add(4 * keyLifecycleTestDay))
	ctx := context.Background()
	plan, err := previewKeyLifecycle(ctx, app.db, clock.now)
	want := []KeyLifecycleAction{{ProjectID: short.ProjectID, KeyID: short.ID, Action: "key.expiring", DaysBeforeExpiry: 7}}
	if err != nil || !reflect.DeepEqual(plan, want) {
		t.Fatal("short-lived Keys should enter at the current reminder window")
	}
	sweepKeyLifecycleForTest(t, app)
	sweepKeyLifecycleForTest(t, peer)
	keyLifecycleEvents(t, app, short.ID, "key.expiring", 1)
}

func TestPostgresKeyLifecycleGA13DryRunAndMigration059(t *testing.T) {
	f, app, clock := keyGovernanceGateway(t)
	key := f.key("alpha", RoleProject, "qa").Key
	clock.advance(120 * keyLifecycleTestDay)
	ctx := context.Background()
	want := []KeyLifecycleAction{
		{ProjectID: key.ProjectID, KeyID: key.ID, Action: "key.idle"},
		{ProjectID: key.ProjectID, KeyID: key.ID, Action: "key.suspended"},
	}
	checkDryRun := func() {
		t.Helper()
		var auditBefore, auditAfter int
		if err := app.db.QueryRow(`SELECT count(*) FROM gateway_audit`).Scan(&auditBefore); err != nil {
			t.Fatal("count audit entries before dry-run")
		}
		for range 2 {
			plan, err := previewKeyLifecycle(ctx, app.db, clock.now)
			if err != nil || !reflect.DeepEqual(plan, want) {
				t.Fatal("dry-run must list both pending actions in application order")
			}
		}
		var suspendedAt, lastUsedAt *time.Time
		var actions, events, deliveries int
		err := app.db.QueryRow(`SELECT suspended_at,last_used_at,
			(SELECT count(*) FROM gateway_key_lifecycle_actions),(SELECT count(*) FROM gateway_event_outbox),
			(SELECT count(*) FROM gateway_event_deliveries),(SELECT count(*) FROM gateway_audit) FROM gateway_keys WHERE id=$1`, key.ID).
			Scan(&suspendedAt, &lastUsedAt, &actions, &events, &deliveries, &auditAfter)
		if err != nil || suspendedAt != nil || lastUsedAt != nil || actions != 0 || events != 0 || deliveries != 0 || auditAfter != auditBefore {
			t.Fatal("dry-run changed persisted state")
		}
	}
	checkDryRun()
	if _, err := app.db.Exec(`ALTER TABLE gateway_event_outbox ADD CONSTRAINT fixture_outbox_failure CHECK (event_type <> 'key.suspended')`); err != nil {
		t.Fatal("inject outbox failure")
	}
	if err := app.sweepKeyLifecycle(ctx); err == nil {
		t.Fatal("a failed outbox write must abort the sweep")
	}
	checkDryRun()
	if _, err := app.db.Exec(`ALTER TABLE gateway_event_outbox DROP CONSTRAINT fixture_outbox_failure`); err != nil {
		t.Fatal("restore outbox writes")
	}
	sweepKeyLifecycleForTest(t, app)
	migration, err := migrations.ReadFile("migrations/059.sql")
	if err != nil {
		t.Fatal("read migration 059")
	}
	for range 2 {
		if _, err := app.db.Exec(string(migration)); err != nil {
			t.Fatal("replay migration 059")
		}
	}
	var actions int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_key_lifecycle_actions WHERE key_id=$1`, key.ID).Scan(&actions); err != nil || actions != 2 {
		t.Fatal("migration replay must preserve both action records")
	}
	plan, err := previewKeyLifecycle(ctx, app.db, clock.now)
	if err != nil || len(plan) != 0 {
		t.Fatal("applied actions should leave the next dry-run empty")
	}
	keyLifecycleEvents(t, app, key.ID, "key.idle", 1)
	keyLifecycleEvents(t, app, key.ID, "key.suspended", 1)
}

func sweepKeyLifecycleForTest(t *testing.T, app *Gateway) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := app.sweepKeyLifecycle(ctx); err != nil {
		t.Fatalf("Key lifecycle sweep failed: %v", err)
	}
}

func keyLifecycleEvents(t *testing.T, app *Gateway, id, eventType string, want int) []map[string]json.RawMessage {
	t.Helper()
	rows, err := app.db.Query(`SELECT body FROM gateway_event_outbox WHERE event_type=$1
		AND convert_from(body, 'UTF8')::jsonb #>> '{subject,id}'=$2
		ORDER BY (convert_from(body, 'UTF8')::jsonb->>'occurred_at')::timestamptz`, eventType, id)
	if err != nil {
		t.Fatal("query Key lifecycle events")
	}
	events, err := collect(rows, func(row scanner) (map[string]json.RawMessage, error) {
		var raw []byte
		var event struct{ Data map[string]json.RawMessage }
		if err := row.Scan(&raw); err != nil {
			return nil, err
		}
		err := json.Unmarshal(raw, &event)
		return event.Data, err
	})
	if err != nil || len(events) != want {
		t.Fatalf("%s event count = %d, want %d", eventType, len(events), want)
	}
	return events
}

func assertIdleNotice(t *testing.T, data map[string]json.RawMessage, lastUsedAt *time.Time, suspendAt time.Time) {
	t.Helper()
	lastUse, _ := json.Marshal(lastUsedAt)
	suspension, _ := json.Marshal(suspendAt)
	if len(data) != 2 || string(data["last_used_at"]) != string(lastUse) || string(data["suspend_at"]) != string(suspension) {
		t.Fatal("unexpected idle notification payload")
	}
}

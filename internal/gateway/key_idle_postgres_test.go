package gateway

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"
)

const keyLifecycleTestDay = 24 * time.Hour

func keyLifecycleGateway(t *testing.T) (fixture, *Gateway, *eventTestClock) {
	t.Helper()
	f := newPostgresFixture(t)
	f.config.HeartbeatInterval = time.Hour
	f.config.LeaseTTL = 3 * time.Hour
	clock := newEventTestClock()
	f, app := startConsumerLineageFixture(f, AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		id := r.Header.Get("X-Fixture-Actor")
		switch id {
		case "platform":
			return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Assignments: []RoleAssignment{{Role: workbenchSuperadmin}}}, nil
		case "project":
			return AdminIdentity{Actor: Actor{Kind: "human", ID: id}, Assignments: []RoleAssignment{{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}}}, nil
		default:
			return AdminIdentity{}, nil
		}
	}}, clock.now)
	p := basicPolicy()
	f.project("alpha", p, p, "qa")
	return f, app, clock
}

func TestPostgresKeyLifecycleGA13Idle(t *testing.T) {
	f, app, clock := keyLifecycleGateway(t)
	f.seedGovernanceAgent(app.db, "alpha")
	frozen := loadKeyGovernanceFixture(t)
	expected := frozen.Settings
	settings := expected
	settings.IdleNonProdNotifyDays, settings.IdleNonProdSuspendDays = 2, 4
	settings.IdleProdNotifyDays, settings.IdleProdSuspendDays = 6, 9
	governanceRequest(t, app, 200, "platform", "PUT", governanceSettingsPath, governanceSettingsUpdate{expected, settings})
	start := clock.now()
	idle := f.scopeKey("alpha", "qa")
	prod := issueReviewProdKey(t, app, "alpha", "qa", "project", "platform").Key
	path := func(id string) string { return "/v1" + rotationKeysPath + "/" + id }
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

	advance(3 * keyLifecycleTestDay)
	usedAt := clock.now()
	taskID := seedGovernedTask(t, app, idle.Key, governedTask("reused-after-idle-notice"), nil)
	f.task(idle.Token, taskID)
	advance(4 * keyLifecycleTestDay)
	keyLifecycleEvents(t, app, idle.Key.ID, "key.idle", 1)
	keyLifecycleEvents(t, app, idle.Key.ID, "key.suspended", 0)
	advance(5 * keyLifecycleTestDay)
	notice = keyLifecycleEvents(t, app, idle.Key.ID, "key.idle", 2)[1]
	assertIdleNotice(t, notice, &usedAt, usedAt.Add(4*keyLifecycleTestDay))
	advance(6 * keyLifecycleTestDay)
	notice = keyLifecycleEvents(t, app, prod.ID, "key.idle", 1)[0]
	assertIdleNotice(t, notice, nil, start.Add(9*keyLifecycleTestDay))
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
		AND actor_kind='system' AND workspace_id='alpha' AND project_id='qa' AND credential_id=$1`, key.ID).Scan(&audits); err != nil || audits != 1 {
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
	expected := loadKeyGovernanceFixture(t).Settings
	settings := expected
	settings.NonProdMaxDays = 60
	governanceRequest(t, app, 200, "platform", "PUT", governanceSettingsPath, governanceSettingsUpdate{expected, settings})
	issue := func(at time.Time) ProjectKey {
		t.Helper()
		return f.scopeKey("alpha", "qa", func(m map[string]any) {
			m["name"] = "Expiry milestone fixture"
			m["expires_at"] = at
		}).Key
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
	want := []KeyLifecycleAction{{WorkspaceID: short.WorkspaceID, ProjectID: short.ProjectID, KeyID: short.ID, Action: "key.expiring", DaysBeforeExpiry: 7}}
	if err != nil || !reflect.DeepEqual(plan, want) {
		t.Fatal("short-lived Keys should enter at the current reminder window")
	}
	sweepKeyLifecycleForTest(t, app)
	sweepKeyLifecycleForTest(t, peer)
	keyLifecycleEvents(t, app, short.ID, "key.expiring", 1)
}

func TestPostgresKeyLifecycleGA13DryRun(t *testing.T) {
	f, app, clock := keyLifecycleGateway(t)
	expected := loadKeyGovernanceFixture(t).Settings
	settings := expected
	settings.IdleNonProdNotifyDays, settings.IdleNonProdSuspendDays = 2, 4
	governanceRequest(t, app, 200, "platform", "PUT", governanceSettingsPath, governanceSettingsUpdate{expected, settings})
	start := clock.now()
	short := f.scopeKey("alpha", "qa", func(m map[string]any) {
		m["name"] = "Dry run key"
		m["expires_at"] = start.Add(5 * keyLifecycleTestDay)
	}).Key

	clock.advance(4 * keyLifecycleTestDay)
	ctx := context.Background()
	plan, err := previewKeyLifecycle(ctx, app.db, clock.now)
	want := []KeyLifecycleAction{
		{WorkspaceID: "alpha", ProjectID: "qa", KeyID: short.ID, Action: "key.idle"},
		{WorkspaceID: "alpha", ProjectID: "qa", KeyID: short.ID, Action: "key.expiring", DaysBeforeExpiry: 1},
		{WorkspaceID: "alpha", ProjectID: "qa", KeyID: short.ID, Action: "key.suspended"},
	}
	if err != nil || !reflect.DeepEqual(plan, want) {
		t.Fatalf("dry-run plan = %+v, err=%v; want %+v", plan, err, want)
	}
	// Dry run must leave state, lifecycle records, and outbox unchanged.
	var actionsCount, outboxCount int
	if err := app.db.QueryRow(`SELECT (SELECT count(*) FROM gateway_key_lifecycle_actions), (SELECT count(*) FROM gateway_event_outbox)`).
		Scan(&actionsCount, &outboxCount); err != nil || actionsCount != 0 || outboxCount != 0 {
		t.Fatalf("dry run modified persistence: actions=%d outbox=%d", actionsCount, outboxCount)
	}
	expectSuspensionView(t, listedRotationKey(f, short.ID), "active", "")

	// Outbox write failure must roll back suspension and recorded actions atomically.
	if _, err := app.db.Exec(`ALTER TABLE gateway_event_outbox ADD CONSTRAINT fixture_lifecycle_fail CHECK (event_type<>'key.suspended')`); err != nil {
		t.Fatal("install outbox failure constraint")
	}
	if err := app.sweepKeyLifecycle(ctx); err == nil {
		t.Fatal("expected lifecycle sweep failure on blocked outbox")
	}
	expectSuspensionView(t, listedRotationKey(f, short.ID), "active", "")
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_key_lifecycle_actions`).Scan(&actionsCount); err != nil || actionsCount != 0 {
		t.Fatalf("failed sweep retained %d lifecycle actions", actionsCount)
	}
	if _, err := app.db.Exec(`ALTER TABLE gateway_event_outbox DROP CONSTRAINT fixture_lifecycle_fail`); err != nil {
		t.Fatal("drop outbox failure constraint")
	}

	sweepKeyLifecycleForTest(t, app)
	expectSuspensionView(t, listedRotationKey(f, short.ID), "suspended", keyIdleReason)
	afterPlan, err := previewKeyLifecycle(ctx, app.db, clock.now)
	if err != nil || len(afterPlan) != 0 {
		t.Fatalf("expected empty plan after sweep, got %+v (err=%v)", afterPlan, err)
	}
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

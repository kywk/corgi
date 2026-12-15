package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	receiver "github.com/whippet/corgi/examples/event-receiver"
)

const eventSubscriptionPath = "/v1/admin/event-subscriptions/"
const eventDeliveryPath = "/v1/admin/event-deliveries/"

type eventTestClock struct{ nanos atomic.Int64 }

func newEventTestClock() *eventTestClock {
	clock := new(eventTestClock)
	clock.nanos.Store(time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC).UnixNano())
	return clock
}

func (c *eventTestClock) now() time.Time { return time.Unix(0, c.nanos.Load()).UTC() }

func (c *eventTestClock) advance(d time.Duration) { c.nanos.Add(int64(d)) }

func eventTestGateway(t *testing.T, cfg Config, clock *eventTestClock) *Gateway {
	t.Helper()
	cfg.BootstrapToken = ""
	admin := AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		grant := RoleAssignment{Role: workbenchSuperadmin}
		if r.Header.Get("X-Fixture-Scope") == "workspace-admin" {
			grant = RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "reports"}}
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "event-fixture"}, Assignments: []RoleAssignment{grant}}, nil
	}}
	app, err := open(WithEventLoopbackHTTP(context.Background()), cfg, admin, true, clock.now)
	if err != nil {
		t.Fatal("open event Gateway failed")
	}
	// Drive the same worker step directly so test time controls every retry.
	app.stop()
	app.background.Wait()
	t.Cleanup(func() { app.Close() })
	return app
}

func eventAPI(t *testing.T, app *Gateway, method, path, scope string, body any, want int, result any) {
	t.Helper()
	var input []byte
	if body != nil {
		var err error
		input, err = json.Marshal(body)
		if err != nil {
			t.Fatal("encode event request failed")
		}
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(input))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Fixture-Scope", scope)
	out := httptest.NewRecorder()
	app.ServeHTTP(out, req)
	if out.Code != want {
		t.Fatalf("%s %s returned %d, want %d", method, path, out.Code, want)
	}
	if out.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("admin response is cacheable")
	}
	if result != nil && json.Unmarshal(out.Body.Bytes(), result) != nil {
		t.Fatal("decode event response failed")
	}
}

func eventSubscriptionBody(url string, scope Scope, eventTypes ...string) map[string]any {
	body := map[string]any{"url": url, "event_types": eventTypes, "enabled": true}
	if scope.WorkspaceID != "" {
		body["workspace_id"] = scope.WorkspaceID
	}
	if scope.ProjectID != "" {
		body["project_id"] = scope.ProjectID
	}
	return body
}

func eventDeliveriesFor(t *testing.T, app *Gateway, subscription string) []eventDelivery {
	t.Helper()
	var result struct{ Deliveries []eventDelivery }
	eventAPI(t, app, http.MethodGet, eventSubscriptionPath+subscription+"/deliveries", "", nil, 200, &result)
	return result.Deliveries
}

func testEmitEvent(t *testing.T, app *Gateway, scope Scope, commit bool) {
	t.Helper()
	ctx := context.Background()
	tx, now, err := app.transaction(ctx)
	if err != nil {
		t.Fatal("begin fixture transaction failed")
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: app}
	if err := op.emit(governanceEvent{Type: "key.revoked", Scope: scope,
		Subject: eventSubject{Kind: "key", ID: "key-fixture"}, Data: map[string]string{"reason_code": "revoked"}}); err != nil {
		t.Fatal("emit fixture event failed")
	}
	if commit {
		if err := op.commit(); err != nil {
			t.Fatal("commit fixture event failed")
		}
	}
}

type receivedEvent struct {
	header http.Header
	body   []byte
}

func assertEventSignature(t *testing.T, event receivedEvent, now time.Time, key string, want bool) {
	t.Helper()
	_, valid := receiver.Verify(event.header, event.body, now, [][]byte{[]byte(key)})
	if valid != want {
		t.Fatal("unexpected verification result for signing key")
	}
}

type eventRoundTrip func(*http.Request) (*http.Response, error)

func (f eventRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPostgresEventDeliveryBackoff(t *testing.T) {
	fixture := newPostgresFixture(t)
	clock := newEventTestClock()
	app := eventTestGateway(t, fixture.config, clock)
	const id = "retry-receiver"
	eventAPI(t, app, http.MethodPut, eventSubscriptionPath+id, "", eventSubscriptionBody("https://receiver.example.invalid/events", Scope{}, "key.revoked"), 200, nil)
	testEmitEvent(t, app, Scope{WorkspaceID: "reports", ProjectID: fixtureAlpha}, true)

	attempts := 0
	willRecover := false
	client := newEventHTTPClient()
	if client.Timeout != 10*time.Second {
		t.Fatal("unexpected delivery deadline")
	}
	client.Transport = eventRoundTrip(func(*http.Request) (*http.Response, error) {
		attempts++
		if attempts == 1 {
			return nil, context.DeadlineExceeded
		}
		status := http.StatusServiceUnavailable
		if willRecover {
			status = http.StatusAccepted
		}
		return &http.Response{StatusCode: status, Body: http.NoBody}, nil
	})
	outlet := eventOutlet{app, client, false}
	ctx := context.Background()
	first := clock.now()
	intervals := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute,
		16 * time.Minute, 32 * time.Minute, time.Hour}
	for i, delay := range intervals {
		if processed, err := outlet.deliverNext(ctx); err != nil || !processed {
			t.Fatalf("attempt %d was not processed", i+1)
		}
		delivery := eventDeliveriesFor(t, app, id)[0]
		if delivery.Status != eventPending || delivery.Attempts != i+1 || delivery.NextAttemptAt == nil ||
			!delivery.NextAttemptAt.Equal(clock.now().Add(delay)) {
			t.Fatalf("incorrect backoff at attempt %d", i+1)
		}
		if i == 0 && delivery.LastStatus != nil || i > 0 && (delivery.LastStatus == nil || *delivery.LastStatus != 503) {
			t.Fatal("incorrect last HTTP status")
		}
		clock.advance(delay - time.Second)
		if processed, err := outlet.deliverNext(ctx); err != nil || processed {
			t.Fatal("delivery was claimed before its due time")
		}
		clock.advance(time.Second)
	}
	deadline := first.Add(eventRetryWindow)
	clock.advance(deadline.Add(-time.Second).Sub(clock.now()))
	if processed, err := outlet.deliverNext(ctx); err != nil || !processed {
		t.Fatal("last retry before cutoff failed")
	}
	delivery := eventDeliveriesFor(t, app, id)[0]
	if delivery.NextAttemptAt == nil || !delivery.NextAttemptAt.Equal(deadline) {
		t.Fatal("next retry was not capped at the deadline")
	}
	checkEventMetrics(t, app, "gateway_event_outbox_pending 1", `gateway_event_deliveries_total{result="retry"} 9`)
	clock.advance(time.Second)
	if processed, err := outlet.deliverNext(ctx); err != nil || !processed || attempts != 9 {
		t.Fatal("outlet did not mark the delivery dead without a further request")
	}
	dead := eventDeliveriesFor(t, app, id)[0]
	if dead.Status != eventDead || dead.NextAttemptAt != nil || dead.EventID != delivery.EventID {
		t.Fatal("delivery expiry was not persisted")
	}
	checkEventMetrics(t, app, "gateway_event_outbox_pending 0", `gateway_event_deliveries_total{result="dead"} 1`)

	eventAPI(t, app, http.MethodPost, eventDeliveryPath+dead.ID+"/redeliver", "", nil, 202, nil)
	if processed, err := outlet.deliverNext(ctx); err != nil || !processed {
		t.Fatal("manual retry was not scheduled")
	}
	retry := eventDeliveriesFor(t, app, id)[0]
	if retry.Attempts != 10 || retry.NextAttemptAt == nil || !retry.NextAttemptAt.Equal(clock.now().Add(30*time.Second)) {
		t.Fatal("manual redelivery did not reset the backoff window")
	}
	willRecover = true
	clock.advance(30 * time.Second)
	if processed, err := outlet.deliverNext(ctx); err != nil || !processed {
		t.Fatal("recovered receiver did not get the backlog")
	}
	recovered := eventDeliveriesFor(t, app, id)[0]
	if recovered.EventID != dead.EventID || recovered.Status != eventDelivered || recovered.Attempts != 11 {
		t.Fatal("recovered delivery did not preserve its identity")
	}
	checkEventMetrics(t, app, "gateway_event_outbox_pending 0", `gateway_event_deliveries_total{result="delivered"} 1`)
}

func TestPostgresEventDeliveryTenMinuteOutage(t *testing.T) {
	fixture := newPostgresFixture(t)
	clock := newEventTestClock()
	app := eventTestGateway(t, fixture.config, clock)
	const id = "outage-receiver"
	eventAPI(t, app, http.MethodPut, eventSubscriptionPath+id, "", eventSubscriptionBody("https://receiver.example.invalid/events", Scope{}, "key.revoked"), 200, nil)
	testEmitEvent(t, app, Scope{WorkspaceID: "reports", ProjectID: fixtureAlpha}, true)
	event := eventDeliveriesFor(t, app, id)[0]

	online := false
	client := newEventHTTPClient()
	client.Transport = eventRoundTrip(func(*http.Request) (*http.Response, error) {
		if !online {
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: http.StatusAccepted, Body: http.NoBody}, nil
	})
	outlet := eventOutlet{app, client, false}
	ctx := context.Background()
	started := clock.now()
	for _, seconds := range []int{0, 30, 90, 210, 450} {
		clock.advance(started.Add(time.Duration(seconds) * time.Second).Sub(clock.now()))
		if processed, err := outlet.deliverNext(ctx); err != nil || !processed {
			t.Fatal("outlet did not attempt delivery during the outage")
		}
	}
	online = true
	clock.advance(started.Add(10 * time.Minute).Sub(clock.now()))
	if processed, err := outlet.deliverNext(ctx); err != nil || processed {
		t.Fatal("outlet attempted delivery before the next scheduled retry")
	}
	clock.advance(started.Add(930 * time.Second).Sub(clock.now()))
	if processed, err := outlet.deliverNext(ctx); err != nil || !processed {
		t.Fatal("outlet did not retry after the receiver recovered")
	}
	delivered := eventDeliveriesFor(t, app, id)[0]
	if delivered.EventID != event.EventID || delivered.Status != eventDelivered || delivered.Attempts != 6 {
		t.Fatal("the original event did not reach the receiver after the outage")
	}
}

func checkEventMetrics(t *testing.T, app *Gateway, expected ...string) {
	t.Helper()
	out := httptest.NewRecorder()
	app.MetricsHandler().ServeHTTP(out, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	for _, line := range expected {
		if !strings.Contains(out.Body.String(), line+"\n") {
			t.Fatalf("missing expected metric: %s", line)
		}
	}
	if strings.Contains(out.Body.String(), "key_id=") || strings.Contains(out.Body.String(), "lineage_id=") {
		t.Fatal("event metrics exposed a high-cardinality label")
	}
}

func TestEventURLPolicy(t *testing.T) {
	for _, endpoint := range []string{"http://receiver.example.invalid", "//receiver.example.invalid", "https://", "file:///events"} {
		if validEventURL(endpoint, true) {
			t.Fatal("unsupported event URL was accepted")
		}
	}
	for _, loopback := range []string{"http://127.0.0.1:8090/events", "http://[::1]/events"} {
		if validEventURL(loopback, false) || !validEventURL(loopback, true) {
			t.Fatal("HTTP loopback did not require explicit opt-in")
		}
	}
	if !validEventURL("https://receiver.example.invalid/events", false) {
		t.Fatal("HTTPS endpoint was rejected")
	}
}

func TestPostgresEventSubscriptionScope(t *testing.T) {
	f := newPostgresFixture(t)
	clock := newEventTestClock()
	app := eventTestGateway(t, f.config, clock)
	project := Scope{WorkspaceID: "reports", ProjectID: fixtureAlpha}
	workspace := Scope{WorkspaceID: project.WorkspaceID}
	other := Scope{WorkspaceID: "other", ProjectID: project.ProjectID}
	seedScope(t, app.db, project.WorkspaceID, project.ProjectID)
	seedScope(t, app.db, other.WorkspaceID, other.ProjectID)
	const endpoint = "https://receiver.example.invalid/events"
	subscribe := func(id string, scope Scope, want int) eventSubscription {
		t.Helper()
		var out eventSubscription
		body := eventSubscriptionBody(endpoint, scope, "key.revoked", "budget.warning", "key.cost_warning")
		eventAPI(t, app, http.MethodPut, eventSubscriptionPath+id, "", body, want, &out)
		return out
	}
	eventAPI(t, app, http.MethodPut, eventSubscriptionPath+"forbidden", "workspace-admin",
		eventSubscriptionBody(endpoint, workspace, "key.revoked"), 403, nil)
	subscribe("missing-workspace", Scope{ProjectID: project.ProjectID}, 400)
	subscribe("unknown-project", Scope{WorkspaceID: project.WorkspaceID, ProjectID: fixtureMissing}, 404)

	projectSub := subscribe("project", project, 200)
	workspaceSub := subscribe("workspace", workspace, 200)
	otherSub := subscribe("other", other, 200)
	if projectSub.WorkspaceID == nil || *projectSub.WorkspaceID != project.WorkspaceID || projectSub.ProjectID == nil ||
		*projectSub.ProjectID != project.ProjectID || workspaceSub.WorkspaceID == nil ||
		*workspaceSub.WorkspaceID != workspace.WorkspaceID || workspaceSub.ProjectID != nil {
		t.Fatal("subscription response did not contain its Workspace/Project scope")
	}
	testEmitEvent(t, app, project, false)
	var outbox int
	if err := app.db.QueryRow(`SELECT count(*) FROM gateway_event_outbox`).Scan(&outbox); err != nil || outbox != 0 {
		t.Fatalf("rolled-back emit left %d outbox rows (%v)", outbox, err)
	}
	testEmitEvent(t, app, project, true)
	testEmitEvent(t, app, workspace, true)
	for _, kind := range []string{"budget.warning", "key.cost_warning"} {
		var lineage *string
		if kind == "key.cost_warning" {
			id := "key-lineage-fixture"
			lineage = &id
		}
		ea3Exec(t, app.db, `SELECT gateway_enqueue_cost_alert($1,$2,$2,$3,'TWD','day',$4,$5,$4,1,'2')`,
			project.WorkspaceID, project.ProjectID, lineage, clock.now(), kind)
	}
	projectEvents := eventDeliveriesFor(t, app, projectSub.ID)
	if len(projectEvents) != 3 || len(eventDeliveriesFor(t, app, workspaceSub.ID)) != 4 || len(eventDeliveriesFor(t, app, otherSub.ID)) != 0 {
		t.Fatal("outbox fan-out did not respect the subscription scope")
	}
	if updated := subscribe(projectSub.ID, other, 200); updated.Secret != "" {
		t.Fatal("updating a subscription returned its signing key")
	}
	if len(eventDeliveriesFor(t, app, projectSub.ID)) != 0 {
		t.Fatal("updated subscription listed deliveries from its previous Workspace")
	}
	eventAPI(t, app, http.MethodPost, eventDeliveryPath+projectEvents[0].ID+"/redeliver", "", nil, 404, nil)

	var rotation struct{ Secret string }
	eventAPI(t, app, http.MethodPost, eventSubscriptionPath+workspaceSub.ID+"/rotate-secret", "", nil, 200, &rotation)
	var sent []receivedEvent
	client := newEventHTTPClient()
	client.Transport = eventRoundTrip(func(r *http.Request) (*http.Response, error) {
		var body bytes.Buffer
		if _, err := body.ReadFrom(r.Body); err != nil {
			return nil, err
		}
		sent = append(sent, receivedEvent{header: r.Header.Clone(), body: body.Bytes()})
		return &http.Response{StatusCode: http.StatusNoContent, Body: http.NoBody}, nil
	})
	outlet := eventOutlet{app, client, false}
	for range 4 {
		if processed, err := outlet.deliverNext(context.Background()); err != nil || !processed {
			t.Fatalf("could not deliver a matching Workspace event (%v)", err)
		}
	}
	if processed, err := outlet.deliverNext(context.Background()); err != nil || processed || len(sent) != 4 {
		t.Fatalf("outlet claimed an event outside its new Workspace (%v)", err)
	}
	for _, event := range sent {
		assertEventSignature(t, event, clock.now(), workspaceSub.Secret, true)
		assertEventSignature(t, event, clock.now(), rotation.Secret, true)
		var envelope governanceEvent
		if err := json.Unmarshal(event.body, &envelope); err != nil || envelope.WorkspaceID != workspace.WorkspaceID {
			t.Fatal("delivered envelope has the wrong Workspace")
		}
	}
	clock.advance(eventSecretOverlap)
	delivered := eventDeliveriesFor(t, app, workspaceSub.ID)[0]
	eventAPI(t, app, http.MethodPost, eventDeliveryPath+delivered.ID+"/redeliver", "", nil, 202, nil)
	if processed, err := outlet.deliverNext(context.Background()); err != nil || !processed || len(sent) != 5 {
		t.Fatalf("manual redelivery after signing key overlap failed (%v)", err)
	}
	replay := sent[4]
	assertEventSignature(t, replay, clock.now(), workspaceSub.Secret, false)
	assertEventSignature(t, replay, clock.now(), rotation.Secret, true)
	for _, original := range sent[:4] {
		if original.header.Get("X-Gateway-Event-ID") != delivered.EventID {
			continue
		}
		if replay.header.Get("X-Gateway-Event-ID") != delivered.EventID || !bytes.Equal(replay.body, original.body) ||
			replay.header.Get("X-Gateway-Event-Timestamp") == original.header.Get("X-Gateway-Event-Timestamp") {
			t.Fatal("manual redelivery changed the event or reused the old delivery time")
		}
		return
	}
	t.Fatal("no original delivery matched the event selected for manual redelivery")
}

func TestHostAdminIdentityCopiesAssignments(t *testing.T) {
	shared := []RoleAssignment{{Role: workbenchSuperadmin}}
	app := Gateway{adminIdentity: func(*http.Request) (AdminIdentity, error) {
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "fixture-host"}, Assignments: shared}, nil
	}}
	got, err := app.hostIdentity(httptest.NewRequest(http.MethodGet, "/v1/admin/audit", nil), workbenchAuditRead)
	if err != nil || len(got.Assignments) != 1 || got.Assignments[0].ID == "" || got.Assignments[0].Revision != 1 {
		t.Fatalf("host assignment defaults were not applied (%v)", err)
	}
	if shared[0].ID != "" || shared[0].Revision != 0 {
		t.Fatal("Gateway changed the callback's shared assignment")
	}
}

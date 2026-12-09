package gateway

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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
	cfg.AdminToken, cfg.Identity = "", nil
	admin := AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		grant := Grant{Role: RolePlatformAdmin}
		switch r.Header.Get("X-Fixture-Scope") {
		case "alpha":
			grant.Scope.ProjectID = "alpha"
		case "project-admin":
			grant = Grant{Role: RoleProjectAdmin, Scope: Scope{ProjectID: "alpha"}}
		}
		return AdminIdentity{Actor: Actor{Kind: "human", ID: "event-fixture"}, Grants: []Grant{grant}}, nil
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

func seedEventProject(t *testing.T, app *Gateway, id string) {
	t.Helper()
	eventAPI(t, app, http.MethodPost, "/v1/admin/projects", "", map[string]any{
		"id": id, "name": id, "limits": Policy{WorkspaceIDs: []string{"reports"}},
	}, http.StatusCreated, nil)
	eventAPI(t, app, http.MethodPut, "/v1/admin/projects/"+id+"/workspaces/reports", "",
		map[string]any{"name": "Reports", "enabled": true}, 200, nil)
}

func eventSubscriptionBody(url, project, eventType string, enabled bool) map[string]any {
	body := map[string]any{"url": url, "event_types": []string{eventType}, "enabled": enabled}
	if project != "" {
		body["project_id"] = project
	}
	return body
}

func eventDeliveriesFor(t *testing.T, app *Gateway, subscription string) []eventDelivery {
	t.Helper()
	var result struct{ Deliveries []eventDelivery }
	eventAPI(t, app, http.MethodGet, eventSubscriptionPath+subscription+"/deliveries", "", nil, 200, &result)
	return result.Deliveries
}

func testEmitEvent(t *testing.T, app *Gateway) {
	t.Helper()
	ctx := context.Background()
	tx, now, err := app.transaction(ctx)
	if err != nil {
		t.Fatal("begin fixture transaction failed")
	}
	defer tx.Rollback()
	op := operation{ctx: ctx, tx: tx, now: now, gateway: app}
	if err := op.emit(governanceEvent{Type: "key.revoked", ProjectID: "alpha",
		Subject: eventSubject{Kind: "key", ID: "key-fixture"}, Data: map[string]string{"reason_code": "revoked"}}); err != nil {
		t.Fatal("emit fixture event failed")
	}
	if err := op.commit(); err != nil {
		t.Fatal("commit fixture event failed")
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

func TestPostgresEventOutlet(t *testing.T) {
	fixture := newPostgresFixture(t)
	clock := newEventTestClock()
	app := eventTestGateway(t, fixture.config, clock)
	peer := eventTestGateway(t, fixture.config, clock)
	seedEventProject(t, app, "alpha")
	seedEventProject(t, app, "beta")

	received := make(chan receivedEvent, 8)
	release := make(chan struct{})
	var calls atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || r.Method != http.MethodPost || r.Header.Get("Content-Type") != "application/json" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		received <- receivedEvent{r.Header.Clone(), body}
		if calls.Add(1) == 1 {
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	firstOutlet := eventOutlet{app, newEventHTTPClient(), true}
	secondOutlet := eventOutlet{peer, newEventHTTPClient(), true}
	defer firstOutlet.client.CloseIdleConnections()
	defer secondOutlet.client.CloseIdleConnections()

	const id = "scope-receiver"
	path := eventSubscriptionPath + id
	subscriptionBody := eventSubscriptionBody(server.URL, "alpha", "key.revoked", true)
	var initial, update eventSubscription
	eventAPI(t, app, http.MethodPut, path, "project-admin", subscriptionBody, 403, nil)
	eventAPI(t, app, http.MethodPut, path, "alpha", subscriptionBody, 200, &initial)
	eventAPI(t, app, http.MethodPut, path, "", subscriptionBody, 200, &update)
	eventAPI(t, app, http.MethodPut, path, "alpha", eventSubscriptionBody(server.URL, "", "key.revoked", true), 404, nil)
	if initial.Secret == "" || update.Secret != "" {
		t.Fatal("subscription key was not returned exactly once")
	}
	for name, body := range map[string]map[string]any{
		"other-project": eventSubscriptionBody(server.URL, "beta", "key.revoked", true),
		"other-type":    eventSubscriptionBody(server.URL, "", "key.resumed", true),
		"disabled":      eventSubscriptionBody(server.URL, "", "key.revoked", false),
	} {
		eventAPI(t, app, http.MethodPut, eventSubscriptionPath+name, "", body, 200, nil)
	}
	eventAPI(t, app, http.MethodPut, eventSubscriptionPath+"other-project", "alpha", subscriptionBody, 404, nil)
	eventAPI(t, app, http.MethodGet, eventSubscriptionPath+"other-project/deliveries", "alpha", nil, 404, nil)
	eventAPI(t, app, http.MethodPost, eventSubscriptionPath+"other-project/rotate-secret", "alpha", nil, 404, nil)

	var issued struct{ Key ProjectKey }
	eventAPI(t, app, http.MethodPost, "/v1/admin/projects/alpha/keys", "", map[string]any{
		"name": "automation", "workspace_ids": []string{"reports"},
	}, 201, &issued)
	revokePath := "/v1/admin/projects/alpha/keys/" + issued.Key.ID
	req := httptest.NewRequest(http.MethodDelete, revokePath, nil)
	req.SetPathValue("project_id", "alpha")
	req.SetPathValue("key_id", issued.Key.ID)
	_, err := app.execute(req, RoleProjectAdmin, "key.revoke", func(op *operation) (reply, error) {
		if out, err := revokeKey(op); err != nil {
			return out, err
		}
		return reply{}, errState
	})
	if !errors.Is(err, errState) {
		t.Fatal("fixture did not roll back the operation savepoint")
	}
	var revoked bool
	var events int
	if err := app.db.QueryRow(`SELECT revoked_at IS NOT NULL, (SELECT count(*) FROM gateway_event_outbox)
		FROM gateway_keys WHERE id=$1`, issued.Key.ID).Scan(&revoked, &events); err != nil || revoked || events != 0 {
		t.Fatal("transaction rollback leaked a revocation or event")
	}
	eventAPI(t, app, http.MethodDelete, revokePath, "", nil, 204, nil)
	eventAPI(t, app, http.MethodDelete, revokePath, "", nil, 204, nil)
	deliveries := eventDeliveriesFor(t, app, id)
	if len(deliveries) != 1 || deliveries[0].Status != eventPending {
		t.Fatal("expected one pending delivery after duplicate revocation")
	}
	for _, ignored := range []string{"other-project", "other-type", "disabled"} {
		if len(eventDeliveriesFor(t, app, ignored)) != 0 {
			t.Fatal("subscription filters let a nonmatching event through")
		}
	}
	eventAPI(t, app, http.MethodGet, path+"/deliveries", "project-admin", nil, 403, nil)

	// Reapply the embedded SQL directly to prove idempotence with live records.
	migration, err := migrations.ReadFile("migrations/046.sql")
	if err != nil {
		t.Fatal("read migration 046 failed")
	}
	for range 2 {
		if _, err := peer.db.Exec(string(migration)); err != nil {
			t.Fatal("migration 046 could not be reapplied")
		}
	}

	result := make(chan error, 1)
	go func() {
		processed, err := firstOutlet.deliverNext(ctx)
		if err == nil && !processed {
			err = errors.New("first Gateway did not claim the row")
		}
		result <- err
	}()
	var first receivedEvent
	select {
	case first = <-received:
	case <-ctx.Done():
		t.Fatal("first Gateway did not send the event")
	}
	processed, err := secondOutlet.deliverNext(ctx)
	close(release)
	if err != nil || processed {
		t.Fatal("second Gateway did not skip the in-flight delivery")
	}
	if err := <-result; err != nil || calls.Load() != 1 {
		t.Fatal("dual Gateway delivery failed")
	}
	assertEventSignature(t, first, clock.now(), initial.Secret, true)
	var envelope struct {
		ID         string    `json:"id"`
		Version    int       `json:"version"`
		OccurredAt time.Time `json:"occurred_at"`
		governanceEvent
	}
	if json.Unmarshal(first.body, &envelope) != nil || envelope.ID != deliveries[0].EventID ||
		envelope.Type != "key.revoked" || envelope.Version != 1 || !envelope.OccurredAt.Equal(clock.now()) ||
		envelope.ProjectID != "alpha" || len(envelope.WorkspaceIDs) != 1 || envelope.WorkspaceIDs[0] != "reports" ||
		envelope.Subject != (eventSubject{Kind: "key", ID: issued.Key.ID, LineageID: issued.Key.ID}) {
		t.Fatal("revocation event did not match the v1 envelope")
	}
	var data struct {
		ReasonCode string `json:"reason_code"`
	}
	rawEnvelope := struct{ Data json.RawMessage }{}
	if json.Unmarshal(first.body, &rawEnvelope) != nil || json.Unmarshal(rawEnvelope.Data, &data) != nil || data.ReasonCode != "revoked" {
		t.Fatal("revocation reason is missing")
	}
	tampered := receivedEvent{first.header, append(bytes.Clone(first.body), '\n')}
	assertEventSignature(t, tampered, clock.now(), initial.Secret, false)

	clock.advance(time.Hour)
	rotatedAt := clock.now()
	var rotated eventSubscription
	eventAPI(t, app, http.MethodPost, path+"/rotate-secret", "alpha", nil, 200, &rotated)
	if rotated.Secret == "" || rotated.Secret == initial.Secret {
		t.Fatal("rotation did not return a new signing key")
	}
	eventAPI(t, app, http.MethodPut, path, "alpha", eventSubscriptionBody(server.URL, "alpha", "key.resumed", true), 200, nil)
	redeliverPath := eventDeliveryPath + deliveries[0].ID + "/redeliver"
	for _, at := range []time.Time{rotatedAt, rotatedAt.Add(eventSecretOverlap)} {
		clock.advance(at.Sub(clock.now()))
		eventAPI(t, app, http.MethodPost, redeliverPath, "alpha", nil, 202, nil)
		if processed, err := secondOutlet.deliverNext(ctx); err != nil || !processed {
			t.Fatal("redelivery was not processed")
		}
		again := <-received
		if !bytes.Equal(again.body, first.body) || again.header.Get("X-Gateway-Event-Timestamp") == first.header.Get("X-Gateway-Event-Timestamp") {
			t.Fatal("redelivery did not preserve the envelope and refresh the timestamp")
		}
		assertEventSignature(t, again, at, rotated.Secret, true)
		assertEventSignature(t, again, at, initial.Secret, at.Before(rotatedAt.Add(eventSecretOverlap)))
	}
	final := eventDeliveriesFor(t, peer, id)
	if len(final) != 1 || final[0].Status != eventDelivered || final[0].Attempts != 3 ||
		final[0].LastStatus == nil || *final[0].LastStatus != 204 || final[0].NextAttemptAt != nil {
		t.Fatal("incorrect persisted delivery after redeliveries")
	}
	eventAPI(t, app, http.MethodPut, path, "", eventSubscriptionBody(server.URL, "beta", "key.revoked", true), 200, nil)
	if len(eventDeliveriesFor(t, app, id)) != 0 {
		t.Fatal("subscription scope change exposed a prior Project delivery")
	}
	eventAPI(t, app, http.MethodPost, redeliverPath, "", nil, 404, nil)
}

type eventRoundTrip func(*http.Request) (*http.Response, error)

func (f eventRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPostgresEventDeliveryBackoff(t *testing.T) {
	fixture := newPostgresFixture(t)
	clock := newEventTestClock()
	app := eventTestGateway(t, fixture.config, clock)
	const id = "retry-receiver"
	eventAPI(t, app, http.MethodPut, eventSubscriptionPath+id, "", eventSubscriptionBody("https://receiver.example.invalid/events", "", "key.revoked", true), 200, nil)
	testEmitEvent(t, app)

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
	eventAPI(t, app, http.MethodPut, eventSubscriptionPath+id, "", eventSubscriptionBody("https://receiver.example.invalid/events", "", "key.revoked", true), 200, nil)
	testEmitEvent(t, app)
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

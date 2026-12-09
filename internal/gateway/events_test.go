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
	cfg.BootstrapToken, cfg.Identity = "", nil
	admin := AdminConfig{Identity: func(r *http.Request) (AdminIdentity, error) {
		grant := RoleAssignment{Role: workbenchSuperadmin}
		switch r.Header.Get("X-Fixture-Scope") {
		case "alpha":
			grant.Scope.ProjectID = "alpha"
		case "project-admin":
			grant = RoleAssignment{Role: workbenchWorkspaceAdmin, Scope: Scope{WorkspaceID: "alpha"}}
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

func seedEventProject(t *testing.T, app *Gateway, id string) {
	t.Helper()
	eventAPI(t, app, http.MethodPost, "/v1/admin/projects", "", map[string]any{
		"id": id, "name": id, "limits": Policy{},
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
	if err := op.emit(governanceEvent{Type: "key.revoked", Scope: Scope{WorkspaceID: "reports", ProjectID: "alpha"},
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

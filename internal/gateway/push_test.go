package gateway

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/whippet/corgi/internal/event"
	"github.com/whippet/corgi/internal/protocol"
)

func TestPushWire(t *testing.T) {
	for _, raw := range []string{"http://example.org", "https://user@example.org", "https://example.org/?secret", "https://example.org/#frag", "https://127.0.0.1/"} {
		if validPushURL(raw) {
			t.Fatal(raw)
		}
	}
	target := pushTarget{url: "https://example.org/hook", contextID: "context"}
	sub := event.Subscription{Scope: event.Scope{TaskID: "task"}, ID: "sub"}
	e := event.Event{Kind: "status", Status: "waiting_auth", ID: "event", Seq: 2, CreatedAt: time.Now(), ReasonCode: "sensitive"}
	calls := 0
	client := *pushHTTP
	client.Transport = eventRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body, err := io.ReadAll(r.Body)
		if err != nil || bytes.Contains(body, []byte("sensitive")) || r.Method != "POST" || r.URL.String() != target.url {
			t.Fatalf("invalid push %s: %v", body, err)
		}
		var msg a2a.StreamResponse
		if err := json.Unmarshal(body, &msg); err != nil {
			t.Fatal(err)
		}
		if calls == 1 {
			u, ok := msg.Event.(*a2a.TaskStatusUpdateEvent)
			if !ok || u.Status.State != a2a.TaskStateAuthRequired || u.TaskID != "task" || u.ContextID != "context" || u.Metadata["eventId"] != "event" || u.Metadata["subscriptionId"] != "sub" {
				t.Fatal(string(body))
			}
			return &http.Response{StatusCode: 307, Header: http.Header{"Location": {"https://other.example/"}}, Body: http.NoBody}, nil
		}
		if _, ok := msg.Event.(*a2a.TaskArtifactUpdateEvent); !ok {
			t.Fatal(string(body))
		}
		return &http.Response{StatusCode: 204, Body: http.NoBody}, nil
	})
	if err := target.send(t.Context(), &client, sub, e); err == nil || calls != 1 {
		t.Fatal("accepted redirect")
	}
	e.Kind = "artifact"
	if err := target.send(t.Context(), &client, sub, e); err != nil {
		t.Fatal(err)
	}
}

func TestPostgresPush(t *testing.T) {
	f, g, a, _ := invocationFixture(t)
	db := g.db
	key := invocationKey(t, f, a)
	approveInvocation(t, g, key, a, "direct")
	ctx := t.Context()
	consumer := resolvePA12(t, g, key.Token, a.ProjectID, "/", nil)
	task, err := pa22Service(g, key, a).Send(ctx, protocol.Message{Alias: "direct", MessageID: "push", Input: []byte(`{"text":"hi"}`)})
	if err != nil {
		t.Fatal(err)
	}
	call := func(token, action string, cfg protocol.PushConfig, want error) []protocol.PushConfig {
		t.Helper()
		got, err := pa22Service(g, issuedKey{Token: token}, a).Push(ctx, "direct", task.ID, action, cfg)
		if !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", action, err, want)
		}
		return got
	}
	cfg := protocol.PushConfig{URL: "https://example.org/hook"}
	call(key.Token, "create", cfg, protocol.ErrDenied)
	releaseExec(t, db, `INSERT INTO gateway_push_destinations(workspace_id,project_id,consumer_id,publication_id,url,enabled,expires_at)
 SELECT workspace_id,project_id,$1,id,$2,true,now()+interval '1 hour' FROM gateway_publications WHERE alias='direct' AND workspace_id='team' AND project_id=$3`, consumer.consumerID, cfg.URL, a.ProjectID)
	first := call(key.Token, "create", cfg, nil)[0]
	if first.ID == "" || first != call(key.Token, "create", cfg, nil)[0] || first != call(key.Token, "get", first, nil)[0] || len(call(key.Token, "list", protocol.PushConfig{}, nil)) != 1 {
		t.Fatal("registration mismatch")
	}
	call(invocationKey(t, f, a).Token, "get", first, protocol.ErrMissing)
	call(key.Token, "delete", first, nil)
	call(key.Token, "get", first, protocol.ErrMissing)
	active := call(key.Token, "create", cfg, nil)[0]
	calls := 0
	client := &http.Client{Transport: eventRoundTrip(func(*http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 503, Body: http.NoBody}, nil
	})}
	deliver := func(state, reason string) {
		t.Helper()
		ok, err := g.deliverPushWith(ctx, client)
		if !ok || err != nil {
			t.Fatalf("deliver: %v %v", ok, err)
		}
		var got string
		if err := db.QueryRow("SELECT state||'/'||reason FROM gateway_task_deliveries WHERE subscription_id=$1 ORDER BY seq DESC LIMIT 1", active.ID).Scan(&got); err != nil || got != state+"/"+reason {
			t.Fatalf("delivery %s: %v", got, err)
		}
	}
	deliver("pending", "retry")
	releaseExec(t, db, `UPDATE gateway_task_deliveries SET next_attempt_at=now();
 UPDATE gateway_consumers SET actions='{invoke}'`)
	deliver("dead", "denied")
	if calls != 1 {
		t.Fatal("retried after revocation")
	}
	releaseExec(t, db, `UPDATE gateway_consumers SET actions='{read}';
 UPDATE gateway_task_subscriptions SET expires_at=now() WHERE cancelled_at IS NULL;
 UPDATE gateway_tasks SET status='running' `)
	call(key.Token, "get", active, protocol.ErrMissing)
	deliver("dead", "denied")
	if calls != 1 {
		t.Fatal("sent after expiry")
	}
}

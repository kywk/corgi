package outbound

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	r "github.com/redis/go-redis/v9"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
)

func TestReconnectDuringAckTimeout(t *testing.T) {
	h, eng, _, _ := setupTestHub(t, 300*time.Millisecond, time.Second)
	ctx := t.Context()
	peer, err := NewHub(HubConfig{Redis: h.redis, Keys: h.keys.Keys, Engine: eng, InstanceID: "gw-2"})
	if err != nil {
		t.Fatal(err)
	}
	agent := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "worker", Role: "worker"}
	reg := Frame{FrameType: FrameRegister, Payload: makeAgentCardPayload("worker", "worker", "fast", 1, 1, nil)}
	h.ProcessFrame(ctx, agent, "gw-1:gone", reg)
	sub, err := redis.Subscribe(ctx, h.redis, h.keys.commands("gw-1"))
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	eng.addTask("ws", "proj", "late", "worker", json.RawMessage(`{}`))
	done := make(chan error, 1)
	go func() {
		done <- h.DispatchTask(ctx, scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj", TaskID: "late"}, "proj", "worker")
	}()
	msg, err := sub.ReceiveTimeout(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	var cmd cmdEnvelope
	if err := json.Unmarshal([]byte(msg.(*r.Message).Payload), &cmd); err != nil {
		t.Fatal(err)
	}
	peer.ProcessFrame(ctx, agent, "gw-2:new", reg)
	if sess, err := peer.ClaimSlot(ctx, "ws", "proj", "worker"); err != nil || sess != "gw-2:new" {
		t.Fatal(sess, err)
	}
	ev := Frame{FrameType: FrameA2AEvent, CorrelationID: cmd.AckID, Payload: json.RawMessage(`{"status":{"state":"TASK_STATE_WORKING"}}`)}
	if h.ProcessFrame(ctx, agent, "gw-1:gone", ev).FrameType != FrameError {
		t.Error("old session event accepted")
	}
	if peer.ProcessFrame(ctx, agent, "gw-2:new", ev).FrameType != FrameError {
		t.Error("old attempt accepted from new session")
	}
	if err := <-done; !errors.Is(err, ErrAckTimeout) {
		t.Fatal(err)
	}
	if _, err := peer.ClaimSlot(ctx, "ws", "proj", "worker"); !errors.Is(err, ErrUnavailable) {
		t.Error("old timeout released new slot", err)
	}
	hb := Frame{FrameType: FrameHeartbeat, Payload: json.RawMessage(`{"availableSlots":1}`)}
	if h.ProcessFrame(ctx, agent, "gw-1:gone", hb).FrameType != FrameError {
		t.Error("stale heartbeat accepted")
	}
	if got := h.redis.Get(ctx, h.keys.session("ws", "proj", "worker")).Val(); got != "gw-2:new" {
		t.Error("session overwritten")
	}
}

type trackedSubscriptions struct {
	r.UniversalClient
	opened chan *r.PubSub
}

func (s trackedSubscriptions) Subscribe(ctx context.Context, channels ...string) *r.PubSub {
	sub := s.UniversalClient.Subscribe(ctx, channels...)
	s.opened <- sub
	return sub
}

func TestTaskSubscriptionGap(t *testing.T) {
	c := trackedSubscriptions{openTestRedis(t), make(chan *r.PubSub, 4)}
	h := &Hub{redis: c}
	ch, cancel, err := h.SubscribeTaskEvents(t.Context(), "task")
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	start := time.Now()
	_ = (<-c.opened).Close()
	select {
	case ev, ok := <-ch:
		if !ok || ev.TaskID != "task" || ev.Final {
			t.Fatal("expected status recheck after gap")
		}
	case <-time.After(time.Second):
		t.Fatal("no recheck")
	}
	select {
	case <-c.opened:
		if time.Since(start) < 100*time.Millisecond {
			t.Fatal("reconnected without backoff")
		}
	case <-time.After(time.Second):
		t.Fatal("no resubscription")
	}
	select {
	case ev, ok := <-ch:
		if !ok || ev.TaskID != "task" || ev.Final {
			t.Fatal("missing recheck after reconnect")
		}
	case <-time.After(time.Second):
		t.Fatal("no reconnect recheck")
	}
	if err := h.publishTaskEvent(t.Context(), TaskEvent{TaskID: "task", Final: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-ch:
		if !ev.Final {
			t.Fatal("lost terminal event")
		}
	case <-time.After(time.Second):
		t.Fatal("no delivery after reconnect")
	}
}

type missedWake struct{ r.UniversalClient }

func (c missedWake) LPop(ctx context.Context, key string) *r.StringCmd {
	cmd := c.UniversalClient.LPop(ctx, key)
	if errors.Is(cmd.Err(), r.Nil) {
		c.RPush(ctx, key, `{"correlationId":"missed"}`)
	}
	return cmd
}

func TestPollRechecksQueueWithoutWake(t *testing.T) {
	h := &Hub{redis: missedWake{openTestRedis(t)}, pollTimeout: time.Second, ackTimeout: 500 * time.Millisecond}
	h.sessionTTL = time.Minute
	if err := h.redis.Set(t.Context(), h.keys.session("ws", "proj", "missed"), "lp:missed:session", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	f, ok, err := h.awaitPollFrame(t.Context(), scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "missed"})
	if err != nil || !ok || f.CorrelationID != "missed" {
		t.Fatal("lost wake", ok, err)
	}
}

type renewingEngine struct {
	*fakeEngine
	calls []scheduler.AttemptRenewal
	err   error
}

func (e *renewingEngine) RenewAttempt(_ context.Context, r scheduler.AttemptRenewal) (time.Time, error) {
	e.calls = append(e.calls, r)
	return time.Now().Add(r.Lease), e.err
}

func TestProgressRenewsOnlyBoundSession(t *testing.T) {
	ctx := t.Context()
	engine := &renewingEngine{fakeEngine: newFakeEngine()}
	h, err := NewHub(HubConfig{Redis: openTestRedis(t), Engine: engine})
	if err != nil {
		t.Fatal(err)
	}
	agent := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "pub", AgentID: "worker", Role: "worker"}
	reg := Frame{FrameType: FrameRegister, Payload: makeAgentCardPayload("worker", "worker", "fast", 1, 1, nil)}
	h.ProcessFrame(ctx, agent, "gw:old", reg)
	task := engine.addTask("ws", "consumer", "renew", "worker", nil)
	att, err := engine.StartAttempt(ctx, task.TaskKey, "pub", "worker", h.attemptLease)
	if err != nil {
		t.Fatal(err)
	}
	if err := h.storeAttemptMeta(ctx, att, "pub", "gw:old"); err != nil {
		t.Fatal(err)
	}
	progress := func(session string, version int64) Frame {
		b, _ := json.Marshal(A2AEventPayload{TaskID: task.TaskID, AttemptID: att.AttemptID, Version: version, Status: &EventStatus{State: "working"}})
		return h.ProcessFrame(ctx, agent, session, Frame{FrameType: FrameA2AEvent, Payload: b})
	}
	nearExpiry := func() {
		if err := h.redis.Expire(ctx, h.keys.attempt(att.AttemptID), time.Minute+h.attemptLease/3).Err(); err != nil {
			t.Fatal(err)
		}
	}
	nearExpiry()
	h.ProcessFrame(ctx, agent, "gw:old", Frame{FrameType: FrameHeartbeat, Payload: json.RawMessage(`{"availableSlots":0}`)})
	progress("gw:old", 0)
	progress("gw:old", att.Version+1)
	if len(engine.calls) != 0 {
		t.Fatal("unbound renewal")
	}
	if progress("gw:old", att.Version).FrameType != FrameAck || len(engine.calls) != 1 {
		t.Fatal("missing progress renewal")
	}
	assertChunkBurst(t, h, agent, att)
	if len(engine.calls) != 1 {
		t.Fatalf("renewals during fresh lease: %d", len(engine.calls))
	}
	got := engine.calls[0]
	if got.AttemptID != att.AttemptID || got.Version != att.Version || got.Agent.ProjectID != "pub" || got.Lease != h.attemptLease {
		t.Fatal("wrong renewal")
	}
	nearExpiry()
	engine.err = scheduler.ErrConflict
	if progress("gw:old", att.Version).FrameType != FrameError {
		t.Fatal("expired attempt accepted")
	}
	h.ProcessFrame(ctx, agent, "gw:new", reg)
	progress("gw:old", att.Version)
	progress("gw:new", att.Version)
	h.ProcessFrame(ctx, agent, "lp:worker", reg)
	lp := h.redis.Get(ctx, h.keys.session("ws", "pub", "worker")).Val()
	if err := h.storeAttemptMeta(ctx, att, "pub", lp); err != nil {
		t.Fatal(err)
	}
	nearExpiry()
	if progress("lp:worker", att.Version).FrameType != FrameAck {
		t.Fatal("long poll progress rejected")
	}
	if len(engine.calls) != 2 {
		t.Fatal("renewed stale attempt")
	}
}

func assertChunkBurst(t *testing.T, h *Hub, agent scheduler.AgentKey, att scheduler.Attempt) {
	t.Helper()
	b, err := json.Marshal(A2AEventPayload{TaskID: att.TaskID, AttemptID: att.AttemptID, Version: att.Version, Artifact: &a2a.Artifact{ID: "stream", Parts: a2a.ContentParts{a2a.NewTextPart("chunk")}}, Append: true})
	if err != nil {
		t.Fatal(err)
	}
	for range 20 {
		if h.ProcessFrame(t.Context(), agent, "gw:old", Frame{FrameType: FrameA2AEvent, Payload: b}).FrameType != FrameAck {
			t.Fatal("chunk rejected")
		}
	}
	if got := len(h.collectArtifacts(t.Context(), att.AttemptID, A2AEventPayload{})); got != 20 {
		t.Fatalf("received %d chunks", got)
	}
}

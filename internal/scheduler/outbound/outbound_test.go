package outbound

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/coder/websocket"
	"github.com/whippet/corgi/internal/artifact"
	"github.com/whippet/corgi/internal/billing"
	"github.com/whippet/corgi/internal/platform/redis"
	"github.com/whippet/corgi/internal/scheduler"
)

func setupTestHub(t *testing.T, ackTimeout, pollTimeout time.Duration) (*Hub, *fakeEngine, *fakeCatalog, *fakeBilling) {
	t.Helper()
	rdb := openTestRedis(t)
	eng := newFakeEngine()
	cat := &fakeCatalog{}
	bill := &fakeBilling{}
	objs, err := artifact.OpenLocal(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = objs.Close() })

	hub, err := NewHub(HubConfig{
		InstanceID: "gw-1",
		Redis:      rdb,
		// Cancellation holds survive sessions on a shared test Redis.
		Keys:        redis.Keys{Prefix: "outbound-test-" + rand.Text()},
		Engine:      eng,
		Catalog:     cat,
		Billing:     bill,
		Objects:     objs,
		Tasks:       eng,
		SessionTTL:  30 * time.Second,
		AckTimeout:  ackTimeout,
		PollTimeout: pollTimeout,
	})
	if err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- hub.Run(runCtx) }()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	time.Sleep(30 * time.Millisecond)
	return hub, eng, cat, bill
}

func makeAgentCardPayload(name, role, model string, maxSlots, avail int, skills []string) json.RawMessage {
	card := map[string]any{
		"name":        name,
		"description": "test outbound agent",
		"version":     "1.0.0",
		"capabilities": map[string]any{
			"streaming": true,
			"extensions": []map[string]any{
				{
					"uri": AgentRuntimeExtURI,
					"params": map[string]any{
						"role":           role,
						"modelProfile":   model,
						"skills":         skills,
						"maxSlots":       maxSlots,
						"availableSlots": avail,
						"crew": []map[string]any{
							{"name": "sub-1", "skills": []string{"lint"}, "modelProfile": "fast", "maxSlots": 1, "availableSlots": 1},
						},
					},
				},
			},
		},
	}
	b, _ := json.Marshal(card)
	return b
}

func TestRegisterAndHeartbeatProtocol(t *testing.T) {
	hub, eng, cat, _ := setupTestHub(t, time.Second, time.Second)
	agent := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "agt-1", Role: "worker"}
	eng.tokens["tok-1"] = agent

	// Role mismatch must be rejected.
	bad := makeAgentCardPayload("bad", "manager", "gpt-5", 2, 2, []string{"code"})
	reply := hub.ProcessFrame(t.Context(), agent, "gw-1:s1", Frame{FrameType: FrameRegister, CorrelationID: "r0", Payload: bad})
	if reply.FrameType != FrameError {
		t.Fatalf("expected FrameError on role mismatch, got %s", reply.FrameType)
	}

	good := makeAgentCardPayload("worker-1", "worker", "claude-sonnet-4", 3, 2, []string{"masonry"})
	reply = hub.ProcessFrame(t.Context(), agent, "gw-1:s1", Frame{FrameType: FrameRegister, CorrelationID: "r1", Payload: good})
	if reply.FrameType != FrameAck {
		t.Fatalf("expected FrameAck, got %s (%s)", reply.FrameType, reply.Payload)
	}
	st, online, err := hub.RuntimeState(t.Context(), "ws", "proj", "agt-1")
	if err != nil || !online || st.MaxSlots != 3 || st.AvailableSlots != 2 || st.ModelProfile != "claude-sonnet-4" || len(st.Crew) != 1 {
		t.Fatalf("unexpected runtime state: online=%v st=%+v err=%v", online, st, err)
	}

	hbPayload, _ := json.Marshal(map[string]any{"availableSlots": 3, "modelProfile": "gpt-5"})
	reply = hub.ProcessFrame(t.Context(), agent, "gw-1:s1", Frame{FrameType: FrameHeartbeat, CorrelationID: "hb1", Payload: hbPayload})
	if reply.FrameType != FrameAck {
		t.Fatalf("heartbeat failed: %s", reply.Payload)
	}
	st, online, err = hub.RuntimeState(t.Context(), "ws", "proj", "agt-1")
	if err != nil || !online || st.AvailableSlots != 3 || st.ModelProfile != "gpt-5" {
		t.Fatalf("heartbeat state mismatch: %+v err=%v", st, err)
	}
	if cat.updates != 2 {
		t.Fatalf("expected 2 catalog runtime updates, got %d", cat.updates)
	}
}

func TestAtomicClaimAndReleaseSlotConcurrency(t *testing.T) {
	hub, eng, _, _ := setupTestHub(t, time.Second, time.Second)
	agent := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "agt-1", Role: "worker"}
	eng.tokens["tok-1"] = agent

	card := makeAgentCardPayload("worker-1", "worker", "fast", 3, 3, []string{"go"})
	if r := hub.ProcessFrame(t.Context(), agent, "gw-1:s1", Frame{FrameType: FrameRegister, Payload: card}); r.FrameType != FrameAck {
		t.Fatalf("register failed: %s", r.Payload)
	}

	var claimed atomic.Int32
	var wg sync.WaitGroup
	for range 12 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := hub.ClaimSlot(t.Context(), "ws", "proj", "agt-1"); err == nil {
				claimed.Add(1)
			}
		}()
	}
	wg.Wait()
	if claimed.Load() != 3 {
		t.Fatalf("expected exactly 3 slots claimed, got %d", claimed.Load())
	}
	// Release 5 times; must cap at maxSlots = 3.
	for range 5 {
		if _, err := hub.releaseSlot(t.Context(), agent, attemptMeta{Session: "gw-1:s1"}); err != nil {
			t.Fatal(err)
		}
	}
	st, _, _ := hub.RuntimeState(t.Context(), "ws", "proj", "agt-1")
	if st.AvailableSlots != 3 {
		t.Fatalf("expected availableSlots capped at 3, got %d", st.AvailableSlots)
	}
}

func TestStaleDisconnectCompareAndDeleteSafety(t *testing.T) {
	hub, eng, _, _ := setupTestHub(t, time.Second, time.Second)
	agent := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "agt-1", Role: "worker"}
	eng.tokens["tok-1"] = agent
	card := makeAgentCardPayload("worker-1", "worker", "fast", 2, 2, nil)

	hub.ProcessFrame(t.Context(), agent, "gw-1:old", Frame{FrameType: FrameRegister, Payload: card})
	hub.ProcessFrame(t.Context(), agent, "gw-2:new", Frame{FrameType: FrameRegister, Payload: card})

	// Closing stale session must NOT remove reconnected session.
	if err := hub.UnregisterSession(t.Context(), agent, "gw-1:old"); err != nil {
		t.Fatal(err)
	}
	if _, online, err := hub.RuntimeState(t.Context(), "ws", "proj", "agt-1"); err != nil || !online {
		t.Fatalf("expected new session to remain online, online=%v err=%v", online, err)
	}
	// Closing current session removes it.
	if err := hub.UnregisterSession(t.Context(), agent, "gw-2:new"); err != nil {
		t.Fatal(err)
	}
	if _, online, err := hub.RuntimeState(t.Context(), "ws", "proj", "agt-1"); err != nil || online {
		t.Fatalf("expected session offline after matching unregister, online=%v err=%v", online, err)
	}

	// WS -> Long-Poll reconnect safety + empty skills/crew + TTL preservation on ClaimSlot.
	emptyCard := makeAgentCardPayload("worker-empty", "worker", "fast", 2, 2, nil)
	hub.ProcessFrame(t.Context(), agent, "gw-1:ws-old", Frame{FrameType: FrameRegister, Payload: emptyCard})
	hub.ProcessFrame(t.Context(), agent, "lp:"+agent.AgentID, Frame{FrameType: FrameRegister, Payload: emptyCard})
	if err := hub.UnregisterSession(t.Context(), agent, "gw-1:ws-old"); err != nil {
		t.Fatal(err)
	}
	sessVal, err := hub.ClaimSlot(t.Context(), "ws", "proj", "agt-1")
	if err != nil || !strings.HasPrefix(sessVal, "lp:"+agent.AgentID+":") {
		t.Fatalf("expected lp session intact after stale ws unregister, sess=%q err=%v", sessVal, err)
	}
	ttl, err := hub.redis.PTTL(t.Context(), hub.keys.runtime("ws", "proj", "agt-1")).Result()
	if err != nil || ttl <= 0 {
		t.Fatalf("expected positive TTL preserved after ClaimSlot, ttl=%v err=%v", ttl, err)
	}
}

func dialTestWS(t *testing.T, hub *Hub, token string, checkUnauth bool) (func(Frame), func() Frame) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleWS))
	t.Cleanup(srv.Close)
	if checkUnauth {
		if resp, err := http.Get(srv.URL); err != nil || resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("expected 401, got resp=%v err=%v", resp, err)
		}
	}
	conn, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": []string{"Bearer " + token}},
	})
	if err != nil {
		t.Fatalf("ws dial: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	return func(f Frame) {
			b, _ := json.Marshal(f)
			if err := conn.Write(t.Context(), websocket.MessageText, b); err != nil {
				t.Fatal(err)
			}
		}, func() Frame {
			_, data, err := conn.Read(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			var f Frame
			if err := json.Unmarshal(data, &f); err != nil {
				t.Fatal(err)
			}
			return f
		}
}

func TestWSMultiplexedTasksReceiptAndUsage(t *testing.T) {
	hub, eng, _, bill := setupTestHub(t, 2*time.Second, time.Second)
	agent := scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "agt-1", Role: "worker"}
	eng.tokens["tok-ws"] = agent
	sendWS, readWS := dialTestWS(t, hub, "tok-ws", true)

	sendWS(Frame{FrameType: FrameRegister, CorrelationID: "reg-1", Payload: makeAgentCardPayload("w1", "worker", "sonnet", 2, 2, []string{"sql"})})
	if ack := readWS(); ack.FrameType != FrameAck || ack.CorrelationID != "reg-1" {
		t.Fatalf("unexpected register ack: %+v", ack)
	}

	eng.addTask("ws", "proj", "task-1", "demo", json.RawMessage(`{"step":1}`))
	eng.addTask("ws", "proj", "task-2", "demo", json.RawMessage(`{"step":2}`))

	evCh, stopEv, err := hub.SubscribeTaskEvents(t.Context(), "task-1")
	if err != nil {
		t.Fatal(err)
	}
	defer stopEv()

	// Dispatch two concurrent tasks over one WS connection.
	if err := hub.DispatchTask(t.Context(), scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj", TaskID: "task-1"}, "proj", "agt-1"); err != nil {
		t.Fatalf("dispatch task-1: %v", err)
	}
	if err := hub.DispatchTask(t.Context(), scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj", TaskID: "task-2"}, "proj", "agt-1"); err != nil {
		t.Fatalf("dispatch task-2: %v", err)
	}

	req1 := readWS()
	req2 := readWS()
	if req1.FrameType != FrameA2ARequest || req2.FrameType != FrameA2ARequest {
		t.Fatalf("expected two a2a.request frames, got %s and %s", req1.FrameType, req2.FrameType)
	}
	var p1, p2 A2ARequestPayload
	_ = json.Unmarshal(req1.Payload, &p1)
	_ = json.Unmarshal(req2.Payload, &p2)

	// Stream working event + artifact + terminal completion with usage/v1 for task-1.
	evWork, _ := json.Marshal(A2AEventPayload{
		TaskID: p1.TaskID, AttemptID: p1.AttemptID, Status: &EventStatus{State: "working"},
	})
	sendWS(Frame{FrameType: FrameA2AEvent, CorrelationID: p1.AttemptID, Payload: evWork})
	if r := readWS(); r.FrameType != FrameAck {
		t.Fatalf("expected ack for working event: %+v", r)
	}

	evDone, _ := json.Marshal(A2AEventPayload{
		TaskID: p1.TaskID, AttemptID: p1.AttemptID,
		Status: &EventStatus{State: "completed"},
		Artifacts: []*a2a.Artifact{
			{ID: "art-1", Parts: a2a.ContentParts{a2a.NewDataPart(map[string]any{"ok": true, "n": 42})}},
		},
		Metadata: map[string]any{
			billing.UsageExtURI: map[string]any{
				"modelProfile": "sonnet", "inputTokens": 100, "outputTokens": 50, "estimatedCost": "0.005", "currency": "USD",
			},
		},
	})
	sendWS(Frame{FrameType: FrameA2AEvent, CorrelationID: p1.AttemptID, Payload: evDone})
	if r := readWS(); r.FrameType != FrameAck {
		t.Fatalf("expected ack for completion: %+v", r)
	}

	// Complete task-2 as input-required (releases slot).
	evInput, _ := json.Marshal(A2AEventPayload{
		TaskID: p2.TaskID, AttemptID: p2.AttemptID,
		Status: &EventStatus{State: "input-required"},
		Output: json.RawMessage(`{"prompt":"need city"}`),
	})
	sendWS(Frame{FrameType: FrameA2AEvent, CorrelationID: p2.AttemptID, Payload: evInput})
	if r := readWS(); r.FrameType != FrameAck {
		t.Fatalf("expected ack for input-required: %+v", r)
	}

	// Verify real-time Pub/Sub task events arrived.
	var gotWorking, gotCompleted bool
	for range 2 {
		select {
		case ev := <-evCh:
			if ev.Status == "working" {
				gotWorking = true
			}
			if ev.Status == "completed" && ev.Final {
				gotCompleted = true
			}
		case <-time.After(time.Second):
			t.Fatal("timed out waiting for task events")
		}
	}
	if !gotWorking || !gotCompleted {
		t.Fatalf("missing events: working=%v completed=%v", gotWorking, gotCompleted)
	}

	// Verify Receipt JWS offline and Usage ledger and Slot release (back to 2).
	rec := eng.receipts[p1.TaskID]
	if err := rec.Verify(eng.pubKey, eng.keyID, []byte(`{"n":42,"ok":true}`)); err != nil {
		t.Fatalf("receipt verification failed: %v", err)
	}
	if len(bill.records) != 1 || bill.records[0].EstimatedCost != "0.005" {
		t.Fatalf("unexpected usage records: %+v", bill.records)
	}
	if eng.tasks[p2.TaskID].Status != scheduler.InputRequired {
		t.Fatalf("expected task-2 input-required, got %s", eng.tasks[p2.TaskID].Status)
	}
	st, _, _ := hub.RuntimeState(t.Context(), "ws", "proj", "agt-1")
	if st.AvailableSlots != 2 {
		t.Fatalf("expected both slots released back to 2, got %d", st.AvailableSlots)
	}
}

type resumeTestStore struct {
	*fakeEngine
	resumed map[string]bool
}

func (s resumeTestStore) HasPriorInputRequired(_ context.Context, key scheduler.TaskKey, attID string) (bool, error) {
	return attID != "" && s.resumed[key.TaskID], nil
}

func TestInputRequiredFollowUpOperation(t *testing.T) {
	att := scheduler.Attempt{
		Task: scheduler.Task{
			TaskKey:              scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "consumer", TaskID: "t1"},
			PublicationProjectID: "publisher", Alias: "worker",
		},
		AgentID: "agt", AttemptID: "a1", Input: json.RawMessage(`{"projectId":"spoof"}`),
	}
	for _, tc := range []struct{ in, want string }{{"", "send"}, {"send", "send"}, {"input", "input"}} {
		f, err := buildRequestFrame(att, tc.in)
		var p A2ARequestPayload
		if err != nil || json.Unmarshal(f.Payload, &p) != nil || p.Operation != tc.want {
			t.Fatalf("buildRequestFrame(%q) op=%q want %q err=%v", tc.in, p.Operation, tc.want, err)
		}
		if p.WorkspaceID != "ws" || p.ProjectID != "consumer" || p.AgentID != "agt" || p.Alias != "worker" {
			t.Fatalf("wrong dispatch scope: %s", f.Payload)
		}
	}
	hub, eng, _, _ := setupTestHub(t, 2*time.Second, time.Second)
	store := resumeTestStore{fakeEngine: eng, resumed: map[string]bool{}}
	hub.tasks, eng.tokens["tok-ir"] = store, scheduler.AgentKey{WorkspaceID: "ws", ProjectID: "proj", AgentID: "agt-1", Role: "worker"}
	sendWS, readWS := dialTestWS(t, hub, "tok-ir", false)
	sendWS(Frame{FrameType: FrameRegister, CorrelationID: "r1", Payload: makeAgentCardPayload("w1", "worker", "sonnet", 1, 1, nil)})
	if ack := readWS(); ack.FrameType != FrameAck {
		t.Fatalf("register ack: %+v", ack)
	}
	key := scheduler.TaskKey{WorkspaceID: "ws", ProjectID: "proj", TaskID: "task-ir"}
	eng.addTask("ws", "proj", "task-ir", "demo", json.RawMessage(`{"q":"city"}`))
	if err := hub.DispatchTask(t.Context(), key, "proj", "agt-1"); err != nil {
		t.Fatal(err)
	}
	var p1, p2 A2ARequestPayload
	_ = json.Unmarshal(readWS().Payload, &p1)
	if p1.Operation != "send" {
		t.Fatalf("initial dispatch operation=%q, want send", p1.Operation)
	}
	ev, _ := json.Marshal(A2AEventPayload{TaskID: p1.TaskID, AttemptID: p1.AttemptID, Status: &EventStatus{State: "input-required"}})
	sendWS(Frame{FrameType: FrameA2AEvent, CorrelationID: p1.AttemptID, Payload: ev})
	if ack := readWS(); ack.FrameType != FrameAck {
		t.Fatalf("input-required ack: %+v", ack)
	}
	eng.mu.Lock()
	tk := eng.tasks["task-ir"]
	tk.Status, store.resumed["task-ir"] = scheduler.Submitted, true
	eng.tasks["task-ir"], eng.attempts["input:task-ir"] = tk, scheduler.Attempt{Task: tk, Input: json.RawMessage(`{"city":"Taipei"}`)}
	eng.mu.Unlock()
	if err := hub.DispatchTask(t.Context(), key, "proj", "agt-1"); err != nil {
		t.Fatal(err)
	}
	if _ = json.Unmarshal(readWS().Payload, &p2); p2.Operation != "input" || string(p2.Input) != `{"city":"Taipei"}` {
		t.Fatalf("follow-up dispatch=%+v, want operation=input and supplemented input", p2)
	}
}

func TestRuntimeStatesBatch(t *testing.T) {
	hub, _, _, _ := setupTestHub(t, time.Second, time.Second)
	ctx := t.Context()
	set := func(id, session, runtime string) {
		if err := hub.redis.Set(ctx, hub.keys.session("ws", "p", id), session, 0).Err(); err != nil {
			t.Fatal(err)
		}
		if runtime != "" {
			if err := hub.redis.Set(ctx, hub.keys.runtime("ws", "p", id), runtime, 0).Err(); err != nil {
				t.Fatal(err)
			}
		}
	}
	set("ok", "gw-1", `{"availableSlots":2,"maxSlots":3}`)
	set("no-runtime", "gw-1", "")
	set("broken", "gw-1", "{")
	got, err := hub.RuntimeStates(ctx, "ws", "p", []string{"broken", "missing", "ok", "no-runtime"})
	if err == nil || len(got) != 1 || got["ok"].AvailableSlots != 2 {
		t.Fatalf("got %+v err=%v", got, err)
	}
	if _, _, err := hub.RuntimeState(ctx, "ws", "p", "broken"); err == nil {
		t.Fatal("a corrupt entry must be reported for a single lookup")
	}
	if got, err := hub.RuntimeStates(ctx, "ws", "p", nil); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}
